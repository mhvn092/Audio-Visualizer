package ear

import (
	"math"
	"testing"
	"time"
)

func BenchmarkFeatureExtractor_ProcessHop(b *testing.B) {
	fe := NewFeatureExtractor(48000.0)
	mags := make([]float64, NumBins)
	for i := 0; i < NumBins; i++ {
		mags[i] = math.Sin(float64(i)*0.05) + 1.1
	}

	// Warm up history
	for i := 0; i < HistoryLength; i++ {
		fe.ProcessHop(mags, time.Duration(i)*5*time.Millisecond, false)
	}

	b.ResetTimer()
	b.ReportAllocs()

	t := time.Duration(0)
	dt := 5 * time.Millisecond
	for i := 0; i < b.N; i++ {
		t += dt
		_ = fe.ProcessHop(mags, t, false)
	}
}

func BenchmarkFullHopAnalysis(b *testing.B) {
	stft := NewSTFT()
	fe := NewFeatureExtractor(48000.0)
	samples := make([]float32, FFTSize)
	for i := 0; i < FFTSize; i++ {
		samples[i] = float32(math.Sin(float64(i) * 0.1))
	}

	// Warm up
	for i := 0; i < HistoryLength; i++ {
		mags := stft.ProcessWindow(samples)
		fe.ProcessHop(mags, time.Duration(i)*5*time.Millisecond, false)
	}

	b.ResetTimer()
	b.ReportAllocs()

	t := time.Duration(0)
	dt := 5 * time.Millisecond
	for i := 0; i < b.N; i++ {
		t += dt
		mags := stft.ProcessWindow(samples)
		_ = fe.ProcessHop(mags, t, false)
	}
}

func TestSilenceHandling(t *testing.T) {
	fe := NewFeatureExtractor(48000.0)
	mags := make([]float64, NumBins)
	for i := 0; i < NumBins; i++ {
		mags[i] = 1.0
	}

	for i := 0; i < 50; i++ {
		fe.ProcessHop(mags, time.Duration(i)*5*time.Millisecond, false)
	}

	// Process silence
	f := fe.ProcessHop(mags, 500*time.Millisecond, true)
	if !f.Silent {
		t.Errorf("expected Silent to be true on silent flag")
	}

	// Process 0-energy frame
	zeroMags := make([]float64, NumBins)
	fZero := fe.ProcessHop(zeroMags, 505*time.Millisecond, false)
	if !fZero.Silent {
		t.Errorf("expected Silent to be true on zero energy spectrum")
	}
}
