package clock

import (
	"time"
)

// SectionKind represents the high-level musical section
type SectionKind int

const (
	SectionUnknown SectionKind = iota
	SectionIntro
	SectionBuild
	SectionDrop
	SectionBreak
	SectionOutro
)

func (s SectionKind) String() string {
	switch s {
	case SectionIntro:
		return "Intro"
	case SectionBuild:
		return "Build"
	case SectionDrop:
		return "Drop"
	case SectionBreak:
		return "Break"
	case SectionOutro:
		return "Outro"
	default:
		return "Unknown"
	}
}

// Features represents an audio analysis snapshot published at the hop rate
type Features struct {
	T        time.Duration // Audio timestamp (QPC-derived or stream duration)
	Bands    [64]float32   // Log-mel magnitudes, normalized 0..1
	Kick     float32       // Kick onset strength 0..1 (40-120 Hz)
	Snare    float32       // Snare onset strength 0..1 (150-300 Hz + 2-6 kHz)
	Hat      float32       // Hi-hat onset strength 0..1 (7-15 kHz)
	Vocal    float32       // Vocal/lead onset strength 0..1 (300 Hz-3 kHz)
	Loudness float32       // Short-term loudness normalized 0..1 (K-weighted)
	Centroid float32       // Spectral centroid / brightness 0..1
	Flatness float32       // Spectral flatness / noisiness 0..1
	Chroma   [12]float32   // Pitch class energy across octaves
	Silent   bool          // True when input is silence / paused

	// Derived fields for backward compatibility with existing shaders and game loop
	Bass   float32 // 0..1
	Mid    float32 // 0..1
	Treble float32 // 0..1
	Onset  float32 // 0..1
}

// Clock represents musical time and synchronization state
type Clock struct {
	T           time.Duration // Audio time this snapshot describes
	BPM         float32
	Beat        int64       // Beats since track start (or since lock)
	BeatPhase   float32     // 0..1 within current beat, phase-locked to onsets
	Bar         int         // Bar counter (4 beats per bar)
	BeatInBar   int         // 0..3
	Phrase      int         // Index of 8-bar phrase
	BarInPhrase int         // 0..7
	Section     SectionKind // Intro, Build, Drop, Break, Outro, Unknown
	SectionConf float32     // 0..1 confidence in section classification
	DropIn      [3]float32  // Probability of a drop within 1, 2, 4 bars
	TempoConf   float32     // Confidence in tempo 0..1; below ~0.5 switches to free-flow
	FromMemory  bool        // True when aligned to Song Memory (replay)
}
