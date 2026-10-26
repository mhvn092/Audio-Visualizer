package ear

import (
	"sync/atomic"
	"time"

	"visualizer/internal/clock"
)

// AudioFeatures is aliased to clock.Features for backward compatibility.
type AudioFeatures = clock.Features

// Analyzer manages STFT, feature extraction, and tempo tracking on incoming audio sample streams.
type Analyzer struct {
	sampleRate float64
	stft       *STFT
	features   *FeatureExtractor
	tempo      *TempoTracker

	// Preallocated sample accumulation buffer (capacity 16384)
	sampleBuffer []float32
	hopDuration  time.Duration

	procNanos atomic.Int64 // wall time spent in the last ProcessSamples call
}

// NewAnalyzer creates an Analyzer initialized for the given sample rate.
func NewAnalyzer(sampleRate float64) *Analyzer {
	stft := NewSTFT()
	fe := NewFeatureExtractor(sampleRate)
	tt := NewTempoTracker(sampleRate)

	hopDur := time.Duration(float64(HopSize) / sampleRate * float64(time.Second))

	return &Analyzer{
		sampleRate:   sampleRate,
		stft:         stft,
		features:     fe,
		tempo:        tt,
		sampleBuffer: make([]float32, 0, 16384),
		hopDuration:  hopDur,
	}
}

// GetFeatures returns the latest lock-free snapshot of audio features.
func (a *Analyzer) GetFeatures() clock.Features {
	return a.features.GetFeatures()
}

// LatencyMs estimates audio-to-analysis latency: the STFT window group delay
// (half a window) plus the measured processing time of the last call.
func (a *Analyzer) LatencyMs() float64 {
	groupDelay := float64(FFTSize/2) / a.sampleRate * 1000.0
	return groupDelay + float64(a.procNanos.Load())/1e6
}

// GetClock returns the latest lock-free snapshot of the musical clock.
func (a *Analyzer) GetClock() clock.Clock {
	return a.tempo.GetClock()
}

// Reset clears onset histories and phase (used on seek or track change).
func (a *Analyzer) Reset() {
	a.sampleBuffer = a.sampleBuffer[:0]
	a.features.Reset()
	a.tempo.Reset()
}

// ProcessSamples receives incoming mono float32 samples, slides the 2048-sample window
// in 256-sample hops, runs STFT, extracts features, and updates tempo tracking.
// Zero heap allocations in the hot path.
func (a *Analyzer) ProcessSamples(samples []float32, t time.Duration, isSilent bool, isDiscontinuity bool) {
	procStart := time.Now()
	defer func() { a.procNanos.Store(int64(time.Since(procStart))) }()

	if isDiscontinuity {
		a.features.Reset()
		a.tempo.Reset()
	}

	// t is the timestamp of samples[0]; the buffer may still hold older samples,
	// so the first window starts earlier than t by the buffered duration.
	buffered := time.Duration(float64(len(a.sampleBuffer)) / a.sampleRate * float64(time.Second))
	windowStart := t - buffered
	halfWindow := time.Duration(float64(FFTSize/2) / a.sampleRate * float64(time.Second))

	a.sampleBuffer = append(a.sampleBuffer, samples...)

	for len(a.sampleBuffer) >= FFTSize {
		window := a.sampleBuffer[:FFTSize]

		// 1. STFT (zero alloc)
		mags := a.stft.ProcessWindow(window)

		// 2. Feature extraction, stamped with the window-center audio time (zero alloc)
		feat := a.features.ProcessHop(mags, windowStart+halfWindow, isSilent)

		// 3. Beat / Tempo tracking (zero alloc)
		_ = a.tempo.ProcessHop(feat)

		// Slide buffer by HopSize (256) (zero alloc)
		copy(a.sampleBuffer, a.sampleBuffer[HopSize:])
		a.sampleBuffer = a.sampleBuffer[:len(a.sampleBuffer)-HopSize]

		windowStart += a.hopDuration
	}

	// Safety clamp: keep at most FFTSize * 2 to prevent unbounded growth if caller overfeeds
	if len(a.sampleBuffer) > FFTSize*2 {
		excess := len(a.sampleBuffer) - FFTSize
		copy(a.sampleBuffer, a.sampleBuffer[excess:])
		a.sampleBuffer = a.sampleBuffer[:FFTSize]
	}
}
