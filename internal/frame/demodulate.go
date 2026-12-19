package frame

import (
	"fmt"
	"math"
)

// Decoded is the result of demodulating one ARDOP frame from PCM.
type Decoded struct {
	Type      byte
	SessionID byte
	Name      string
	Payload   []byte
	Encoded   []byte
	Offset    int // sample index of the leader start
	Quality   int
}

// Demodulate finds the first ARDOP frame in samples and recovers its header
// and, for 4FSK or PSK/QAM bodies, the payload.
func Demodulate(samples []int16) (Decoded, error) {
	if len(samples) < 240*8 {
		return Decoded{}, fmt.Errorf("frame: buffer too short")
	}
	// Give the body decoder a little slack if sync lands a few samples late.
	padded := make([]int16, len(samples)+64)
	copy(padded, samples)
	samples = padded
	pos := 0
	var last error
	for pos+240*8 < len(samples) {
		start, freqOff, ok := findLeader(samples[pos:])
		if !ok {
			break
		}
		start += pos
		dec, err := demodulateAt(samples, start, freqOff)
		if err == nil {
			return dec, nil
		}
		last = err
		if dec.Type != 0 && IsData(dec.Type) {
			adv := start + FrameLen(dec.Type, DefaultLeaderMs)
			if adv > pos {
				pos = adv
				continue
			}
		}
		pos = start + 240
	}
	if last != nil {
		return Decoded{}, last
	}
	return Decoded{}, fmt.Errorf("frame: leader not found")
}

// DemodulateAll recovers every frame that can be located in samples.
func DemodulateAll(samples []int16) []Decoded {
	var out []Decoded
	pos := 0
	for pos+240*8 < len(samples) {
		start, freqOff, ok := findLeader(samples[pos:])
		if !ok {
			break
		}
		start += pos
		dec, err := demodulateAt(samples, start, freqOff)
		if err != nil {
			if dec.Type != 0 && IsData(dec.Type) {
				adv := start + FrameLen(dec.Type, DefaultLeaderMs)
				if adv > pos {
					pos = adv
					continue
				}
			}
			pos = start + 240
			continue
		}
		out = append(out, dec)
		adv := start + frameSampleLen(dec.Type, DefaultLeaderMs)
		if adv <= pos {
			adv = pos + 240
		}
		pos = adv
	}
	return out
}

func demodulateAt(samples []int16, start int, freqOff float64) (Decoded, error) {
	bestStart, ft, sid, score, freqOff, ok := locateHeader(samples, start, freqOff)
	if !ok {
		return Decoded{}, fmt.Errorf("frame: header decode failed")
	}
	info, ok := Lookup(ft)
	if !ok {
		return Decoded{}, fmt.Errorf("frame: unknown type 0x%02X", ft)
	}

	enc := []byte{ft, ft ^ sid}
	bodyStart := bestStart + 10*240
	need := EncodedBodyLen(ft)
	if need > 0 {
		var body, payload []byte
		var err error
		quality := int(score * 100)
		switch info.Mod {
		case Mod4FSK:
			sps := SampleRate / info.Baud
			nsym := need * 4
			if bodyStart+nsym*sps > len(samples) {
				return Decoded{}, fmt.Errorf("frame: truncated %s body", info.Name)
			}
			body, payload, err = decodeFSKBody(samples, bodyStart, info, ft, freqOff)
		case Mod4PSK, Mod8PSK, Mod16QAM:
			nsym := PSKBodySymbols(ft)
			if bodyStart+nsym*pskSamplesPerSym > len(samples) {
				return Decoded{}, fmt.Errorf("frame: truncated %s body", info.Name)
			}
			body, payload, quality, err = decodePSKBody(samples, bodyStart, info, ft, freqOff)
		default:
			return Decoded{}, fmt.Errorf("frame: unsupported modulation %s", info.Mod)
		}
		if err != nil {
			return Decoded{
				Type: ft, SessionID: sid, Name: info.Name,
				Encoded: enc, Offset: start, Quality: quality,
			}, err
		}
		enc = append(enc, body...)
		return Decoded{
			Type: ft, SessionID: sid, Name: info.Name,
			Payload: payload, Encoded: enc, Offset: start,
			Quality: quality,
		}, nil
	}
	return Decoded{
		Type: ft, SessionID: sid, Name: info.Name,
		Encoded: enc, Offset: start, Quality: int(score * 100),
	}, nil
}

// MaxCFOHz is the carrier-frequency offset the 4FSK leader/header search
// is required to tolerate, matching the ARDOP ±200 Hz acquisition window.
const MaxCFOHz = 200.0

func findLeader(samples []int16) (int, float64, bool) {
	const sym = 240
	if len(samples) < 8*sym {
		return 0, 0, false
	}
	searchFrom := 0
	for searchFrom+8*sym <= len(samples) {
		pos, off, ok := findLeaderCoarse(samples[searchFrom:])
		if !ok {
			return 0, 0, false
		}
		pos += searchFrom
		rpos, roff, rok := refineLeader(samples, pos, off)
		if rok {
			return rpos, roff, true
		}
		epos, eoff, eok := refineLeaderEnvelope(samples, pos, off)
		if eok {
			return epos, eoff, true
		}
		searchFrom = pos + 40
	}
	return 0, 0, false
}

// findLeaderCoarse walks the buffer in short hops and scores the two-tone
// leader envelope across ±MaxCFOHz. A coarse hit is enough to bound the
// later NCC refinement so a ±200 Hz search stays cheap.
func findLeaderCoarse(samples []int16) (int, float64, bool) {
	const (
		sym  = 240
		hop  = 40
		need = 6
	)
	if len(samples) < 8*sym {
		return 0, 0, false
	}
	limit := len(samples) - sym
	run := 0
	start := 0
	bestOff := 0.0
	bestScore := 0.0
	for pos := 0; pos <= limit; pos += hop {
		win := samples[pos : pos+sym]
		sc, off := leaderEnvelopeScore(win)
		if sc > 0.62 {
			if run == 0 {
				start = pos
				bestScore = sc
				bestOff = off
			} else if sc > bestScore {
				bestScore = sc
				bestOff = off
			}
			run++
			if run >= need {
				return start, bestOff, true
			}
		} else {
			run = 0
		}
	}
	return 0, 0, false
}

func leaderEnvelopeScore(win []int16) (float64, float64) {
	if rms(win) < 600 {
		return 0, 0
	}
	best, bestOff := 0.0, 0.0
	for off := -MaxCFOHz; off <= MaxCFOHz; off += 10 {
		eLead := goertzel(win, 1475+off) + goertzel(win, 1525+off)
		eSide := goertzel(win, 1350+off) + goertzel(win, 1650+off) + 1
		sc := eLead / (eLead + eSide)
		if sc > best {
			best, bestOff = sc, off
		}
	}
	return best, bestOff
}

func rms(win []int16) float64 {
	if len(win) == 0 {
		return 0
	}
	var e float64
	for _, s := range win {
		e += float64(s) * float64(s)
	}
	return math.Sqrt(e / float64(len(win)))
}

func refineLeaderEnvelope(samples []int16, coarsePos int, coarseOff float64) (int, float64, bool) {
	bestPos, bestOff, best := coarsePos, coarseOff, 0.0
	lo := coarsePos - 240
	if lo < 0 {
		lo = 0
	}
	hi := coarsePos + 240
	if hi+6*240 > len(samples) {
		hi = len(samples) - 6*240
	}
	if hi < lo {
		return 0, 0, false
	}
	for pos := lo; pos <= hi; pos += 4 {
		score, off := multiSymbolEnvelope(samples[pos:], coarseOff)
		if score > best {
			best, bestPos, bestOff = score, pos, off
		}
	}
	if best < 0.62 {
		return 0, 0, false
	}
	// 1-sample / 1 Hz polish.
	for pos := bestPos - 4; pos <= bestPos+4; pos++ {
		if pos < 0 || pos+6*240 > len(samples) {
			continue
		}
		score, off := multiSymbolEnvelope(samples[pos:], bestOff)
		if score > best {
			best, bestPos, bestOff = score, pos, off
		}
	}
	return bestPos, bestOff, true
}

func multiSymbolEnvelope(samples []int16, around float64) (float64, float64) {
	if len(samples) < 6*240 {
		return 0, around
	}
	bestOff, best := around, 0.0
	for off := around - 12; off <= around+12; off += 2 {
		var sum float64
		for i := 0; i < 6; i++ {
			win := samples[i*240 : (i+1)*240]
			eLead := goertzel(win, 1475+off) + goertzel(win, 1525+off)
			eSide := goertzel(win, 1350+off) + goertzel(win, 1650+off) + 1
			sum += eLead / (eLead + eSide)
		}
		sum /= 6
		if sum > best {
			best, bestOff = sum, off
		}
	}
	return best, bestOff
}

func refineLeader(samples []int16, coarsePos int, coarseOff float64) (int, float64, bool) {
	tmplLen := 12 * 240
	if len(samples) < 8*240 {
		return 0, 0, false
	}
	if len(samples) < tmplLen {
		tmplLen = 8 * 240
	}
	limit := len(samples) - tmplLen
	if limit < 0 {
		return 0, 0, false
	}
	lo := coarsePos - 240
	if lo < 0 {
		lo = 0
	}
	hi := coarsePos + 240
	if hi > limit {
		hi = limit
	}
	bestPos := -1
	bestNCC := 0.0
	bestOff := coarseOff
	for off := coarseOff - 20; off <= coarseOff+20; off += 4 {
		if off < -MaxCFOHz-10 || off > MaxCFOHz+10 {
			continue
		}
		lead, leadE := leaderTemplate(off)
		for pos := lo; pos <= hi; pos += 4 {
			ncc := nccAt(samples, pos, lead, leadE)
			if ncc > bestNCC {
				bestNCC = ncc
				bestPos = pos
				bestOff = off
			}
		}
	}
	if bestPos < 0 || bestNCC < 0.45 {
		return 0, 0, false
	}
	lead, leadE := leaderTemplate(bestOff)
	slo := bestPos - 6
	if slo < 0 {
		slo = 0
	}
	shi := bestPos + 6
	if shi > limit {
		shi = limit
	}
	for p := slo; p <= shi; p++ {
		v := nccAt(samples, p, lead, leadE)
		if v > bestNCC {
			bestNCC = v
			bestPos = p
		}
	}
	// Fine CFO search around the NCC peak.
	for off := bestOff - 4; off <= bestOff+4; off += 1 {
		lead, leadE = leaderTemplate(off)
		v := nccAt(samples, bestPos, lead, leadE)
		if v > bestNCC {
			bestNCC = v
			bestOff = off
		}
	}
	return bestPos, bestOff, true
}

func leaderTemplate(freqOff float64) ([]float64, float64) {
	lead := make([]float64, 12*240)
	sign := 1.0
	for i := 0; i < 12; i++ {
		s := sign
		if i == 11 {
			s = -sign
		}
		for j := 0; j < 240; j++ {
			y := math.Sin(2 * math.Pi * (1475 + freqOff) * float64(j) / SampleRate)
			z := math.Sin(2 * math.Pi * (1525 + freqOff) * float64(j) / SampleRate)
			lead[i*240+j] = s * (y - z)
		}
		sign = -sign
	}
	var e float64
	for _, v := range lead {
		e += v * v
	}
	return lead, e
}

func nccAt(samples []int16, pos int, lead []float64, leadE float64) float64 {
	if pos < 0 || pos+len(lead) > len(samples) {
		return 0
	}
	var corr, energy float64
	for i, lv := range lead {
		s := float64(samples[pos+i])
		corr += s * lv
		energy += s * s
	}
	if energy < 1 || leadE < 1 {
		return 0
	}
	return math.Abs(corr) / math.Sqrt(energy*leadE)
}

func locateHeader(samples []int16, leaderStart int, freqOff float64) (int, byte, byte, float64, float64, bool) {
	order := []int{12}
	for n := 13; n <= 50; n++ {
		order = append(order, n)
	}
	for n := 11; n >= 5; n-- {
		order = append(order, n)
	}
	offsets := cfoNeighborhood(freqOff)
	for _, nsym := range order {
		hs := leaderStart + nsym*240
		if hs < 0 || hs+10*240 > len(samples) {
			continue
		}
		bestStart, bestType, bestSID, bestScore, bestOff := -1, byte(0), byte(0), -1.0, freqOff
		for _, off := range offsets {
			for _, delta := range timingDeltas(24) {
				cand := hs + delta
				if cand < 0 || cand+10*240 > len(samples) {
					continue
				}
				ft, sid, score, ok := readHeader(samples[cand:], off)
				if ok && score > bestScore {
					bestStart, bestType, bestSID, bestScore, bestOff = cand, ft, sid, score, off
				}
			}
		}
		if bestStart >= 0 && bestScore >= 0.50 {
			return bestStart, bestType, bestSID, bestScore, bestOff, true
		}
	}
	return 0, 0, 0, 0, freqOff, false
}

func decodeFSKBody(samples []int16, bodyStart int, info Info, frameType byte, freqOff float64) ([]byte, []byte, error) {
	need := EncodedBodyLen(frameType)
	sps := SampleRate / info.Baud
	nsym := need * 4
	var lastErr error
	clocks := []float64{float64(sps), float64(sps) - 0.25, float64(sps) + 0.25, float64(sps) - 0.5, float64(sps) + 0.5}
	for _, off := range cfoNeighborhood(freqOff) {
		for _, clock := range clocks {
			span := int(float64(nsym)*clock) + 2
			for _, delta := range timingDeltas(24) {
				start := bodyStart + delta
				if start < 0 || start+span > len(samples) {
					continue
				}
				body := demodFSKClock(samples[start:], info.Baud, off, clock, nsym)
				enc := append([]byte{frameType, 0}, body...)
				payload, err := DecodeBody(frameType, enc)
				if err == nil {
					return body, payload, nil
				}
				lastErr = err
			}
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("frame: truncated %s body", info.Name)
	}
	return nil, nil, lastErr
}

func readHeader(samples []int16, freqOff float64) (byte, byte, float64, bool) {
	if len(samples) < 10*240 {
		return 0, 0, 0, false
	}
	var tones [10]byte
	var score float64
	for i := 0; i < 10; i++ {
		sym := samples[i*240 : (i+1)*240]
		t, q := detectTone(sym, 50, freqOff, i)
		tones[i] = t
		score += q
	}
	score /= 10
	b0 := tones[0]<<6 | tones[1]<<4 | tones[2]<<2 | tones[3]
	b1 := tones[5]<<6 | tones[6]<<4 | tones[7]<<2 | tones[8]
	if tones[4] != TypeParity(b0) || tones[9] != TypeParity(b0) {
		return 0, 0, score, false
	}
	if _, ok := Lookup(b0); !ok {
		return 0, 0, score, false
	}
	return b0, b0 ^ b1, score, score >= 0.35
}

func demodFSK(samples []int16, baud int, freqOff float64) []byte {
	sps := SampleRate / baud
	nsym := len(samples) / sps
	return demodFSKClock(samples, baud, freqOff, float64(sps), nsym)
}

func demodFSKClock(samples []int16, baud int, freqOff, sps float64, nsym int) []byte {
	if sps < 8 {
		sps = float64(SampleRate / baud)
	}
	nbytes := nsym / 4
	out := make([]byte, nbytes)
	nom := SampleRate / baud
	for i := 0; i < nbytes; i++ {
		var b byte
		for k := 0; k < 4; k++ {
			symIndex := i*4 + k
			start := int(float64(symIndex)*sps + 0.5)
			end := start + nom
			if start < 0 {
				start = 0
			}
			if end > len(samples) {
				end = len(samples)
			}
			if end-start < nom/2 {
				return out
			}
			sym := samples[start:end]
			idx := k
			if baud == 600 {
				idx = 0 // 600 baud does not invert alternate symbols
			}
			t, _ := detectTone(sym, baud, freqOff, idx)
			b |= t << (2 * (3 - k))
		}
		out[i] = b
	}
	return out
}

func timingDeltas(max int) []int {
	out := make([]int, 0, 2*max+1)
	out = append(out, 0)
	for d := 1; d <= max; d++ {
		out = append(out, d, -d)
	}
	return out
}

func cfoNeighborhood(freqOff float64) []float64 {
	out := []float64{freqOff}
	for d := 2.0; d <= 12; d += 2 {
		out = append(out, freqOff-d, freqOff+d)
	}
	return out
}

// FrameLen returns the PCM length of a modulated frame, including leader.
func FrameLen(t byte, leaderMs int) int {
	return frameSampleLen(t, leaderMs)
}

func detectTone(sym []int16, baud int, freqOff float64, symIndex int) (byte, float64) {
	var freqs [4]float64
	switch baud {
	case 50:
		freqs = tone50
	case 100:
		freqs = tone100
	case 600:
		freqs = tone600
	default:
		freqs = tone50
	}
	work := sym
	if baud != 600 && symIndex&1 == 1 {
		work = make([]int16, len(sym))
		for i, s := range sym {
			work[i] = -s
		}
	}
	var mag [4]float64
	sum := 0.0
	for i := 0; i < 4; i++ {
		mag[i] = goertzel(work, freqs[i]+freqOff)
		sum += mag[i]
	}
	best := 0
	for i := 1; i < 4; i++ {
		if mag[i] > mag[best] {
			best = i
		}
	}
	q := 0.0
	if sum > 0 {
		q = mag[best] / sum
	}
	return byte(best), q
}

func goertzel(samples []int16, freq float64) float64 {
	w := 2 * math.Pi * freq / SampleRate
	coeff := 2 * math.Cos(w)
	var s0, s1, s2 float64
	for _, x := range samples {
		s0 = float64(x) + coeff*s1 - s2
		s2 = s1
		s1 = s0
	}
	power := s1*s1 + s2*s2 - coeff*s1*s2
	if power < 0 {
		return 0
	}
	return math.Sqrt(power)
}

func frameSampleLen(t byte, leaderMs int) int {
	info, ok := Lookup(t)
	if !ok {
		return leaderMs*SampleRate/1000 + 10*240
	}
	n := leaderMs*SampleRate/1000 + 10*240
	need := EncodedBodyLen(t)
	if need > 0 && info.Baud > 0 {
		if IsPSK(t) {
			n += PSKBodySymbols(t) * pskSamplesPerSym
		} else {
			n += need * 4 * (SampleRate / info.Baud)
		}
	}
	return n
}
