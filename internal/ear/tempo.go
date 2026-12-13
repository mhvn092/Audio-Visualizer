package ear

import (
	"math"
	"sync/atomic"
	"time"

	"visualizer/internal/clock"
)

const (
	EnvBufLen   = 1536 // ~8.19 seconds at 187.5 Hz
	TempoIntHop = 94   // Autocorrelate every ~0.5 s (94 hops)
)

// TempoTracker tracks musical tempo (BPM), beat phase, downbeats, and bars using
// an autocorrelation comb filter and a phase-locked loop (PLL) driven by audio timestamps.
type TempoTracker struct {
	sampleRate float64
	hopRate    float64 // ~187.5 Hz

	// Onset envelope history (~8 seconds)
	envBuf    [EnvBufLen]float32
	envIdx    int
	envCount  int
	hopCount  int
	lastAudio time.Duration

	// BPM & autocorrelation state
	currentBPM    float32
	periodSec     float64 // 60.0 / currentBPM
	candidateBPM  float32
	candidateHops int
	tempoConf     float32
	pllErrorVar   float32 // Running variance of PLL errors
	tempoLocked   bool    // true once a first confident tempo has been adopted

	// Phase Lock Loop (PLL)
	beatPhase float32 // 0..1 within beat
	beatCount int64
	barCount  int
	beatInBar int // 0..3

	// Downbeat detection (accumulates kick energy & chroma shift per beat position mod 4)
	barWeights [4]float32
	prevChroma [12]float32

	// Preallocated published clock snapshots
	clockRing [3]clock.Clock
	ringIdx   int
	published atomic.Pointer[clock.Clock]
}

// NewTempoTracker initializes the tempo tracker and PLL.
func NewTempoTracker(sampleRate float64) *TempoTracker {
	hopRate := sampleRate / float64(HopSize)
	tt := &TempoTracker{
		sampleRate:  sampleRate,
		hopRate:     hopRate,
		currentBPM:  120.0,
		periodSec:   60.0 / 120.0,
		pllErrorVar: 0.1,
	}

	initial := &clock.Clock{
		BPM:       120.0,
		TempoConf: 0.0,
	}
	tt.published.Store(initial)

	return tt
}

// Reset clears phase and history (used on track change or seek)
func (tt *TempoTracker) Reset() {
	tt.envIdx = 0
	tt.envCount = 0
	tt.hopCount = 0
	tt.candidateHops = 0
	tt.tempoConf = 0
	tt.pllErrorVar = 0.1
	tt.tempoLocked = false
	tt.beatPhase = 0
	tt.beatCount = 0
	tt.barCount = 0
	tt.beatInBar = 0
	for i := range tt.barWeights {
		tt.barWeights[i] = 0
	}
}

// GetClock returns the latest atomic snapshot of the musical clock
func (tt *TempoTracker) GetClock() clock.Clock {
	if p := tt.published.Load(); p != nil {
		return *p
	}
	return clock.Clock{BPM: 120.0}
}

// ProcessHop updates the onset envelope, runs periodic autocorrelation, advances PLL,
// and locks phase onto kick and snare transients.
func (tt *TempoTracker) ProcessHop(feat clock.Features) clock.Clock {
	tt.hopCount++

	// 1. Compute onset envelope sample from kick and snare
	onset := feat.Kick*1.2 + feat.Snare*0.8
	if onset > 1.0 {
		onset = 1.0
	}
	tt.envBuf[tt.envIdx] = onset
	tt.envIdx = (tt.envIdx + 1) % EnvBufLen
	if tt.envCount < EnvBufLen {
		tt.envCount++
	}

	// 2. Periodic tempo re-estimation via autocorrelation every ~0.5 s
	if tt.hopCount%TempoIntHop == 0 && tt.envCount >= int(tt.hopRate*2.0) {
		tt.estimateTempo()
	}

	// 3. Advance PLL phase based on audio timestamps
	if tt.lastAudio > 0 && feat.T > tt.lastAudio {
		dt := feat.T - tt.lastAudio
		if dt < 100*time.Millisecond { // Discard giant skips
			phaseAdvance := float32(dt.Seconds() / tt.periodSec)
			tt.beatPhase += phaseAdvance
		}
	} else if tt.hopRate > 0 {
		// Fallback to nominal hop duration if timestamp not advanced
		tt.beatPhase += float32((1.0 / tt.hopRate) / tt.periodSec)
	}
	tt.lastAudio = feat.T

	// Check beat wrapping
	if tt.beatPhase >= 1.0 {
		tt.beatPhase -= 1.0
		tt.beatCount++
		tt.beatInBar = (tt.beatInBar + 1) % 4
		if tt.beatInBar == 0 {
			tt.barCount++
		}
	}

	// 4. PLL phase correction from detected kick/snare onsets
	if (feat.Kick > 0.25 || feat.Snare > 0.35) && !feat.Silent {
		// Map the onset to the nearest predicted beat: err in [-0.5, 0.5).
		// A dead zone here would let the loop get trapped locked onto the off-beat, so
		// the full beat is a capture range; gains drop when far from the predicted beat.
		var phaseErr float32
		if tt.beatPhase < 0.5 {
			phaseErr = tt.beatPhase // predicted beat fired just before this onset
		} else {
			phaseErr = tt.beatPhase - 1.0 // predicted beat is just ahead of this onset
		}

		phaseGain := float32(0.2)
		periodGain := float32(0.02)
		// While acquiring (high error variance) pull the phase in much harder.
		acq := tt.pllErrorVar / 0.01
		if acq > 1 {
			acq = 1
		}
		phaseGain += 0.5 * acq
		if phaseErr > 0.25 || phaseErr < -0.25 {
			phaseGain = 0.1 + 0.4*acq
			periodGain = 0 // too far off to trust for a tempo correction
		}

		{
			// Phase correction: move toward the onset
			tt.beatPhase -= phaseGain * phaseErr
			if tt.beatPhase < 0 {
				tt.beatPhase += 1.0
			} else if tt.beatPhase >= 1.0 {
				tt.beatPhase -= 1.0
			}

			// Period correction: phaseErr > 0 means our beat fired before the onset
			// (we are ahead), so the period is too short and must lengthen.
			tt.periodSec += float64(periodGain*phaseErr) * tt.periodSec

			// Clamp period to 70 - 180 BPM
			minPeriod := 60.0 / 180.0
			maxPeriod := 60.0 / 70.0
			if tt.periodSec < minPeriod {
				tt.periodSec = minPeriod
			} else if tt.periodSec > maxPeriod {
				tt.periodSec = maxPeriod
			}
			tt.currentBPM = float32(60.0 / tt.periodSec)

			// Update PLL error variance running average
			errSq := phaseErr * phaseErr
			tt.pllErrorVar = tt.pllErrorVar*0.95 + errSq*0.05

			// 5. Downbeat tracking on kick hit
			if feat.Kick > 0.3 {
				// Measure chroma distance to detect harmonic changes
				var chromaDiff float32
				for c := 0; c < 12; c++ {
					d := feat.Chroma[c] - tt.prevChroma[c]
					if d < 0 {
						d = -d
					}
					chromaDiff += d
				}
				for c := 0; c < 12; c++ {
					tt.prevChroma[c] = feat.Chroma[c]
				}

				pos := tt.beatInBar
				if tt.beatPhase > 0.5 {
					pos = (pos + 1) % 4 // onset belongs to the upcoming beat slot
				}
				tt.barWeights[pos] = tt.barWeights[pos]*0.9 + feat.Kick*1.0 + chromaDiff*0.5
			}
		}
	}

	// Update confidence: product of tempo peak confidence and low PLL error variance
	pllConf := float32(1.0 - math.Min(1.0, float64(math.Sqrt(float64(tt.pllErrorVar))*3.0)))
	if pllConf < 0 {
		pllConf = 0
	}
	confidence := tt.tempoConf*0.6 + pllConf*0.4
	if confidence > 1.0 {
		confidence = 1.0
	}

	// Downbeat check: find strongest beat in bar
	strongestBeat := 0
	maxWeight := float32(-1)
	for i := 0; i < 4; i++ {
		if tt.barWeights[i] > maxWeight {
			maxWeight = tt.barWeights[i]
			strongestBeat = i
		}
	}
	// If the downbeat candidate is dominant and confident, align
	if confidence > 0.6 && maxWeight > 1.5 && strongestBeat != 0 && tt.beatInBar == strongestBeat {
		// Re-zero downbeat position
		tt.beatInBar = 0
	}

	// Build Clock snapshot
	clk := &tt.clockRing[tt.ringIdx]
	tt.ringIdx = (tt.ringIdx + 1) % 3

	phraseIdx := tt.barCount / 8
	barInPhrase := tt.barCount % 8

	*clk = clock.Clock{
		T:           feat.T,
		BPM:         tt.currentBPM,
		Beat:        tt.beatCount,
		BeatPhase:   tt.beatPhase,
		Bar:         tt.barCount,
		BeatInBar:   tt.beatInBar,
		Phrase:      phraseIdx,
		BarInPhrase: barInPhrase,
		TempoConf:   confidence,
		Section:     clock.SectionUnknown,
	}

	tt.published.Store(clk)
	return *clk
}

// estimateTempo performs autocorrelation on the onset envelope to find the dominant BPM
func (tt *TempoTracker) estimateTempo() {
	N := tt.envCount
	if N > EnvBufLen {
		N = EnvBufLen
	}

	// Unroll circular buffer into linear slice for autocorrelation
	// We can use the last N samples
	startIdx := (tt.envIdx - N + EnvBufLen) % EnvBufLen

	// Candidate BPMs from 70 to 180 in steps of 1 BPM
	minBPM := 70.0
	maxBPM := 180.0

	bestBPM := float32(120.0)
	bestScore := float32(-1.0)
	var totalScore float32
	var scoreCount int

	for bpm := minBPM; bpm <= maxBPM; bpm += 1.0 {
		lag1 := int(math.Round((60.0 / bpm) * tt.hopRate))
		lag2 := lag1 * 2
		lag4 := lag1 * 4

		if lag1 >= N || lag1 <= 0 {
			continue
		}

		// Compute autocorrelation at lag1, lag2, lag4
		r1 := tt.autocorr(startIdx, N, lag1)
		r2 := float32(0)
		if lag2 < N {
			r2 = tt.autocorr(startIdx, N, lag2)
		}
		r4 := float32(0)
		if lag4 < N {
			r4 = tt.autocorr(startIdx, N, lag4)
		}

		combScore := r1 + 0.5*r2 + 0.25*r4

		// Log-Gaussian prior centered at 124 BPM (standard electronic tempo anchor)
		ratio := math.Log(bpm / 124.0)
		prior := float32(math.Exp(-(ratio * ratio) / (2.0 * 0.35 * 0.35)))

		score := combScore * prior
		totalScore += score
		scoreCount++

		if score > bestScore {
			bestScore = score
			bestBPM = float32(bpm)
		}
	}

	if scoreCount == 0 || bestScore <= 0 {
		return
	}

	// Peak sharpness confidence
	avgScore := totalScore / float32(scoreCount)
	sharpness := (bestScore - avgScore) / (bestScore + 1e-6)
	if sharpness < 0 {
		sharpness = 0
	} else if sharpness > 1.0 {
		sharpness = 1.0
	}
	tt.tempoConf = sharpness

	// First lock: nothing to protect yet, so take the estimate straight away. The
	// hysteresis below only guards against flips after a tempo has been established.
	if !tt.tempoLocked && sharpness > 0.3 {
		tt.tempoLocked = true
		tt.currentBPM = bestBPM
		tt.periodSec = 60.0 / float64(bestBPM)
		tt.candidateHops = 0
		return
	}

	// Hysteresis: new candidate must win by >10% for at least 2.0 seconds (~375 hops)
	currentPeriod := 60.0 / float64(tt.currentBPM)
	currentLag := int(math.Round(currentPeriod * tt.hopRate))
	currentScore := float32(0)
	if currentLag < N && currentLag > 0 {
		r1 := tt.autocorr(startIdx, N, currentLag)
		r2 := float32(0)
		if currentLag*2 < N {
			r2 = tt.autocorr(startIdx, N, currentLag*2)
		}
		currentScore = (r1 + 0.5*r2) * float32(math.Exp(-math.Pow(math.Log(float64(tt.currentBPM)/124.0), 2)/(2.0*0.35*0.35)))
	}

	// Same tempo basin (within 2.5%): the integer-lag autocorrelation is too coarse to
	// beat the PLL, so only nudge the period gently. Hard-resetting here would destroy
	// the phase lock the PLL has built up.
	relDiff := math.Abs(float64(bestBPM)-float64(tt.currentBPM)) / float64(tt.currentBPM)
	if relDiff < 0.025 {
		tt.candidateHops = 0
		bestPeriod := 60.0 / float64(bestBPM)
		tt.periodSec += 0.05 * (bestPeriod - tt.periodSec)
		tt.currentBPM = float32(60.0 / tt.periodSec)
		return
	}

	if bestScore > currentScore*1.10 {
		if math.Abs(float64(bestBPM-tt.candidateBPM)) < 1.5 {
			tt.candidateHops += TempoIntHop
			// 2 seconds of sustained win = switch tempo
			if tt.candidateHops >= int(tt.hopRate*2.0) {
				tt.currentBPM = bestBPM
				tt.periodSec = 60.0 / float64(bestBPM)
				tt.candidateHops = 0
			}
		} else {
			tt.candidateBPM = bestBPM
			tt.candidateHops = TempoIntHop
		}
	} else {
		tt.candidateHops = 0
	}
}

// autocorr computes sum(x[i] * x[i+lag]) over valid range
func (tt *TempoTracker) autocorr(startIdx, n, lag int) float32 {
	limit := n - lag
	if limit <= 0 {
		return 0
	}

	var sum float32
	for i := 0; i < limit; i++ {
		idx1 := (startIdx + i) % EnvBufLen
		idx2 := (startIdx + i + lag) % EnvBufLen
		sum += tt.envBuf[idx1] * tt.envBuf[idx2]
	}
	return sum / float32(limit)
}
