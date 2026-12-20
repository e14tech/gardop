package status

import (
	"math"
	"sync"
)

const (
	// FFTSize is the waterfall transform length.
	FFTSize = 1024
	// SampleRate is the ARDOP PCM rate used by the waterfall.
	SampleRate = 12000
	// WaterfallMinHz is the reported lower edge of the waterfall span.
	WaterfallMinHz = 300
	// WaterfallMaxHz is the reported upper edge of the waterfall span.
	WaterfallMaxHz = 2800
	fftFloorDB     = -100.0
	fftCeilDB      = 0.0
	pcmFullScale   = 32768.0
)

// BinHz is the FFT bin spacing at 12 kHz / 1024 (11.71875 Hz).
const BinHz = float64(SampleRate) / float64(FFTSize)

var (
	fftOnce   sync.Once
	hann      [FFTSize]float64
	hannSum   float64
	twiddleRe [FFTSize / 2]float64
	twiddleIm [FFTSize / 2]float64
	firstBin  int
	lastBin   int
)

func initFFT() {
	fftOnce.Do(func() {
		for i := 0; i < FFTSize; i++ {
			hann[i] = 0.5 * (1 - math.Cos(2*math.Pi*float64(i)/float64(FFTSize-1)))
			hannSum += hann[i]
		}
		for k := 0; k < FFTSize/2; k++ {
			ang := -2 * math.Pi * float64(k) / float64(FFTSize)
			twiddleRe[k] = math.Cos(ang)
			twiddleIm[k] = math.Sin(ang)
		}
		firstBin = 0
		for k := 0; k <= FFTSize/2; k++ {
			if float64(k)*BinHz >= WaterfallMinHz {
				firstBin = k
				break
			}
		}
		lastBin = firstBin
		for k := firstBin; k <= FFTSize/2; k++ {
			if float64(k)*BinHz > WaterfallMaxHz {
				break
			}
			lastBin = k
		}
	})
}

// WaterfallBinCount is the number of FFT bins covering 300–2800 Hz.
func WaterfallBinCount() int {
	initFFT()
	return lastBin - firstBin + 1
}

// WaterfallFirstBin is the FFT index of the first reported waterfall bin.
func WaterfallFirstBin() int {
	initFFT()
	return firstBin
}

// WaterfallLastBin is the FFT index of the last reported waterfall bin.
func WaterfallLastBin() int {
	initFFT()
	return lastBin
}

// BinFrequency returns the centre frequency of FFT bin k.
func BinFrequency(k int) float64 {
	return float64(k) * BinHz
}

// ToneWaterfallIndex returns the waterfall-array index nearest freqHz.
func ToneWaterfallIndex(freqHz float64) int {
	initFFT()
	k := int(math.Round(freqHz / BinHz))
	if k < firstBin {
		k = firstBin
	}
	if k > lastBin {
		k = lastBin
	}
	return k - firstBin
}

// WaterfallBins computes a 1024-point Hann-windowed FFT of 12 kHz PCM and
// returns dBFS values for bins covering 300–2800 Hz, rounded to 1 decimal
// and clamped to [-100, 0]. Short inputs are zero-padded; extra samples
// use the most recent FFTSize values.
func WaterfallBins(samples []int16) []float64 {
	initFFT()
	var windowed [FFTSize]float64
	n := len(samples)
	off := 0
	if n > FFTSize {
		off = n - FFTSize
		n = FFTSize
	}
	pad := FFTSize - n
	for i := 0; i < n; i++ {
		windowed[pad+i] = (float64(samples[off+i]) / pcmFullScale) * hann[pad+i]
	}
	re, im := fftRadix2(windowed[:])
	out := make([]float64, lastBin-firstBin+1)
	scale := 2.0 / hannSum
	for k := firstBin; k <= lastBin; k++ {
		mag := math.Hypot(re[k], im[k]) * scale
		if k == 0 || k == FFTSize/2 {
			mag *= 0.5
		}
		db := fftFloorDB
		if mag > 0 {
			db = 20 * math.Log10(mag)
		}
		out[k-firstBin] = round1(clamp(db, fftFloorDB, fftCeilDB))
	}
	return out
}

// PeakIndex returns the index of the maximum value in bins, or -1 if empty.
func PeakIndex(bins []float64) int {
	if len(bins) == 0 {
		return -1
	}
	best := 0
	for i := 1; i < len(bins); i++ {
		if bins[i] > bins[best] {
			best = i
		}
	}
	return best
}

// EstimateSNR returns a simple peak-minus-median SNR in dB from waterfall bins.
func EstimateSNR(bins []float64) float64 {
	if len(bins) == 0 {
		return 0
	}
	peak := bins[PeakIndex(bins)]
	cp := append([]float64(nil), bins...)
	// insertion sort is fine for ~213 bins and avoids extra imports.
	for i := 1; i < len(cp); i++ {
		v := cp[i]
		j := i
		for j > 0 && cp[j-1] > v {
			cp[j] = cp[j-1]
			j--
		}
		cp[j] = v
	}
	median := cp[len(cp)/2]
	snr := peak - median
	if snr < 0 {
		return 0
	}
	return round1(snr)
}

func fftRadix2(in []float64) (re, im []float64) {
	re = make([]float64, FFTSize)
	im = make([]float64, FFTSize)
	copy(re, in)
	// bit-reversal permutation
	j := 0
	for i := 1; i < FFTSize; i++ {
		bit := FFTSize >> 1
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
	for size := 2; size <= FFTSize; size <<= 1 {
		half := size >> 1
		step := FFTSize / size
		for i := 0; i < FFTSize; i += size {
			for k := 0; k < half; k++ {
				t := k * step
				wr, wi := twiddleRe[t], twiddleIm[t]
				jr := re[i+k+half]
				ji := im[i+k+half]
				tr := wr*jr - wi*ji
				ti := wr*ji + wi*jr
				re[i+k+half] = re[i+k] - tr
				im[i+k+half] = im[i+k] - ti
				re[i+k] += tr
				im[i+k] += ti
			}
		}
	}
	return re, im
}
