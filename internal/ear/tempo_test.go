package ear

import (
	"math"
	"testing"
	"time"

	"visualizer/internal/clock"
)

func TestTempoTracker_128BPM(t *testing.T) {
	sampleRate := 48000.0
	tt := NewTempoTracker(sampleRate)

	targetBPM := 128.0
	beatIntervalSec := 60.0 / targetBPM
	hopDurationSec := float64(HopSize) / sampleRate

	totalSec := 8.0 // 8 seconds of simulated audio
	totalHops := int(totalSec / hopDurationSec)

	var lastClock clock.Clock
	lockedTime := -1.0

	for h := 0; h < totalHops; h++ {
		tSec := float64(h) * hopDurationSec
		tDur := time.Duration(tSec * float64(time.Second))

		// Synthesize kick onset on the beat
		phaseInBeat := math.Mod(tSec, beatIntervalSec) / beatIntervalSec
		var kick float32
		if phaseInBeat < 0.05 || phaseInBeat > 0.95 {
			kick = 0.9
		}

		feat := clock.Features{
			T:    tDur,
			Kick: kick,
		}

		lastClock = tt.ProcessHop(feat)

		// Check lock condition: BPM within +/- 2 BPM of 128
		if math.Abs(float64(lastClock.BPM-float32(targetBPM))) <= 2.0 && lastClock.TempoConf > 0.4 {
			if lockedTime < 0 {
				lockedTime = tSec
			}
		}
	}

	t.Logf("Final BPM: %.2f, Confidence: %.2f, Locked at: %.2fs", lastClock.BPM, lastClock.TempoConf, lockedTime)

	if math.Abs(float64(lastClock.BPM-float32(targetBPM))) > 3.0 {
		t.Errorf("expected BPM near %.1f, got %.1f", targetBPM, lastClock.BPM)
	}

	if lockedTime < 0 || lockedTime > 4.5 {
		t.Errorf("expected lock within 4.5s, locked at %.2fs", lockedTime)
	}
}

func BenchmarkTempoTracker_ProcessHop(b *testing.B) {
	tt := NewTempoTracker(48000.0)
	feat := clock.Features{
		T:    5 * time.Millisecond,
		Kick: 0.8,
	}

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		feat.T += 5 * time.Millisecond
		_ = tt.ProcessHop(feat)
	}
}
