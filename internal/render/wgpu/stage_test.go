package wgpu

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gogpu/naga"

	"visualizer/internal/artdir"
	"visualizer/internal/clock"
	"visualizer/internal/director"
	"visualizer/internal/render"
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

func TestStagePlatePassRendersAndReadsBackGPU(t *testing.T) {
	r := New()
	if err := r.Init(render.Config{
		Width:    160,
		Height:   90,
		Headless: true,
	}); err != nil {
		t.Skipf("headless WebGPU GPU init unavailable in this environment: %v", err)
	}
	defer r.Close()

	// Build a compact 16x16 RGB + 8x8 RGBA16F G-buffer plate ring cleanly
	m := PlateManifest{
		PlateID:        "gpu_smoke_plate",
		Width:          16,
		Height:         16,
		GBuffWidth:     8,
		GBuffHeight:    8,
		Frames:         2,
		CanonicalBeats: 4,
	}
	ring := NewPlateRingBuffer(m, 16)
	rgb := make([]byte, 16*16*4)
	gb := make([]byte, 8*8*8)
	for i := 0; i < 16*16; i++ {
		rgb[i*4+0], rgb[i*4+1], rgb[i*4+2], rgb[i*4+3] = 220, 90, 45, 255
	}
	for i := 0; i < 8*8; i++ {
		binary.LittleEndian.PutUint16(gb[i*8+0:], f32ToF16(0.4))
		binary.LittleEndian.PutUint16(gb[i*8+2:], f32ToF16(0.5))
		binary.LittleEndian.PutUint16(gb[i*8+4:], f32ToF16(0.5))
		binary.LittleEndian.PutUint16(gb[i*8+6:], f32ToF16(1.0)) // solid matte hero
	}
	ring.mu.Lock()
	ring.slots = []PlateRingSlot{
		{FrameIndex: 0, RGBBytes: rgb, GBuffBytes: gb},
		{FrameIndex: 1, RGBBytes: rgb, GBuffBytes: gb},
	}
	ring.ready = true
	ring.mu.Unlock()

	if err := r.UploadPlateRing("gpu_smoke_plate", ring); err != nil {
		t.Fatalf("UploadPlateRing failed: %v", err)
	}

	fr := &render.Frame{
		ActiveAct:          render.WorldChromeColossus,
		PlateActive:        true,
		PlateID:            "gpu_smoke_plate",
		PlateCanonicalBeat: 1.0,
		PlateRelightGain:   1.4,
		PlateDimFactor:     1.0,
		PlateOpacity:       1.0,
		PlateKeyGain:       0.8,
		PlateRimGain:       0.7,
		PlateContrast:      1.15,
		PlateKeyColor:      [3]float32{0.8, 0.4, 0.2},
		PlateRimColor:      [3]float32{0.2, 0.7, 1.0},
		PlateAccentColor:   [3]float32{0.9, 0.3, 0.2},
	}
	if _, err := r.Draw(fr); err != nil {
		t.Fatalf("Draw with active Stage Plate failed: %v", err)
	}
	px, w, h, err := r.ReadbackRGBA()
	if err != nil || w != 160 || h != 90 || len(px) != 160*90*4 {
		t.Fatalf("ReadbackRGBA failed: w=%d h=%d len=%d err=%v", w, h, len(px), err)
	}
	// Verify non-black rendered hero pixels from stage_compositor.wgsl!
	var sum uint64
	for i := 0; i < len(px); i += 4 {
		sum += uint64(px[i]) + uint64(px[i+1]) + uint64(px[i+2])
	}
	if sum == 0 {
		t.Fatalf("expected non-black relit pixels from GPU stage_compositor pass")
	}

	// Verify Box Mode off-axis frustum + Procedural fallback pass works cleanly too!
	fr.PlateActive = false
	fr.OffAxisEnabled = true
	fr.OffAxisProj = [16]float32{1.8, 0, 0, 0, 0, 1.8, 0, 0, 0.1, 0, -1.01, -1, 0, 0, -0.35, 0}
	if _, err := r.Draw(fr); err != nil {
		t.Fatalf("Procedural fallback Draw with OffAxisProj failed: %v", err)
	}
}

func TestAnymaUE5PlateEndToEndRenderAndScreenshot(t *testing.T) {
	plateDir := filepath.Join("..", "..", "..", "spikes", "spike-a-ue5-mrq", "out", "plate")
	manifestPath := filepath.Join(plateDir, "plate.json")
	if _, err := os.Stat(manifestPath); err != nil {
		t.Skipf("UE5 plate not present at %s: %v", manifestPath, err)
	}
	manifest, err := LoadPlateManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadPlateManifest: %v", err)
	}

	ring := NewPlateRingBuffer(manifest, 24)
	if err := ring.DecodeHardwareNVDEC(context.Background(), filepath.Join(plateDir, manifest.RGBFile), filepath.Join(plateDir, manifest.GBuffFile), 0); err != nil {
		t.Fatalf("DecodeHardwareNVDEC: %v", err)
	}

	r := New()
	if err := r.Init(render.Config{
		Width:       manifest.Width,
		Height:      manifest.Height,
		QualityTier: "Ultra",
		Headless:    true,
	}); err != nil {
		t.Skipf("headless WebGPU GPU init unavailable: %v", err)
	}
	defer r.Close()

	if err := r.UploadPlateRing(manifest.PlateID, ring); err != nil {
		t.Fatalf("UploadPlateRing: %v", err)
	}

	fr := &render.Frame{
		ActiveAct:          render.WorldChromeColossus,
		PlateActive:        true,
		PlateID:            manifest.PlateID,
		PlateCanonicalBeat: 4.0,
		PlateRelightGain:   1.25,
		PlateDimFactor:     1.0,
		PlateOpacity:       1.0,
		PlateExposureEV:    0.15,
		PlateContrast:      1.12,
		PlateLaserSweep:    0.25,
		PlateLaserGain:     0.95,
		PlateHaze:          0.02,
		PlateKeyGain:       0.90,
		PlateRimGain:       0.85,
		PlateGrain:         0.012,
		PlateKeyColor:      [3]float32{0.75, 0.88, 1.0},
		PlateRimColor:      [3]float32{0.55, 0.80, 1.0},
		PlateAccentColor:   [3]float32{0.72, 0.86, 1.0},
	}
	if _, err := r.Draw(fr); err != nil {
		t.Fatalf("Draw UE5 plate: %v", err)
	}
	rgba, w, h, err := r.ReadbackRGBA()
	if err != nil {
		t.Fatalf("ReadbackRGBA: %v", err)
	}
	outPath := filepath.Join("..", "..", "..", "spikes", "spike-b-compositor", "out", "anyma_ue5_void_relight_lasers.png")
	if err := saveRGBAToPNG(outPath, rgba, w, h); err != nil {
		t.Fatalf("saveRGBAToPNG: %v", err)
	}
	t.Logf("Saved %dx%d composited UE5 Anyma plate frame to %s (decoded %d frames)", w, h, outPath, len(ring.slots))
}
