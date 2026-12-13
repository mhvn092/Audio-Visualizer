package ear

import (
	"math"
	"testing"
)

func TestSTFT_FrequencyPeak(t *testing.T) {
	stft := NewSTFT()
	sampleRate := 48000.0
	targetFreq := 440.0 // A4
	samples := make([]float32, FFTSize)

	for i := 0; i < FFTSize; i++ {
		tSec := float64(i) / sampleRate
		samples[i] = float32(math.Sin(2.0 * math.Pi * targetFreq * tSec))
	}

	mags := stft.ProcessWindow(samples)
	if len(mags) != NumBins {
		t.Fatalf("expected %d bins, got %d", NumBins, len(mags))
	}

	expectedBin := int(math.Round(targetFreq * float64(FFTSize) / sampleRate))
	maxBin := 0
	maxVal := 0.0
	for i := 0; i < len(mags); i++ {
		if mags[i] > maxVal {
			maxVal = mags[i]
			maxBin = i
		}
	}

	if math.Abs(float64(maxBin-expectedBin)) > 1 {
		t.Errorf("peak bin = %d, expected near %d", maxBin, expectedBin)
	}
}

func BenchmarkSTFT_ProcessWindow(b *testing.B) {
	stft := NewSTFT()
	samples := make([]float32, FFTSize)
	for i := 0; i < FFTSize; i++ {
		samples[i] = float32(math.Sin(float64(i) * 0.1))
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = stft.ProcessWindow(samples)
	}
}
