package wgpu

import (
	"math"
	"testing"
	"time"

	"github.com/gogpu/naga"

	"visualizer/internal/artdir"
	"visualizer/internal/clock"
	"visualizer/internal/director"
)

func TestStageCompositorWGSLCompilesToSPIRV(t *testing.T) {
	spv, err := naga.Compile(StageCompositorSource())
	if err != nil {
		t.Fatalf("naga.Compile stage_compositor.wgsl failed: %v", err)
	}
	if len(spv) < 256 || len(spv)%4 != 0 {
		t.Fatalf("unexpected SPIR-V length: %d", len(spv))
	}
}

func TestPlateRingBufferBeatWarpZeroStallAndVRAMBudget(t *testing.T) {
	manifest := PlateManifest{
		PlateID:        "drop_hero_void",
		Width:          1920,
		Height:         1080,
		GBuffWidth:     960,
		GBuffHeight:    540,
		FPS:            30,
		Frames:         240,
		CanonicalBPM:   120,
		CanonicalBeats: 16,
		VoidMode:       true,
	}
	ring := NewPlateRingBuffer(manifest, 20)
	budget := NewStageVRAMBudget()
	if err := budget.ReservePlate(ring.EstimatedVRAMMB()); err != nil {
		t.Fatalf("expected active ring (%.1fMB) within 2.5GB Stage ceiling: %v", ring.EstimatedVRAMMB(), err)
	}
	//Verify pre-roll double-buffering (2 rings) stays safely under 2.5 GB ceiling.
	if !budget.CanAllocatePlate(ring.EstimatedVRAMMB()) {
		t.Fatalf("expected second pre-roll plate ring (total %.1fMB) within 2.5GB budget",
			budget.ProceduralMB+2*ring.EstimatedVRAMMB())
	}

	// Verify Beat 1 lock across canonical 16-beat wrap (canonicalBeat=0.0 -> frame 0; 8.0 -> frame 120).
	fA, fB, alpha := ring.SampleBeatPair(0.0)
	if fA != 0 || fB != 1 || alpha != 0 {
		t.Fatalf("expected exact Beat 1 lock at (0, 1, 0.0), got (%d, %d, %.3f)", fA, fB, alpha)
	}
	fA2, _, _ := ring.SampleBeatPair(8.0)
	if fA2 != 120 {
		t.Fatalf("expected Beat 9 midpoint at frame 120, got %d", fA2)
	}

	// Verify uniform packing allocates 0 bytes on Go heap per frame.
	df := director.DirectorFrame{
		AudioTime: 30 * time.Second,
		Plate: director.PlateCue{
			Active:        true,
			CanonicalBeat: 4.5,
			RelightGain:   1.2,
			DimFactor:     1.0,
			Opacity:       1.0,
		},
		Camera: director.CameraState{FOVDeg: 35},
		Look:   director.LookState{FamilyID: "chrome_cathedral", ValueKey: artdir.ValueKeyLow, Contrast: 1.24},
	}
	var uni StageCompUniformData
	allocs := testing.AllocsPerRun(500, func() {
		PackStageCompUniforms(&uni, &df, 16.0/9.0, 0.5)
	})
	if allocs > 0 {
		t.Fatalf("expected 0 heap allocs in PackStageCompUniforms, got %.2f", allocs)
	}
}

func TestDirectorToRenderFrameCoversAll13Families(t *testing.T) {
	families := []string{
		"chrome_cathedral", "abyssal_bioluminescence", "brutal_sun", "glass_botanica",
		"rain_city_brutalism", "ink_and_smoke", "cosmic_architecture", "foundry",
		"arctic_silence", "liquid_gloss", "analog_memory", "ritual_geometry", "cover_native",
	}
	for _, id := range families {
		df := director.DirectorFrame{
			AudioTime:   12 * time.Second,
			SceneIntent: "release",
			Hero:        director.HeroState{State: "awaken"},
			Look:        director.LookState{FamilyID: id, ValueKey: artdir.ValueKeyLow},
		}
		rf := DirectorToRenderFrame(df, clock.Features{Kick: 0.7}, 1.0/120.0)
		if rf.LookOverride == "" || rf.CameraShot == "" || math.IsNaN(float64(rf.Dissolve)) {
			t.Fatalf("invalid render.Frame mapping for family %q: %+v", id, rf)
		}
	}
}
