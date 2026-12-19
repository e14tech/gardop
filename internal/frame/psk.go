package frame

import (
	"fmt"
	"math"
)

const (
	pskSamplesPerSym = 120
	pskAmp           = 26000.0
)

// pskBodySamples renders a multi-carrier 100-baud 4PSK/8PSK/16QAM body.
// Each carrier opens with a phase-0 reference symbol, then differentially
// encoded symbols using the ardopcf 8-point phase grid. 16QAM halves the
// carrier magnitude when the raw symbol's bit 3 is set.
func pskBodySamples(info Info, body []byte) ([]int16, error) {
	bits := BitsPerSymbol(info.Mod)
	if bits == 0 {
		return nil, fmt.Errorf("frame: %s is not a PSK/QAM mode", info.Name)
	}
	freqs := PSKCarrierHz(info.Carriers)
	if len(freqs) != info.Carriers {
		return nil, fmt.Errorf("frame: unsupported carrier count %d", info.Carriers)
	}
	per := info.DataLen + 3 + info.RSLen
	need := info.Carriers * per
	if len(body) < need {
		return nil, fmt.Errorf("frame: short %s body", info.Name)
	}

	symbols := make([][]byte, info.Carriers)
	nsym := 0
	for c := 0; c < info.Carriers; c++ {
		symbols[c] = calcPSKSymbols(info.Mod, body[c*per:(c+1)*per])
		if nsym == 0 {
			nsym = len(symbols[c])
		}
	}

	scale := pskScale(info)
	out := make([]int16, 0, (1+nsym)*pskSamplesPerSym)
	// Reference symbol: phase 0, full magnitude, on every carrier.
	out = append(out, pskSymbolSamples(freqs, nil, scale)...)
	for m := 0; m < nsym; m++ {
		sym := make([]byte, info.Carriers)
		for c := 0; c < info.Carriers; c++ {
			sym[c] = symbols[c][m]
		}
		out = append(out, pskSymbolSamples(freqs, sym, scale)...)
	}
	return out, nil
}

func pskScale(info Info) float64 {
	switch info.Carriers {
	case 1:
		return 1.2
	case 2:
		if info.Mod == Mod16QAM {
			return 0.67
		}
		return 0.65
	case 4:
		return 0.4
	case 8:
		if info.Mod == Mod16QAM {
			return 0.27
		}
		return 0.25
	default:
		return 1
	}
}

func pskSymbolSamples(freqs []float64, symbols []byte, scale float64) []int16 {
	out := make([]int16, pskSamplesPerSym)
	for n := 0; n < pskSamplesPerSym; n++ {
		env := math.Sin(math.Pi * float64(n) / 119)
		var sum float64
		for i, freq := range freqs {
			phaseIdx := 0
			half := false
			if symbols != nil {
				phaseIdx = int(symbols[i] & 0x07)
				half = symbols[i]&0x08 != 0
			}
			ang := float64(phaseIdx)*math.Pi/4 + 2*math.Pi*freq*float64(n)/SampleRate
			v := pskAmp * env * math.Sin(ang)
			if half {
				v *= 0.5
			}
			sum += v
		}
		out[n] = int16(softClip(int(math.Round(sum * scale))))
	}
	return out
}

func softClip(v int) int {
	if v > 30000 {
		x := 30000 + int(20*math.Sqrt(float64(v-30000)))
		if x > 32700 {
			return 32700
		}
		return x
	}
	if v < -30000 {
		x := -30000 - int(20*math.Sqrt(float64(-(v+30000))))
		if x < -32700 {
			return -32700
		}
		return x
	}
	return v
}

// calcPSKSymbols maps one carrier's encoded bytes onto differential 8-phase
// symbols. 4PSK uses even phases (SymSet=2); 8PSK and 16QAM use all eight.
func calcPSKSymbols(mod Modulation, src []byte) []byte {
	bits := BitsPerSymbol(mod)
	symSet := 1
	if mod == Mod4PSK {
		symSet = 2
	}
	nsym := len(src) * 8 / bits
	out := make([]byte, nsym)
	var databuf uint16
	buffered := 0
	srcIdx := 0
	phase := 0
	for i := 0; i < nsym; i++ {
		if buffered < bits {
			databuf += uint16(src[srcIdx]) << (8 - buffered)
			srcIdx++
			buffered += 8
		}
		byt := byte(databuf >> (16 - bits))
		databuf <<= bits
		buffered -= bits
		phase = (phase + int(byt)*symSet) & 7
		sym := byte(phase)
		if mod == Mod16QAM {
			sym += byt & 0x08
		}
		out[i] = sym
	}
	return out
}

func decodePSKSymbols(mod Modulation, symbols []byte) []byte {
	bits := BitsPerSymbol(mod)
	symSet := 1
	if mod == Mod4PSK {
		symSet = 2
	}
	out := make([]byte, 0, len(symbols)*bits/8)
	var acc uint32
	nbits := 0
	prev := 0
	for _, sym := range symbols {
		phase := int(sym & 7)
		inc := (phase - prev) & 7
		prev = phase
		byt := inc / symSet
		if mod == Mod16QAM && sym&0x08 != 0 {
			byt |= 0x08
		}
		acc = (acc << bits) | uint32(byt)
		nbits += bits
		for nbits >= 8 {
			nbits -= 8
			out = append(out, byte(acc>>nbits))
			acc &= (1 << nbits) - 1
		}
	}
	return out
}

func decodePSKBody(samples []int16, bodyStart int, info Info, frameType byte, freqOff float64) ([]byte, []byte, int, error) {
	nsym := PSKBodySymbols(frameType)
	var lastErr error
	refined := refinePSKCFO(samples, bodyStart, info, freqOff)
	try := func(off, clock float64, deltas []int) ([]byte, []byte, int, bool) {
		span := int(float64(nsym)*clock) + 2
		for _, delta := range deltas {
			start := bodyStart + delta
			if start < 0 || start+span > len(samples) {
				continue
			}
			body, quality, err := demodPSKClock(samples, start, info, off, clock, nsym)
			if err != nil {
				lastErr = err
				continue
			}
			enc := append([]byte{frameType, 0}, body...)
			payload, err := DecodeBody(frameType, enc)
			if err == nil {
				return body, payload, quality, true
			}
			lastErr = err
		}
		return nil, nil, 0, false
	}
	if body, payload, quality, ok := try(refined, 120, []int{0}); ok {
		return body, payload, quality, nil
	}
	clocks := []float64{120, 119.75, 120.25, 119.5, 120.5}
	offs := []float64{refined, freqOff}
	offs = append(offs, cfoNeighborhood(refined)...)
	seen := map[int]bool{}
	for _, off := range offs {
		key := int(off * 10)
		if seen[key] {
			continue
		}
		seen[key] = true
		for _, clock := range clocks {
			if body, payload, quality, ok := try(off, clock, timingDeltas(16)); ok {
				return body, payload, quality, nil
			}
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("frame: truncated %s body", info.Name)
	}
	return nil, nil, 0, lastErr
}

func demodPSKClock(samples []int16, start int, info Info, freqOff, sps float64, nsym int) ([]byte, int, error) {
	freqs := PSKCarrierHz(info.Carriers)
	if len(freqs) != info.Carriers {
		return nil, 0, fmt.Errorf("frame: bad carrier plan")
	}
	per := info.DataLen + 3 + info.RSLen
	body := make([]byte, 0, info.Carriers*per)
	qualSum := 0
	qualN := 0
	for c, freq := range freqs {
		syms, q, err := demodPSKCarrier(samples, start, freq+freqOff, sps, nsym, info.Mod)
		if err != nil {
			return nil, 0, err
		}
		raw := decodePSKSymbols(info.Mod, syms)
		if len(raw) < per {
			return nil, 0, fmt.Errorf("frame: short %s carrier %d", info.Name, c)
		}
		body = append(body, raw[:per]...)
		qualSum += q
		qualN++
	}
	quality := 0
	if qualN > 0 {
		quality = qualSum / qualN
	}
	return body, quality, nil
}

type pskObs struct {
	phase float64
	mag   float64
}

func demodPSKCarrier(samples []int16, start int, freq, sps float64, nsym int, mod Modulation) ([]byte, int, error) {
	obs := make([]pskObs, nsym)
	for i := 0; i < nsym; i++ {
		s0 := start + int(float64(i)*sps+0.5)
		if s0 < 0 || s0+pskSamplesPerSym > len(samples) {
			return nil, 0, fmt.Errorf("frame: truncated PSK symbol")
		}
		obs[i] = correlatePSK(samples[s0:s0+pskSamplesPerSym], freq, s0)
	}
	refMag := obs[0].mag
	if refMag < 1 {
		refMag = 1
	}
	thresh := 0.75 * refMag
	out := make([]byte, nsym-1)
	var errSum float64
	step := math.Pi / 4
	if mod == Mod4PSK {
		step = math.Pi / 2
	}
	prevPhase := obs[0].phase
	absPhase := 0
	for i := 1; i < nsym; i++ {
		dphi := wrapPi(obs[i].phase - prevPhase)
		prevPhase = obs[i].phase
		var idx int
		if mod == Mod4PSK {
			idx = (int(math.Round(dphi/(math.Pi/2))) * 2) & 7
		} else {
			idx = int(math.Round(dphi/(math.Pi/4))) & 7
		}
		resid := math.Abs(wrapPi(dphi - float64(idx)*(math.Pi/4)))
		errSum += resid / step
		absPhase = (absPhase + idx) & 7
		sym := byte(absPhase)
		if mod == Mod16QAM {
			if obs[i].mag < thresh {
				sym |= 0x08
				thresh = (thresh*900 + obs[i].mag*150) / 1000
			} else {
				thresh = (thresh*900 + obs[i].mag*75) / 1000
			}
		}
		out[i-1] = sym
	}
	quality := 100 - int(errSum/float64(nsym-1)*100)
	if quality < 0 {
		quality = 0
	}
	if quality > 100 {
		quality = 100
	}
	return out, quality, nil
}

func correlatePSK(sym []int16, freq float64, absStart int) pskObs {
	var re, im float64
	for n, s := range sym {
		env := math.Sin(math.Pi * float64(n) / 119)
		// Mix against the same per-symbol carrier restart used by the
		// ardopcf templates: phase is measured at the start of the window.
		// Mix on the absolute sample clock so a carrier-frequency offset
		// remains a constant phase rotation rather than a per-symbol walk.
		ang := 2 * math.Pi * freq * float64(absStart+n) / SampleRate
		v := float64(s) * env
		re += v * math.Cos(ang)
		im += v * math.Sin(ang)
	}
	// TX is sin(φ+ωt), so atan2(Q,I) yields π/2-φ. Convert back to φ.
	return pskObs{phase: math.Pi/2 - math.Atan2(im, re), mag: math.Hypot(re, im)}
}

// refinePSKCFO estimates residual carrier offset from the unmodulated
// phase-0 reference symbol that opens every PSK/QAM body.
func refinePSKCFO(samples []int16, bodyStart int, info Info, freqOff float64) float64 {
	if bodyStart < 0 || bodyStart+pskSamplesPerSym > len(samples) {
		return freqOff
	}
	win := samples[bodyStart : bodyStart+pskSamplesPerSym]
	freqs := PSKCarrierHz(info.Carriers)
	bestOff, best := freqOff, -1.0
	for d := -36.0; d <= 36.0; d += 1 {
		var score float64
		for _, f := range freqs {
			score += goertzel(win, f+freqOff+d)
		}
		if score > best {
			best, bestOff = score, freqOff+d
		}
	}
	return bestOff
}

func wrapPi(x float64) float64 {
	for x > math.Pi {
		x -= 2 * math.Pi
	}
	for x < -math.Pi {
		x += 2 * math.Pi
	}
	return x
}

// ApplyFading multiplies samples by a slow raised-cosine envelope to model QSB.
func ApplyFading(samples []int16, depth float64, period int, seed int64) []int16 {
	if period < 8 {
		period = 8
	}
	if depth < 0 {
		depth = 0
	}
	if depth > 0.95 {
		depth = 0.95
	}
	phase := float64(seed%1000) / 1000 * 2 * math.Pi
	out := make([]int16, len(samples))
	for i, s := range samples {
		g := 1 - depth*0.5*(1+math.Sin(2*math.Pi*float64(i)/float64(period)+phase))
		v := float64(s) * g
		if v > 32767 {
			v = 32767
		}
		if v < -32768 {
			v = -32768
		}
		out[i] = int16(math.Round(v))
	}
	return out
}

// AddImpulseNoise injects sparse high-amplitude clicks to model QRN.
func AddImpulseNoise(samples []int16, every int, amp int16, seed int64) []int16 {
	if every < 1 {
		every = 1
	}
	state := uint64(seed)
	if state == 0 {
		state = 1
	}
	out := append([]int16(nil), samples...)
	for i := range out {
		state = state*6364136223846793005 + 1
		if int(state%uint64(every)) != 0 {
			continue
		}
		sign := int16(1)
		if state&0x100 != 0 {
			sign = -1
		}
		v := int(out[i]) + int(sign*amp)
		if v > 32767 {
			v = 32767
		}
		if v < -32768 {
			v = -32768
		}
		out[i] = int16(v)
	}
	return out
}
