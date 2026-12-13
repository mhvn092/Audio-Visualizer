package listen

import (
	"math"
	"time"

	"visualizer/internal/clock"
	vctx "visualizer/internal/context"
)

const defaultMemoryHopSec = 0.02 // 50 Hz onset envelope

// LiveMemoryRecorder captures analysis envelopes, beat timestamps, sections, and moments during
// a streamed session WITHOUT storing any raw audio samples. Replays later align in < 10 ms.
type LiveMemoryRecorder struct {
	TrackKey     string
	Title        string
	Artist       string
	Album        string
	HopSec       float64
	Cover        *vctx.CoverProfile
	Tags         []string
	onsets       []float32
	loudness     []float32
	beats        []float64
	downbeats    []float64
	sections     []Section
	moments      []Moment
	curSection   clock.SectionKind
	secStart     time.Duration
	secEnergySum float64
	secSamples   int
	lastBeatIdx  int64
	bpmSum       float64
	bpmSamples   int
	lastElapsed  time.Duration
	wasSilent    bool
}

// NewLiveMemoryRecorder creates a Song Memory recorder for a streamed track.
func NewLiveMemoryRecorder(trackKey, title, artist, album string, cover *vctx.CoverProfile, tags []string) *LiveMemoryRecorder {
	return &LiveMemoryRecorder{
		TrackKey:    trackKey,
		Title:       title,
		Artist:      artist,
		Album:       album,
		HopSec:      defaultMemoryHopSec,
		Cover:       cover,
		Tags:        tags,
		curSection:  clock.SectionUnknown,
		lastBeatIdx: -1,
	}
}

// ObserveFrame records one live analysis step from ear.Features + clock.Clock.
func (r *LiveMemoryRecorder) ObserveFrame(elapsed time.Duration, f clock.Features, clk clock.Clock) {
	if elapsed < 0 {
		elapsed = 0
	}
	r.lastElapsed = elapsed

	// Resample onset & loudness into uniform HopSec grid buckets.
	idx := int(math.Round(elapsed.Seconds() / r.HopSec))
	for len(r.onsets) <= idx {
		r.onsets = append(r.onsets, 0)
		r.loudness = append(r.loudness, 0)
	}
	strength := f.Onset
	if f.Kick*0.7 > strength {
		strength = f.Kick * 0.7
	}
	if strength > r.onsets[idx] {
		r.onsets[idx] = strength
	}
	if f.Loudness > r.loudness[idx] {
		r.loudness[idx] = f.Loudness
	}

	if clk.Beat > r.lastBeatIdx && clk.Beat >= 0 {
		r.lastBeatIdx = clk.Beat
		sec := elapsed.Seconds()
		r.beats = append(r.beats, sec)
		if clk.BeatInBar == 0 {
			r.downbeats = append(r.downbeats, sec)
		}
	}
	if clk.BPM > 30 {
		r.bpmSum += float64(clk.BPM)
		r.bpmSamples++
	}

	// Track section transitions cleanly.
	if clk.Section != r.curSection {
		if r.secSamples > 0 {
			r.sections = append(r.sections, Section{
				Start:  r.secStart,
				End:    elapsed,
				Kind:   r.curSection,
				Energy: clamp01(float32(r.secEnergySum / float64(r.secSamples))),
			})
		}
		if clk.Section == clock.SectionDrop && (r.curSection == clock.SectionBuild || r.curSection == clock.SectionBreak) {
			r.moments = append(r.moments, Moment{At: elapsed, Kind: "drop", Strength: clamp01(0.5 + 0.5*f.Loudness)})
		}
		r.curSection = clk.Section
		r.secStart = elapsed
		r.secEnergySum = 0
		r.secSamples = 0
	}
	r.secEnergySum += float64(f.Loudness)
	r.secSamples++

	if f.Silent && !r.wasSilent {
		r.moments = append(r.moments, Moment{At: elapsed, Kind: "silence", Strength: 0.7})
	}
	r.wasSilent = f.Silent
}

// Finalize compiles recorded envelopes, sections, and moments into a TrackProfile
// marked SourceStreamedWithMemory (for saving into the Vault).
func (r *LiveMemoryRecorder) Finalize() *TrackProfile {
	if r.secSamples > 0 {
		r.sections = append(r.sections, Section{
			Start:  r.secStart,
			End:    r.lastElapsed,
			Kind:   r.curSection,
			Energy: clamp01(float32(r.secEnergySum / float64(r.secSamples))),
		})
	}
	var bpm float32
	if r.bpmSamples > 0 {
		bpm = float32(r.bpmSum / float64(r.bpmSamples))
	}
	var loudSum float64
	for _, v := range r.loudness {
		loudSum += float64(v)
	}
	meanLoud := float32(0.45)
	if len(r.loudness) > 0 {
		meanLoud = float32(loudSum / float64(len(r.loudness)))
	}
	mood := FuseMood(AudioMoodInput{
		BPM:            bpm,
		Loudness:       meanLoud,
		Centroid:       0.5,
		DynamicRange:   0.45,
		BassRatio:      0.5,
		Percussiveness: 0.55,
		ModeMajorProb:  0.5,
	}, r.Cover, r.Tags, DefaultFusionWeights())

	now := time.Now().UTC()
	return &TrackProfile{
		TrackKey:      r.TrackKey,
		Title:         r.Title,
		Artist:        r.Artist,
		Album:         r.Album,
		Source:        SourceStreamedWithMemory,
		Duration:      r.lastElapsed,
		BPM:           bpm,
		Beats:         r.beats,
		Downbeats:     r.downbeats,
		Sections:      r.sections,
		Moments:       r.moments,
		Mood:          mood,
		MoodCurve:     ComputeMoodCurve(r.sections, mood),
		Cover:         r.Cover,
		OnsetEnvelope: r.onsets,
		OnsetHopSec:   r.HopSec,
		MemoryVisits:  1,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
}

// AlignReplay cross-correlates a live onset envelope fragment against a stored Song Memory
// envelope around coarsePos (±2.0 s window) with parabolic sub-hop peak interpolation.
// liveStartOffset is the elapsed track time corresponding to sample 0 of liveOnsets.
// Returns the estimated true current track position corresponding to liveStartOffset and confidence [0..1].
func AlignReplay(liveOnsets, storedOnsets []float32, hopSec float64, coarseStartPos time.Duration) (alignedStartPos time.Duration, confidence float64) {
	if len(liveOnsets) < 8 || len(storedOnsets) < len(liveOnsets) || hopSec <= 0 {
		return coarseStartPos, 0
	}

	coarseIdx := int(math.Round(coarseStartPos.Seconds() / hopSec))
	searchRadius := int(math.Round(2.0 / hopSec)) // ±2.0 seconds
	minIdx := maxInt(0, coarseIdx-searchRadius)
	maxIdx := minInt(len(storedOnsets)-len(liveOnsets), coarseIdx+searchRadius)
	if maxIdx < minIdx {
		return coarseStartPos, 0
	}

	// Precompute live norm & mean-subtracted buffer for zero-mean normalized cross-correlation (ZNCC).
	liveCentered, liveNorm := centerAndNorm(liveOnsets)
	if liveNorm <= 1e-8 {
		return coarseStartPos, 0
	}

	scores := make([]float64, maxIdx-minIdx+1)
	bestOffset := 0
	bestCorr := -2.0
	for off := minIdx; off <= maxIdx; off++ {
		c := znccAt(liveCentered, liveNorm, storedOnsets[off:off+len(liveOnsets)])
		scores[off-minIdx] = c
		if c > bestCorr {
			bestCorr = c
			bestOffset = off - minIdx
		}
	}

	if bestCorr < 0.2 {
		return coarseStartPos, math.Max(0, bestCorr)
	}

	// Sub-hop parabolic interpolation around peak for < 10 ms precision even at 20 ms hops.
	fracIdx := float64(minIdx + bestOffset)
	if bestOffset > 0 && bestOffset+1 < len(scores) {
		y0, y1, y2 := scores[bestOffset-1], scores[bestOffset], scores[bestOffset+1]
		denom := 2.0 * (y0 - 2.0*y1 + y2)
		if math.Abs(denom) > 1e-9 {
			delta := (y0 - y2) / denom
			if delta > -0.5 && delta < 0.5 {
				fracIdx += delta
			}
		}
	}

	alignedSec := fracIdx * hopSec
	return time.Duration(math.Round(alignedSec * float64(time.Second))), math.Min(1.0, math.Max(0.0, bestCorr))
}

func centerAndNorm(buf []float32) ([]float64, float64) {
	var sum float64
	for _, v := range buf {
		sum += float64(v)
	}
	mean := sum / float64(len(buf))
	out := make([]float64, len(buf))
	var sq float64
	for i, v := range buf {
		d := float64(v) - mean
		out[i] = d
		sq += d * d
	}
	return out, math.Sqrt(sq)
}

func znccAt(liveCentered []float64, liveNorm float64, seg []float32) float64 {
	var sum float64
	for _, v := range seg {
		sum += float64(v)
	}
	mean := sum / float64(len(seg))
	var num, sq float64
	for i, l := range liveCentered {
		d := float64(seg[i]) - mean
		num += l * d
		sq += d * d
	}
	den := liveNorm * math.Sqrt(sq)
	if den <= 1e-8 {
		return 0
	}
	return num / den
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
