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
// and, for 4FSK bodies, the payload.
func Demodulate(samples []int16) (Decoded, error) {
	if len(samples) < 240*8 {
		return Decoded{}, fmt.Errorf("frame: buffer too short")
	}
	// Give the body decoder a little slack if sync lands a few samples late.
	padded := make([]int16, len(samples)+64)
	copy(padded, samples)
	samples = padded
	start, freqOff, ok := findLeader(samples)
	if !ok {
		return Decoded{}, fmt.Errorf("frame: leader not found")
	}
	return demodulateAt(samples, start, freqOff)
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
		if info.Mod != Mod4FSK {
			return Decoded{
				Type: ft, SessionID: sid, Name: info.Name,
				Encoded: enc, Offset: start, Quality: int(score * 100),
			}, nil
		}
		sps := SampleRate / info.Baud
		nsym := need * 4
		if bodyStart+nsym*sps > len(samples) {
			return Decoded{}, fmt.Errorf("frame: truncated %s body", info.Name)
		}
		body, payload, err := decodeFSKBody(samples, bodyStart, info, ft, freqOff)
		if err != nil {
			return Decoded{}, err
		}
		enc = append(enc, body...)
		return Decoded{
			Type: ft, SessionID: sid, Name: info.Name,
			Payload: payload, Encoded: enc, Offset: start,
			Quality: int(score * 100),
		}, nil
	}
	return Decoded{
		Type: ft, SessionID: sid, Name: info.Name,
		Encoded: enc, Offset: start, Quality: int(score * 100),
	}, nil
}

func findLeader(samples []int16) (int, float64, bool) {
	const sym = 240
	if len(samples) < 8*sym {
		return 0, 0, false
	}
	// Prefer coherent correlation when the leader phase pattern is intact.
	if pos, off, ok := findLeaderNCC(samples); ok {
		return pos, off, true
	}
	// Frequency-shifted leaders keep the two-tone envelope even when the
	// phase-reset template no longer correlates. Detect that envelope.
	return findLeaderEnvelope(samples)
}

func findLeaderNCC(samples []int16) (int, float64, bool) {
	limit := len(samples) - 12*240
	if limit < 0 {
		return 0, 0, false
	}
	bestPos := -1
	bestNCC := 0.0
	bestOff := 0.0
	for _, off := range []float64{0, -8, 8, -16, 16, -4, 4, -12, 12} {
		lead, leadE := leaderTemplate(off)
		for pos := 0; pos <= limit; pos += 8 {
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
	lo := bestPos - 8
	if lo < 0 {
		lo = 0
	}
	hi := bestPos + 8
	if hi > limit {
		hi = limit
	}
	for p := lo; p <= hi; p++ {
		v := nccAt(samples, p, lead, leadE)
		if v > bestNCC {
			bestNCC = v
			bestPos = p
		}
	}
	return bestPos, bestOff, true
}

func findLeaderEnvelope(samples []int16) (int, float64, bool) {
	const sym = 240
	nwin := len(samples) / sym
	if nwin < 8 {
		return 0, 0, false
	}
	scores := make([]float64, nwin)
	offs := make([]float64, nwin)
	for i := 0; i < nwin; i++ {
		win := samples[i*sym : (i+1)*sym]
		best, bestOff := 0.0, 0.0
		for _, off := range []float64{0, -8, 8, -16, 16} {
			eLead := goertzel(win, 1475+off) + goertzel(win, 1525+off)
			eSide := goertzel(win, 1350+off) + goertzel(win, 1650+off) + 1
			sc := eLead / (eLead + eSide)
			if sc > best {
				best, bestOff = sc, off
			}
		}
		scores[i] = best
		offs[i] = bestOff
	}
	run := 0
	start := 0
	for i := 0; i < nwin; i++ {
		if scores[i] > 0.62 {
			if run == 0 {
				start = i
			}
			run++
			if run >= 6 {
				// Back up to the first strong symbol of this run.
				off := offs[start]
				return start * sym, off, true
			}
		} else {
			run = 0
		}
	}
	return 0, 0, false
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
	offsets := []float64{freqOff, 0, freqOff - 4, freqOff + 4, -8, 8, -16, 16}
	for _, nsym := range order {
		hs := leaderStart + nsym*240
		if hs < 0 || hs+10*240 > len(samples) {
			continue
		}
		bestStart, bestType, bestSID, bestScore, bestOff := -1, byte(0), byte(0), -1.0, freqOff
		for _, off := range offsets {
			for delta := -16; delta <= 16; delta++ {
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
	for _, off := range []float64{freqOff, 0, freqOff - 4, freqOff + 4} {
		for delta := -8; delta <= 8; delta++ {
			start := bodyStart + delta
			if start < 0 || start+nsym*sps > len(samples) {
				continue
			}
			body := demodFSK(samples[start:start+nsym*sps], info.Baud, off)
			enc := append([]byte{frameType, 0}, body...)
			payload, err := DecodeBody(frameType, enc)
			if err == nil {
				return body, payload, nil
			}
			lastErr = err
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
	nbytes := nsym / 4
	out := make([]byte, nbytes)
	for i := 0; i < nbytes; i++ {
		var b byte
		for k := 0; k < 4; k++ {
			sym := samples[(i*4+k)*sps : (i*4+k+1)*sps]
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
		n += need * 4 * (SampleRate / info.Baud)
	}
	return n
}
