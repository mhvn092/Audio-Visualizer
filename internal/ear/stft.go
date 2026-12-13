package ear

import (
	"math"
)

const (
	FFTSize = 2048
	HopSize = 256
	NumBins = FFTSize/2 + 1 // 1025 bins from DC to Nyquist
)

// STFT implements a zero-allocation, iterative radix-2 FFT with Hann windowing.
type STFT struct {
	fftSize    int
	window     []float64
	bitRev     []int
	cosTable   []float64
	sinTable   []float64
	realBuf    []float64
	imagBuf    []float64
	magnitudes []float64 // Length NumBins
}

// NewSTFT creates an STFT processor with precomputed twiddle factors and Hann window.
func NewSTFT() *STFT {
	s := &STFT{
		fftSize:    FFTSize,
		window:     make([]float64, FFTSize),
		bitRev:     make([]int, FFTSize),
		cosTable:   make([]float64, FFTSize/2),
		sinTable:   make([]float64, FFTSize/2),
		realBuf:    make([]float64, FFTSize),
		imagBuf:    make([]float64, FFTSize),
		magnitudes: make([]float64, NumBins),
	}

	// 1. Precompute periodic Hann window
	for i := 0; i < FFTSize; i++ {
		s.window[i] = 0.5 * (1.0 - math.Cos(2.0*math.Pi*float64(i)/float64(FFTSize)))
	}

	// 2. Precompute bit-reversal permutation (11 bits for 2048)
	bits := 0
	for (1 << bits) < FFTSize {
		bits++
	}
	for i := 0; i < FFTSize; i++ {
		rev := 0
		for b := 0; b < bits; b++ {
			if (i & (1 << b)) != 0 {
				rev |= (1 << (bits - 1 - b))
			}
		}
		s.bitRev[i] = rev
	}

	// 3. Precompute twiddle factors (forward FFT: e^(-2*pi*i*k/N))
	for k := 0; k < FFTSize/2; k++ {
		angle := -2.0 * math.Pi * float64(k) / float64(FFTSize)
		s.cosTable[k] = math.Cos(angle)
		s.sinTable[k] = math.Sin(angle)
	}

	return s
}

// ProcessWindow windows the given samples (must be at least FFTSize) and performs FFT.
// The result is stored in s.magnitudes without allocating.
func (s *STFT) ProcessWindow(samples []float32) []float64 {
	// Windowing into real buffer, zero imaginary buffer
	for i := 0; i < FFTSize; i++ {
		s.realBuf[i] = float64(samples[i]) * s.window[i]
		s.imagBuf[i] = 0
	}

	// In-place bit reversal permutation
	for i := 0; i < FFTSize; i++ {
		j := s.bitRev[i]
		if i < j {
			s.realBuf[i], s.realBuf[j] = s.realBuf[j], s.realBuf[i]
			s.imagBuf[i], s.imagBuf[j] = s.imagBuf[j], s.imagBuf[i]
		}
	}

	// Cooley-Tukey iterative butterfly stages
	for step := 2; step <= FFTSize; step <<= 1 {
		half := step >> 1
		tableStep := FFTSize / step

		for k := 0; k < FFTSize; k += step {
			for j := 0; j < half; j++ {
				idx := j * tableStep
				c := s.cosTable[idx]
				sn := s.sinTable[idx]

				tReal := s.realBuf[k+j+half]*c - s.imagBuf[k+j+half]*sn
				tImag := s.realBuf[k+j+half]*sn + s.imagBuf[k+j+half]*c

				uReal := s.realBuf[k+j]
				uImag := s.imagBuf[k+j]

				s.realBuf[k+j] = uReal + tReal
				s.imagBuf[k+j] = uImag + tImag
				s.realBuf[k+j+half] = uReal - tReal
				s.imagBuf[k+j+half] = uImag - tImag
			}
		}
	}

	// Calculate magnitudes for bins 0..FFTSize/2 (DC to Nyquist)
	for i := 0; i < NumBins; i++ {
		r := s.realBuf[i]
		im := s.imagBuf[i]
		s.magnitudes[i] = math.Sqrt(r*r + im*im)
	}

	return s.magnitudes
}
