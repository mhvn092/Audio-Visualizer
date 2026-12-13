package wgpu

import (
	_ "embed"
	"fmt"
	"math"

	"visualizer/internal/artdir"
	"visualizer/internal/clock"
	"visualizer/internal/director"
	"visualizer/internal/render"
)

//go:embed stage_compositor.wgsl
var stageCompositorWGSL string

// StageCompositorSource returns the embedded WGSL source for Phase 7 4K plate compositing & relighting.
func StageCompositorSource() string {
	return stageCompositorWGSL
}

// StageCompUniformData mirrors `StageCompUniforms` byte-for-byte in stage_compositor.wgsl (128 bytes, zero alloc).
type StageCompUniformData struct {
	BlendAlpha   float32
	BeatPos      float32
	KickPulse    float32
	SnareFlash   float32
	BackdropMode float32
	RelightGain  float32
	DimFactor    float32
	ExposureEV   float32
	FOVRad       float32
	NearPlane    float32
	FarPlane     float32
	Aspect       float32
	LaserSweep   float32
	LaserGain    float32
	HazeDensity  float32
	Contrast     float32
	KeyColor     [4]float32
	RimColor     [4]float32
	AccentColor  [4]float32
	BGColor      [4]float32
}

// PackStageCompUniforms populates StageCompUniformData with zero heap allocations from director.DirectorFrame.
func PackStageCompUniforms(dst *StageCompUniformData, df *director.DirectorFrame, aspect, blendAlpha float32) {
	if dst == nil || df == nil {
		return
	}
	backdropMode := float32(0.0)
	switch df.Look.ValueKey {
	case artdir.ValueKeyHigh:
		backdropMode = 1.0
	case artdir.ValueKeyMist:
		backdropMode = 2.0
	}
	dim := df.Plate.DimFactor
	if dim <= 0 {
		dim = 1.0
	}
	relight := df.Plate.RelightGain
	if relight <= 0 {
		relight = 1.0
	}
	fov := df.Camera.FOVDeg * (math.Pi / 180.0)
	if fov <= 0.1 {
		fov = 0.78539816
	}
	contrast := df.Look.Contrast
	if contrast <= 0 {
		contrast = 1.12
	}

	dst.BlendAlpha = blendAlpha
	dst.BeatPos = df.Plate.CanonicalBeat
	dst.KickPulse = df.Lights.KeyGain
	dst.SnareFlash = df.Strobe.Flash
	dst.BackdropMode = backdropMode
	dst.RelightGain = relight
	dst.DimFactor = dim
	dst.ExposureEV = df.Lights.ExposureEV
	dst.FOVRad = fov
	dst.NearPlane = 1.0
	dst.FarPlane = 14.0
	dst.Aspect = aspect
	dst.LaserSweep = df.Lasers.Sweep
	dst.LaserGain = df.Lasers.Gain
	dst.HazeDensity = df.FX.HazeDensity
	dst.Contrast = contrast

	dst.KeyColor = [4]float32{df.Lights.KeyColor[0], df.Lights.KeyColor[1], df.Lights.KeyColor[2], df.Lights.KeyGain}
	dst.RimColor = [4]float32{df.Lights.RimColor[0], df.Lights.RimColor[1], df.Lights.RimColor[2], df.Lights.RimGain}
	dst.AccentColor = [4]float32{df.Lights.AccentColor[0], df.Lights.AccentColor[1], df.Lights.AccentColor[2], df.Look.Grain}
	dst.BGColor = [4]float32{df.Lights.KeyColor[0], df.Lights.KeyColor[1], df.Lights.KeyColor[2], df.Plate.Opacity}
}

// DirectorToRenderFrame translates a live 240 Hz DirectorFrame (covering all 13 style families
// in Procedural Stage Mode) into the WebGPU `render.Frame` consumed by `wgpu.Renderer`.
func DirectorToRenderFrame(df director.DirectorFrame, feat clock.Features, dtSec float32) render.Frame {
	act := familyToProceduralAct(df.Look.FamilyID)
	look := familyToLookPreset(df.Look.FamilyID, df.Look.ValueKey)
	shot := intentToCameraShot(df.SceneIntent)
	pose := heroStateToPose(df.Hero.State)

	transKind := render.TransitionCrossfade
	if df.Camera.CutFlag || df.Transition.Kind == "flash_cut_downbeat" {
		transKind = render.TransitionFlash
	} else if df.Transition.Kind == "cut" {
		transKind = render.TransitionGlitchCut
	}
	transProg := float32(1.0)
	if df.Transition.Active {
		transProg = df.Transition.Progress
	}

	backdropMode := float32(0.0)
	switch df.Look.ValueKey {
	case artdir.ValueKeyHigh:
		backdropMode = 1.0
	case artdir.ValueKeyMist:
		backdropMode = 2.0
	}

	return render.Frame{
		Time:               float32(df.AudioTime.Seconds()),
		DT:                 dtSec,
		FrameIndex:         df.FrameIndex,
		Features:           feat,
		Clock:              df.Clock,
		SmoothBass:         df.FX.HazeDensity,
		SmoothMid:          df.Hero.Emissive,
		SmoothTreble:       df.Lasers.Gain,
		ActiveAct:          act,
		PrevAct:            act,
		TransitionProgress: transProg,
		TransitionKind:     transKind,
		ActBlend:           1.0,
		Evolution:          df.Camera.MoveProgress,
		CameraShot:         shot,
		LookOverride:       look,
		PoseOverride:       pose,
		Dissolve:           df.Hero.Dissolve,

		PlateActive:        df.Plate.Active && !df.Plate.FallbackToProcedural,
		PlateID:            df.Plate.PlateID,
		PlateRGBPath:       df.Plate.RGBPath,
		PlateGBuffPath:     df.Plate.GBuffPath,
		PlateCanonicalBeat: df.Plate.CanonicalBeat,
		PlateRelightGain:   df.Plate.RelightGain,
		PlateDimFactor:     df.Plate.DimFactor,
		PlateOpacity:       df.Plate.Opacity,
		PlateBackdropMode:  backdropMode,
		PlateExposureEV:    df.Lights.ExposureEV,
		PlateContrast:      df.Look.Contrast,
		PlateLaserSweep:    df.Lasers.Sweep,
		PlateLaserGain:     df.Lasers.Gain,
		PlateHaze:          df.FX.HazeDensity,
		PlateFlash:         df.Strobe.Flash,
		PlateKeyGain:       df.Lights.KeyGain,
		PlateRimGain:       df.Lights.RimGain,
		PlateGrain:         df.Look.Grain,
		PlateKeyColor:      df.Lights.KeyColor,
		PlateRimColor:      df.Lights.RimColor,
		PlateAccentColor:   df.Lights.AccentColor,
	}
}

// PackStageCompUniformsFromFrame fills StageCompUniformData from render.Frame with zero heap allocations.
func PackStageCompUniformsFromFrame(dst *StageCompUniformData, f *render.Frame, aspect, blendAlpha float32) {
	if dst == nil || f == nil {
		return
	}
	dim := f.PlateDimFactor
	if dim <= 0 {
		dim = 1.0
	}
	relight := f.PlateRelightGain
	if relight <= 0 {
		relight = 1.0
	}
	contrast := f.PlateContrast
	if contrast <= 0 {
		contrast = 1.12
	}
	opacity := f.PlateOpacity
	if opacity <= 0 {
		opacity = 1.0
	}

	dst.BlendAlpha = blendAlpha
	dst.BeatPos = f.PlateCanonicalBeat
	dst.KickPulse = f.PlateKeyGain
	dst.SnareFlash = f.PlateFlash
	dst.BackdropMode = f.PlateBackdropMode
	dst.RelightGain = relight
	dst.DimFactor = dim
	dst.ExposureEV = f.PlateExposureEV
	dst.FOVRad = 0.78539816
	dst.NearPlane = 1.0
	dst.FarPlane = 14.0
	dst.Aspect = aspect
	dst.LaserSweep = f.PlateLaserSweep
	dst.LaserGain = f.PlateLaserGain
	dst.HazeDensity = f.PlateHaze
	dst.Contrast = contrast
	dst.KeyColor = [4]float32{f.PlateKeyColor[0], f.PlateKeyColor[1], f.PlateKeyColor[2], f.PlateKeyGain}
	dst.RimColor = [4]float32{f.PlateRimColor[0], f.PlateRimColor[1], f.PlateRimColor[2], f.PlateRimGain}
	dst.AccentColor = [4]float32{f.PlateAccentColor[0], f.PlateAccentColor[1], f.PlateAccentColor[2], f.PlateGrain}
	dst.BGColor = [4]float32{f.PlateKeyColor[0], f.PlateKeyColor[1], f.PlateKeyColor[2], opacity}
}

func familyToProceduralAct(familyID string) render.WorldID {
	switch familyID {
	case "chrome_cathedral", "foundry", "ritual_geometry", "brutal_sun":
		return render.WorldChromeColossus
	case "abyssal_bioluminescence", "glass_botanica", "liquid_gloss":
		return render.WorldOrganism
	case "cosmic_architecture", "rain_city_brutalism", "arctic_silence":
		return render.WorldConstellation
	default:
		return render.WorldMonolith
	}
}

func familyToLookPreset(familyID string, vk artdir.ValueKey) string {
	switch familyID {
	case "foundry", "ritual_geometry", "brutal_sun", "analog_memory":
		return "warm_amber"
	case "rain_city_brutalism", "chrome_cathedral":
		return "laser_red"
	case "arctic_silence", "cosmic_architecture", "abyssal_bioluminescence", "glass_botanica":
		return "ice_white"
	default:
		if vk == artdir.ValueKeyHigh {
			return "ice_white"
		}
		return "warm_amber"
	}
}

func intentToCameraShot(intent string) string {
	switch intent {
	case "establish":
		return "wide"
	case "tension":
		return "seam"
	case "release", "escalate":
		return "reveal"
	case "intimacy":
		return "profile"
	case "resolve":
		return "top"
	default:
		return ""
	}
}

func heroStateToPose(state string) string {
	switch state {
	case "awaken":
		return "reach"
	case "transform":
		return "hover"
	case "dissolve":
		return "shatter"
	case "re_form":
		return "kneel"
	default:
		return "monolith"
	}
}

// StageVRAMBudget tracks live GPU memory against the Phase 7 2.5 GB hard ceiling on RTX 3080 (10 GB),
// keeping >= 7.5 GB free for background Studio MRQ & ComfyUI leases.
type StageVRAMBudget struct {
	MaxMB       float64
	ProceduralMB float64
	PlateRingsMB float64
}

// NewStageVRAMBudget initializes the 2,560 MB (2.5 GB) live Stage ceiling.
func NewStageVRAMBudget() *StageVRAMBudget {
	return &StageVRAMBudget{
		MaxMB:        2560.0,
		ProceduralMB: 420.0, // Phase 2 base G-buffer/froxel/particle buffers
	}
}

// CanAllocatePlate returns true only if adding plateMB stays inside the 2.5 GB live Stage budget.
func (v *StageVRAMBudget) CanAllocatePlate(plateMB float64) bool {
	return v.ProceduralMB+v.PlateRingsMB+plateMB <= v.MaxMB
}

// ReservePlate reserves plateMB in the live VRAM budget or returns an error if over ceiling.
func (v *StageVRAMBudget) ReservePlate(plateMB float64) error {
	if !v.CanAllocatePlate(plateMB) {
		return fmt.Errorf("VRAM budget exceeded: current=%.1fMB + req=%.1fMB > max=%.1fMB",
			v.ProceduralMB+v.PlateRingsMB, plateMB, v.MaxMB)
	}
	v.PlateRingsMB += plateMB
	return nil
}

// ReleasePlate frees reserved plate ring memory cleanly on scene exit.
func (v *StageVRAMBudget) ReleasePlate(plateMB float64) {
	v.PlateRingsMB -= plateMB
	if v.PlateRingsMB < 0 {
		v.PlateRingsMB = 0
	}
}
