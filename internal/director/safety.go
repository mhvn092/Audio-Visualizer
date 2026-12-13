package director

import (
	"time"
)

// SafetyConfig configures non-negotiable epilepsy/photosensitivity caps across Stage, Plates, and Room.
type SafetyConfig struct {
	MaxFlashesPerSec int           // Hard limit: 3 (art-direction.md §7)
	TargetFlashesSec int           // Soft target: 2
	MaxLuminanceStep float32       // Max per-frame white flash amplitude [0..1]
	StrobeOff        bool          // Global user strobe-off switch
	ReducedMotion    bool          // OS reduced-motion setting default
	MinFlashGap      time.Duration // Minimum spacing between full flashes
}

// DefaultSafetyConfig returns strict art-direction.md §7 defaults.
func DefaultSafetyConfig() SafetyConfig {
	return SafetyConfig{
		MaxFlashesPerSec: 3,
		TargetFlashesSec: 2,
		MaxLuminanceStep: 0.85,
		MinFlashGap:      180 * time.Millisecond,
	}
}

// SafetyLimiter is an allocation-free sliding-window limiter guarding every output frame & plate.
type SafetyLimiter struct {
	cfg        SafetyConfig
	ring       [16]time.Duration // fixed ring of recent emitted flash timestamps
	ringCount  int
	lastFlash  time.Duration
	hasFlashed bool
	suppressed int
}

// NewSafetyLimiter initializes a SafetyLimiter with clamped hard ceiling (<= 3 flashes/s).
func NewSafetyLimiter(cfg SafetyConfig) *SafetyLimiter {
	if cfg.MaxFlashesPerSec <= 0 || cfg.MaxFlashesPerSec > 3 {
		cfg.MaxFlashesPerSec = 3
	}
	if cfg.MaxLuminanceStep <= 0 || cfg.MaxLuminanceStep > 1.0 {
		cfg.MaxLuminanceStep = 0.85
	}
	if cfg.MinFlashGap <= 0 {
		cfg.MinFlashGap = 180 * time.Millisecond
	}
	return &SafetyLimiter{cfg: cfg}
}

// SetStrobeOff toggles global strobe suppression cleanly at runtime.
func (s *SafetyLimiter) SetStrobeOff(off bool) {
	s.cfg.StrobeOff = off
}

// SetReducedMotion toggles OS reduced-motion safety suppression.
func (s *SafetyLimiter) SetReducedMotion(reduced bool) {
	s.cfg.ReducedMotion = reduced
}

// Evaluate gates a requested flash & plate luminance multiplier at timestamp `now` without heap allocs.
// Returns (allowedFlash [0..MaxLuminanceStep], plateDimFactor [0.35..1.0], flashesInLastSec).
func (s *SafetyLimiter) Evaluate(now time.Duration, requestedFlash float32, plateHasBrightPulse bool) (float32, float32, int) {
	// Prune entries older than 1 second from fixed array.
	cutoff := now - time.Second
	writeIdx := 0
	for i := 0; i < s.ringCount; i++ {
		if s.ring[i] > cutoff && s.ring[i] <= now {
			s.ring[writeIdx] = s.ring[i]
			writeIdx++
		}
	}
	s.ringCount = writeIdx

	if s.cfg.StrobeOff || s.cfg.ReducedMotion {
		if requestedFlash > 0.05 {
			s.suppressed++
		}
		plateDim := float32(1.0)
		if plateHasBrightPulse {
			plateDim = 0.45
		}
		return 0, plateDim, s.ringCount
	}

	if requestedFlash <= 0.05 {
		return 0, 1.0, s.ringCount
	}

	// Enforce hard MaxFlashesPerSec <= 3 inside 1 s window AND minimum inter-flash gap.
	tooSoon := s.hasFlashed && (now-s.lastFlash) < s.cfg.MinFlashGap
	atLimit := s.ringCount >= s.cfg.MaxFlashesPerSec
	if tooSoon || atLimit {
		s.suppressed++
		plateDim := float32(1.0)
		if plateHasBrightPulse {
			plateDim = 0.40
		}
		return 0, plateDim, s.ringCount
	}

	outFlash := requestedFlash
	if outFlash > s.cfg.MaxLuminanceStep {
		outFlash = s.cfg.MaxLuminanceStep
	}
	if s.ringCount < len(s.ring) {
		s.ring[s.ringCount] = now
		s.ringCount++
	}
	s.lastFlash = now
	s.hasFlashed = true

	// Soft-dim plate slightly if we already reached TargetFlashesSec.
	plateDim := float32(1.0)
	if plateHasBrightPulse && s.ringCount > s.cfg.TargetFlashesSec {
		plateDim = 0.65
	}
	return outFlash, plateDim, s.ringCount
}

// SuppressedTotal returns total blocked flash impulses since creation.
func (s *SafetyLimiter) SuppressedTotal() int {
	return s.suppressed
}

// ScanPlateLumaSequence audits a pre-rendered plate's sampled mean luma curve (at sampleHz)
// for safety compliance (<= 3 upward luminance flash spikes per 1 s window).
func ScanPlateLumaSequence(luma []float32, sampleHz float64) (violations int, peakRate int) {
	if len(luma) < 3 || sampleHz <= 0 {
		return 0, 0
	}
	lim := NewSafetyLimiter(DefaultSafetyConfig())
	step := time.Duration(float64(time.Second) / sampleHz)
	for i := 1; i < len(luma); i++ {
		delta := luma[i] - luma[i-1]
		if delta >= 0.35 {
			t := time.Duration(i) * step
			allowed, _, count := lim.Evaluate(t, delta, false)
			if count > peakRate {
				peakRate = count
			}
			if allowed == 0 {
				violations++
			}
		}
	}
	return violations, peakRate
}
