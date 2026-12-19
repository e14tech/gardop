package frame

import (
	"fmt"
	"math"
)

const (
	ampFSK    = 26000 * 1.1
	ampLeader = 26000 * 0.55
)

var (
	tone50  = [4]float64{1425, 1475, 1525, 1575}
	tone100 = [4]float64{1350, 1450, 1550, 1650}
	tone600 = [4]float64{600, 1200, 1800, 2400}
)

// Modulate renders an encoded frame to 12 kHz PCM, including leader and header.
func Modulate(enc Encoded, leaderMs int) ([]int16, error) {
	info, ok := Lookup(enc.Type)
	if !ok {
		return nil, fmt.Errorf("frame: unknown type 0x%02X", enc.Type)
	}
	if leaderMs <= 0 {
		leaderMs = DefaultLeaderMs
	}
	if leaderMs < 100 {
		leaderMs = 100
	}
	leaderMs = (leaderMs / 20) * 20
	if leaderMs < 100 {
		leaderMs = 100
	}

	var out []int16
	out = append(out, leaderSamples(leaderMs/20)...)
	out = append(out, headerSamples(enc.Bytes[0], enc.Bytes[1])...)

	if len(enc.Bytes) > 2 {
		switch info.Mod {
		case Mod4FSK:
			out = append(out, fskBodySamples(info.Baud, enc.Bytes[2:])...)
		case Mod4PSK, Mod8PSK, Mod16QAM:
			body, err := pskBodySamples(info, enc.Bytes[2:])
			if err != nil {
				return nil, err
			}
			out = append(out, body...)
		default:
			return nil, fmt.Errorf("frame: unsupported modulation %s for %s", info.Mod, info.Name)
		}
	}
	return out, nil
}

func leaderSamples(nsym int) []int16 {
	tmpl := twoToneTemplate()
	sign := 1
	if nsym&1 == 1 {
		sign = -1
	}
	out := make([]int16, 0, nsym*240)
	for i := 0; i < nsym; i++ {
		s := sign
		if i == nsym-1 {
			s = -sign
		}
		for _, v := range tmpl {
			out = append(out, int16(s*int(v)))
		}
		sign = -sign
	}
	return out
}

func twoToneTemplate() [240]int16 {
	var t [240]int16
	for i := 0; i < 240; i++ {
		y := math.Sin(((1500.0 - 25) / 1500) * (float64(i) / 8.0 * 2 * math.Pi))
		z := math.Sin(((1500.0 + 25) / 1500) * (float64(i) / 8.0 * 2 * math.Pi))
		t[i] = int16(math.Round(ampLeader * (y - z)))
	}
	return t
}

func headerSamples(b0, b1 byte) []int16 {
	out := make([]int16, 0, 10*240)
	sym := 0
	for _, b := range []byte{b0, b1} {
		mask := byte(0xC0)
		for k := 0; k < 5; k++ {
			var tone byte
			if k < 4 {
				tone = (mask & b) >> (2 * (3 - k))
			} else {
				tone = TypeParity(b0) // ardopcf uses parity of the first header byte for both
			}
			out = append(out, toneSamples(50, tone, sym)...)
			mask >>= 2
			sym++
		}
	}
	return out
}

func fskBodySamples(baud int, data []byte) []int16 {
	sps := SampleRate / baud
	out := make([]int16, 0, len(data)*4*sps)
	sym := 0
	for _, b := range data {
		mask := byte(0xC0)
		for k := 0; k < 4; k++ {
			tone := (mask & b) >> (2 * (3 - k))
			if baud == 600 {
				out = append(out, toneSamples600(tone)...)
			} else {
				out = append(out, toneSamples(baud, tone, k)...)
			}
			mask >>= 2
			sym++
		}
	}
	return out
}

func toneSamples(baud int, tone byte, symIndex int) []int16 {
	var freqs [4]float64
	sps := 240
	switch baud {
	case 50:
		freqs = tone50
		sps = 240
	case 100:
		freqs = tone100
		sps = 120
	default:
		freqs = tone50
	}
	sign := 1.0
	if baud != 600 && symIndex&1 == 1 {
		sign = -1
	}
	freq := freqs[tone&3]
	out := make([]int16, sps)
	for n := 0; n < sps; n++ {
		ang := 2 * math.Pi * freq * float64(n) / SampleRate
		out[n] = int16(math.Round(sign * ampFSK * math.Sin(ang)))
	}
	return out
}

func toneSamples600(tone byte) []int16 {
	freq := tone600[tone&3]
	out := make([]int16, 20)
	for n := 0; n < 20; n++ {
		ang := 2 * math.Pi * freq * float64(n) / SampleRate
		out[n] = int16(math.Round(ampFSK * math.Sin(ang)))
	}
	return out
}

// ApplyFrequencyOffset shifts a real passband signal by hz using a Hilbert mixer.
func ApplyFrequencyOffset(samples []int16, hz float64) []int16 {
	n := 1
	for n < len(samples) {
		n <<= 1
	}
	re := make([]float64, n)
	im := make([]float64, n)
	for i, s := range samples {
		re[i] = float64(s)
	}
	fft(re, im, false)
	// Analytic signal: keep DC and Nyquist, double positive frequencies, zero negative.
	for i := 1; i < n/2; i++ {
		re[i] *= 2
		im[i] *= 2
	}
	for i := n/2 + 1; i < n; i++ {
		re[i] = 0
		im[i] = 0
	}
	fft(re, im, true)

	out := make([]int16, len(samples))
	for i := range samples {
		ang := 2 * math.Pi * hz * float64(i) / SampleRate
		v := re[i]*math.Cos(ang) - im[i]*math.Sin(ang)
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

func fft(re, im []float64, inverse bool) {
	n := len(re)
	j := 0
	for i := 1; i < n; i++ {
		bit := n >> 1
		for j&bit != 0 {
			j ^= bit
			bit >>= 1
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for length := 2; length <= n; length <<= 1 {
		ang := 2 * math.Pi / float64(length)
		if !inverse {
			ang = -ang
		}
		wlenRe := math.Cos(ang)
		wlenIm := math.Sin(ang)
		for i := 0; i < n; i += length {
			wRe, wIm := 1.0, 0.0
			for k := 0; k < length/2; k++ {
				uRe, uIm := re[i+k], im[i+k]
				vRe := re[i+k+length/2]*wRe - im[i+k+length/2]*wIm
				vIm := re[i+k+length/2]*wIm + im[i+k+length/2]*wRe
				re[i+k] = uRe + vRe
				im[i+k] = uIm + vIm
				re[i+k+length/2] = uRe - vRe
				im[i+k+length/2] = uIm - vIm
				nRe := wRe*wlenRe - wIm*wlenIm
				wIm = wRe*wlenIm + wIm*wlenRe
				wRe = nRe
			}
		}
	}
	if inverse {
		inv := 1 / float64(n)
		for i := 0; i < n; i++ {
			re[i] *= inv
			im[i] *= inv
		}
	}
}

// AddAWGN adds Gaussian noise with the given standard deviation.
func AddAWGN(samples []int16, sigma float64, seed int64) []int16 {
	// Simple LCG Box-Muller so tests stay deterministic without math/rand races.
	state := uint64(seed)
	if state == 0 {
		state = 1
	}
	next := func() float64 {
		state = state*6364136223846793005 + 1
		return float64(state>>11) / float64(1<<53)
	}
	out := make([]int16, len(samples))
	for i, s := range samples {
		u1 := next()
		if u1 < 1e-12 {
			u1 = 1e-12
		}
		u2 := next()
		n := math.Sqrt(-2*math.Log(u1)) * math.Cos(2*math.Pi*u2) * sigma
		v := float64(s) + n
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
