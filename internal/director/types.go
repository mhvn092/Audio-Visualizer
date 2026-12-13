package director

import (
	"time"

	"visualizer/internal/artdir"
	"visualizer/internal/clock"
)

// CameraRigKind identifies easing camera rig trajectories executed cleanly between ticks.
type CameraRigKind int

const (
	RigHold CameraRigKind = iota
	RigDolly
	RigCrane
	RigOrbit
	RigHandheld
	RigFlyThrough
)

// String returns a human-readable rig label.
func (r CameraRigKind) String() string {
	switch r {
	case RigDolly:
		return "dolly"
	case RigCrane:
		return "crane"
	case RigOrbit:
		return "orbit"
	case RigHandheld:
		return "handheld"
	case RigFlyThrough:
		return "fly_through"
	default:
		return "hold"
	}
}

// CameraState holds interpolated camera position, target, lens, focus pull, and handheld offset (<= 5cm).
type CameraState struct {
	Rig        CameraRigKind
	Pos        [3]float32
	LookAt     [3]float32
	FOVDeg     float32
	FocalMM    float32
	FocusDistM float32
	Aperture   float32
	MoveProgress float32 // [0..1] eased progress across shot/phrase
	CutFlag    bool      // true on exact cut frame (phrase boundary or Beat 1 Drop)
}

// PlateCue controls Stage's beat-warped 4K Relightable G-Buffer Plate decoder & compositor.
type PlateCue struct {
	Active               bool
	PlateID              string
	DNAHash              string
	RGBPath              string
	GBuffPath            string
	CanonicalBeat        float32 // stretched continuous beat index [0..CanonicalBars*4)
	Rate                 float32 // playback warp rate relative to nominal BPM
	RelightGain          float32 // live kick/rim/laser bounce strength against plate World Normals
	Opacity              float32 // [0..1]
	VoidMode             bool
	DimFactor            float32 // safety limiter plate dimming factor [0.25..1.0]
	FallbackToProcedural bool    // true if plate is not yet ready; Stage runs L1/L2 procedural zero-stall
}

// LightingState conveys value-keyed primary lights and accent bounce to Stage & Room.
type LightingState struct {
	KeyGain      float32
	RimGain      float32
	AmbientGain  float32
	KeyColor     [3]float32
	RimColor     [3]float32
	AccentColor  [3]float32
	ExposureEV   float32
}

// LaserState controls native-4K Stage laser fans and sweeps.
type LaserState struct {
	Gain      float32
	FanSpread float32
	Sweep     float32
	Count     int
	Color     [3]float32
}

// StrobeState conveys rate-limited safety-gated flash & blackout values.
type StrobeState struct {
	Flash            float32 // [0..1] post-safety-limiter flash value
	Blackout         bool
	RecentFlashCount int // flashes emitted inside trailing 1.0 s window (always <= 3)
	SuppressedCount  int // cumulative flashes blocked by safety limiter
}

// HeroState drives Layer 2 procedural or plate hero presence & choreography beat state.
type HeroState struct {
	Archetype  string
	State      string  // "dormant", "awaken", "transform", "dissolve", "re_form"
	Emissive   float32 // [0..1]
	Dissolve   float32 // [0..1]
	PoseWeight float32 // [0..1]
	VoidMode   bool
}

// FXState packs atmosphere, particles, haze, and depth/fog parameters matching Intensity (0..5).
type FXState struct {
	HazeDensity     float32
	ParticleDensity float32
	GlowPulse       float32
	AudioReactive   float32
}

// LookState holds family grade parameters (value key, LUT identifier, contrast, bloom threshold).
type LookState struct {
	FamilyID       string
	ValueKey       artdir.ValueKey
	LUTName        string
	Contrast       float32
	BloomThreshold float32
	Grain          float32
	WorldDNAHash   string
}

// TransitionState describes track-to-track or scene-to-scene crossfades/handoffs.
type TransitionState struct {
	Active   bool
	Kind     string  // "cut", "dissolve", "flash_cut_downbeat", "fly_through", "morph", "ambient_hold"
	Progress float32 // [0..1]
	NextTrackKey string
}

// DirectorFrame is the immutable 240 Hz output consumed by Stage (Phase 7) and Room lights (Phase 9).
// Fixed-size structs avoid heap allocations inside the live Tick hot path.
type DirectorFrame struct {
	AudioTime        time.Duration
	CompensatedTime  time.Duration
	FrameIndex       uint64
	TickHz           float32
	Clock            clock.Clock
	SceneIndex       int
	SceneIntent      string
	Intensity        int
	FreeFlow         bool // true when TempoConf < 0.5
	ActiveChannels   int  // live reaction budget count

	Plate      PlateCue
	Camera     CameraState
	Lights     LightingState
	Lasers     LaserState
	Strobe     StrobeState
	Hero       HeroState
	FX         FXState
	Look       LookState
	Transition TransitionState
}

// PlateReadyInfo registers decoded/rendered paths for an awaited Studio plate.
type PlateReadyInfo struct {
	PlateID   string
	RGBPath   string
	GBuffPath string
	Ready     bool
}

// PrewarmRequest asks Stage/Studio asynchronously (1 phrase ahead) to pre-roll upcoming worlds/plates.
type PrewarmRequest struct {
	TrackKey     string
	SceneIndex   int
	WorldDNAHash string
	PlateID      string
}
