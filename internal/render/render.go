package render

import (
	"context"
	"image"

	"visualizer/gfx"
	"visualizer/internal/clock"
)

// WorldID identifies a visual world/act.
type WorldID int

const (
	WorldMonolith      WorldID = 0
	WorldOrganism      WorldID = 1
	WorldConstellation WorldID = 2
)

func (w WorldID) String() string {
	switch w {
	case WorldMonolith:
		return "Monolith"
	case WorldOrganism:
		return "Organism"
	case WorldConstellation:
		return "Constellation"
	default:
		return "Monolith"
	}
}

// TransitionKind specifies how screen-space transitions between acts are rendered (Task 6).
type TransitionKind int

const (
	TransitionCrossfade TransitionKind = 0
	TransitionGlitchCut TransitionKind = 1
	TransitionFlash     TransitionKind = 2
)

// AssetRef describes an asset to be uploaded asynchronously to the renderer.
type AssetRef struct {
	Key      string
	Path     string
	Image    image.Image
	Features gfx.ArtFeatures
}

// Config configures renderer initialization.
type Config struct {
	Width       int
	Height      int
	Title       string
	TestPattern string // "", "ramp" (0-5% gray ramp test pattern)
	QualityTier string // "Auto", "Low", "Medium", "High", "Ultra"
	Headless    bool
	VSync       bool
	ShaderDir   string
}

// Frame holds the immutable per-frame state passed from the main loop / director to the renderer.
type Frame struct {
	Time               float32
	DT                 float32
	FrameIndex         uint64
	Features           clock.Features
	Clock              clock.Clock
	SmoothBass         float32
	SmoothMid          float32
	SmoothTreble       float32
	ActiveAct          WorldID        // Active SDF act (0=Monolith, 1=Organism, 2=Constellation)
	PrevAct            WorldID        // Previous SDF act during screen-space transition
	TransitionProgress float32        // 0..1 (1.0 = transition complete, only ActiveAct rendered)
	TransitionKind     TransitionKind // Screen-space transition style
	ActBlend           float32        // Continuous act value (used by legacy Ebiten renderer)
	Evolution          float32
	HueOffset          float32
	GeoMode            int
	ArtFeatures        gfx.ArtFeatures
	TrackTitle         string
	LatencyMs          float64
	ShowHUD            bool
	TestPattern        string
}

// Stats reports per-frame GPU/CPU timings and dynamic governor state.
type Stats struct {
	GPUms        map[string]float32
	TotalGPUms   float32
	CPUms        float32
	FrameMs      float32
	P50Ms        float32
	P95Ms        float32
	P99Ms        float32
	RenderScale  float32
	QualityTier  string
	HotReloaded  bool
	WindowClosed bool
}

// InputEvents captures window/keyboard events polled during the frame.
type InputEvents struct {
	Quit           bool
	ToggleFullscr  bool
	ToggleHUD      bool
	NextArtwork    bool
	PrevArtwork    bool
	TogglePause    bool
}

// Renderer is the common interface implemented by both the WebGPU renderer and legacy Ebiten renderer.
type Renderer interface {
	Init(cfg Config) error
	Load(ctx context.Context, a AssetRef) error
	Prewarm(w WorldID) error
	PollInput() InputEvents
	SetWindowTitle(title string)
	Draw(f *Frame) (Stats, error)
	ReadbackRGBA() ([]byte, int, int, error)
	Resize(w, h int)
	Close()
}
