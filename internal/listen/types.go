package listen

import (
	"time"

	"visualizer/internal/clock"
	vctx "visualizer/internal/context"
)

// SourceKind indicates the fidelity tier of a TrackProfile.
type SourceKind int

const (
	SourceKnownAudio         SourceKind = iota // Local WAV/FLAC/MP3 decoded ahead of time
	SourceStreamed                             // First listen via loopback + external metadata + cover
	SourceStreamedWithMemory                   // Repeat streamed listen aligned against prior Song Memory
)

// String returns a human-readable label for SourceKind.
func (s SourceKind) String() string {
	switch s {
	case SourceKnownAudio:
		return "known_audio"
	case SourceStreamed:
		return "streamed"
	case SourceStreamedWithMemory:
		return "streamed_with_memory"
	default:
		return "unknown"
	}
}

// Section describes a musical structural region inside a track.
type Section struct {
	Start      time.Duration     `json:"start"`
	End        time.Duration     `json:"end"`
	Kind       clock.SectionKind `json:"kind"`
	Energy     float32           `json:"energy"`     // [0..1]
	Intensity  float32           `json:"intensity"`  // [0..1]
	Brightness float32           `json:"brightness"` // [0..1]
	Label      string            `json:"label,omitempty"`
}

// Moment marks a notable musical transition or landmark at a timestamp.
type Moment struct {
	At       time.Duration `json:"at"`
	Kind     string        `json:"kind"`     // "drop", "riser", "impact", "fill", "silence", "vocal_enter"
	Strength float32       `json:"strength"` // [0..1]
	Note     string        `json:"note,omitempty"`
}

// StemEnvelopes stores condensed per-stem temporal curves (typically 1 sample per bar or 5-10 Hz),
// never raw waveform audio.
type StemEnvelopes struct {
	SampleRateHz float32   `json:"sample_rate_hz"`
	Drums        []float32 `json:"drums,omitempty"`
	Bass         []float32 `json:"bass,omitempty"`
	Vocals       []float32 `json:"vocals,omitempty"`
	Other        []float32 `json:"other,omitempty"`
}

// MoodVector encodes the multi-axis perceptual mood, harmonic key, and stylistic priors of a track.
type MoodVector struct {
	Valence    float32            `json:"valence"`  // [0..1] melancholic -> euphoric
	Energy     float32            `json:"energy"`   // [0..1] ambient -> relentless
	Tension    float32            `json:"tension"`  // [0..1] resolved -> ominous
	Warmth     float32            `json:"warmth"`   // [0..1] icy/clinical -> rich/organic
	Intimacy   float32            `json:"intimacy"` // [0..1] monumental -> whispered
	Euphoria   float32            `json:"euphoria"` // [0..1] restraint -> cathartic lift
	Scale      float32            `json:"scale"`    // [0..1] miniature -> colossal
	Tempo      float32            `json:"tempo"`
	Key        string             `json:"key,omitempty"`
	Mode       string             `json:"mode,omitempty"` // "major" / "minor" / ""
	Tags       []string           `json:"tags,omitempty"`
	GenreProbs map[string]float32 `json:"genre_probs,omitempty"`
}

// TrackProfile is the unified output of Phase 4 Listening used downstream by Phase 5 Director
// and Phase 7 Clock. It stores structure, mood curves, cover semantics, and Song Memory alignment
// fingerprints — never streamed audio buffers.
type TrackProfile struct {
	TrackKey      string             `json:"track_key"`
	Title         string             `json:"title,omitempty"`
	Artist        string             `json:"artist,omitempty"`
	Album         string             `json:"album,omitempty"`
	AlbumID       string             `json:"album_id,omitempty"`
	Source        SourceKind         `json:"source"`
	Duration      time.Duration      `json:"duration"`
	BPM           float32            `json:"bpm"`
	Beats         []float64          `json:"beats,omitempty"`     // timestamps in seconds
	Downbeats     []float64          `json:"downbeats,omitempty"` // bar starts in seconds
	Sections      []Section          `json:"sections,omitempty"`
	Moments       []Moment           `json:"moments,omitempty"`
	Stems         *StemEnvelopes     `json:"stems,omitempty"`
	Mood          MoodVector         `json:"mood"`
	MoodCurve     []MoodVector       `json:"mood_curve,omitempty"` // aligned 1:1 with Sections
	Cover         *vctx.CoverProfile `json:"cover,omitempty"`
	OnsetEnvelope []float32          `json:"onset_envelope,omitempty"` // compact ~50 Hz fingerprint for Song Memory replay alignment
	OnsetHopSec   float64            `json:"onset_hop_sec,omitempty"`
	MemoryVisits  int                `json:"memory_visits,omitempty"`
	CreatedAt     time.Time          `json:"created_at"`
	UpdatedAt     time.Time          `json:"updated_at"`
}
