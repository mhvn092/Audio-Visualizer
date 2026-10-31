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

func TestPauseDecayWithinOneSecond(t *testing.T) {
	const sr = 48000.0
	a := NewAnalyzer(sr)

	// 2 seconds of loud multi-tone signal
	chunk := make([]float32, 480) // 10 ms packet
	var curT time.Duration
	for p := 0; p < 200; p++ {
		for i := range chunk {
			tSec := float64(p*len(chunk)+i) / sr
			chunk[i] = float32(0.8*math.Sin(2*math.Pi*80*tSec) + 0.5*math.Sin(2*math.Pi*440*tSec) + 0.3*math.Sin(2*math.Pi*4000*tSec))
		}
		a.ProcessSamples(chunk, curT, false, false)
		curT += 10 * time.Millisecond
	}

	active := a.GetFeatures()
	if active.Silent || active.Bass < 0.1 {
		t.Fatalf("expected active features before pause, got Silent=%v Bass=%.3f", active.Silent, active.Bass)
	}

	// Simulate 1 second of silence (as produced by zero-fill after 50 ms idle or AUDCLNT_BUFFERFLAGS_SILENT)
	zeros := make([]float32, 480)
	for p := 0; p < 100; p++ {
		a.ProcessSamples(zeros, curT, true, false)
		curT += 10 * time.Millisecond
	}

	rest := a.GetFeatures()
	if !rest.Silent {
		t.Errorf("expected Silent=true after 1s pause")
	}
	if rest.Bass > 0.02 || rest.Mid > 0.02 || rest.Treble > 0.02 || rest.Onset > 0.02 || rest.Loudness > 0.02 {
		t.Errorf("expected all features <= 0.02 after 1s pause, got Bass=%.4f Mid=%.4f Treble=%.4f Onset=%.4f Loudness=%.4f",
			rest.Bass, rest.Mid, rest.Treble, rest.Onset, rest.Loudness)
	}
	for i, b := range rest.Bands {
		if b > 0.02 {
			t.Errorf("band %d = %.4f > 0.02 after 1s pause", i, b)
			break
		}
	}
}
