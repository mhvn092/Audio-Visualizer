package wgpu

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"visualizer/gfx"
	"visualizer/internal/clock"
	"visualizer/internal/render"

	"github.com/gogpu/wgpu"
)

func TestFrameGraphValidation(t *testing.T) {
	fg := NewFrameGraph()
	fg.SetResource("noise_3d", nil)
	fg.SetResource("art_2d", nil)
	fg.SetResource("history_prev", nil)
	fg.SetResource("world_lut_3d", nil)
	fg.SetResource("blue_noise_2d", nil)

	fg.AddPass(PassNode{
		Name:    "sdf",
		Inputs:  []string{"noise_3d", "art_2d"},
		Outputs: []string{"sdf_half"},
		Record:  func(_ *wgpu.CommandEncoder) error { return nil },
	})
	fg.AddPass(PassNode{
		Name:    "composite",
		Inputs:  []string{"sdf_half", "history_prev"},
		Outputs: []string{"history_curr"},
		Record:  func(_ *wgpu.CommandEncoder) error { return nil },
	})
	fg.AddPass(PassNode{
		Name:    "bloom",
		Inputs:  []string{"history_curr"},
		Outputs: []string{"bloom_mip_0"},
		Record:  func(_ *wgpu.CommandEncoder) error { return nil },
	})
	fg.AddPass(PassNode{
		Name:    "finish",
		Inputs:  []string{"history_curr", "bloom_mip_0", "world_lut_3d", "blue_noise_2d"},
		Outputs: []string{"swapchain"},
		Record:  func(_ *wgpu.CommandEncoder) error { return nil },
	})

	if err := fg.Validate(); err != nil {
		t.Fatalf("expected valid frame graph, got error: %v", err)
	}

	// Add a pass with an unproduced input and verify Validate fails
	fg.AddPass(PassNode{
		Name:    "broken",
		Inputs:  []string{"missing_tex"},
		Outputs: []string{"out"},
		Record:  func(_ *wgpu.CommandEncoder) error { return nil },
	})
	if err := fg.Validate(); err == nil {
		t.Fatalf("expected frame graph validation error for missing_tex, got nil")
	}
}

func TestGovernorHysteresisAndScaling(t *testing.T) {
	gov := NewGovernor("High") // budget = 8.33 ms, initial scale = 0.75
	if gov.RenderScale() != 0.75 {
		t.Fatalf("expected initial scale 0.75, got %.2f", gov.RenderScale())
	}

	// Feed 14 ms frames (> 8.33 ms budget) for 0.6 seconds -> should drop scale by 10% to 0.65
	scaledDown := false
	for i := 0; i < 72; i++ {
		if gov.Observe(14.0, 1.0/60.0) {
			scaledDown = true
			break
		}
	}
	if !scaledDown || math.Abs(float64(gov.RenderScale()-0.65)) > 0.001 {
		t.Fatalf("expected scale to drop to 0.65 after 0.5s over budget, got %.2f (scaledDown=%v)", gov.RenderScale(), scaledDown)
	}

	// Advance past cooldown + feed 3.0s of 3.0 ms frames (< 70% of 8.33 ms = 5.83 ms) -> should increase by 5% to 0.70
	scaledUp := false
	for i := 0; i < 300; i++ {
		if gov.Observe(3.0, 1.0/60.0) {
			scaledUp = true
			break
		}
	}
	if !scaledUp || math.Abs(float64(gov.RenderScale()-0.70)) > 0.001 {
		t.Fatalf("expected scale to increase to 0.70 after 3s under 70%% budget, got %.2f (scaledUp=%v)", gov.RenderScale(), scaledUp)
	}
}

func saveRGBAToPNG(path string, rgba []byte, w, h int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	copy(img.Pix, rgba)
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func TestGrayRampBlueNoiseDitherNoBanding(t *testing.T) {
	r := New()
	err := r.Init(render.Config{
		Width:       1280,
		Height:      720,
		TestPattern: "ramp",
		QualityTier: "High",
		Headless:    true,
		ShaderDir:   "../../../shaders",
	})
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	defer r.Close()

	frame := &render.Frame{
		Time:        1.0,
		DT:          1.0 / 120.0,
		FrameIndex:  1,
		TestPattern: "ramp",
		ArtFeatures: gfx.DefaultArtFeatures(),
	}
	if _, err := r.Draw(frame); err != nil {
		t.Fatalf("Draw(ramp) failed: %v", err)
	}

	rgba, w, h, err := r.ReadbackRGBA()
	if err != nil {
		t.Fatalf("ReadbackRGBA failed: %v", err)
	}

	// Compute column-averaged 8-bit gray value [0..255] across the 0-5% ramp
	colAvg := make([]float64, w)
	ditheredColumns := 0
	for x := 0; x < w; x++ {
		var sum float64
		minV, maxV := uint8(255), uint8(0)
		for y := 0; y < h; y++ {
			v := rgba[(y*w+x)*4]
			sum += float64(v)
			if v < minV {
				minV = v
			}
			if v > maxV {
				maxV = v
			}
		}
		colAvg[x] = sum / float64(h)
		if maxV > minV {
			ditheredColumns++
		}
	}

	// Verify left edge is ~0 and right edge is ~0.05 * 255 = 12.75
	if colAvg[0] > 0.6 {
		t.Errorf("expected left edge of 0-5%% ramp near 0, got %.2f", colAvg[0])
	}
	if math.Abs(colAvg[w-1]-12.75) > 0.8 {
		t.Errorf("expected right edge of 0-5%% ramp near 12.75, got %.2f", colAvg[w-1])
	}

	// Without dithering, an 8-bit 0-5% ramp has 12 hard step jumps of >= 1.0 DN between adjacent columns.
	// With 64x64 blue-noise dithering, adjacent column averages never jump by >= 0.35 DN and >90% of columns contain dithered micro-variation!
	maxStep := 0.0
	for x := 1; x < w; x++ {
		step := math.Abs(colAvg[x] - colAvg[x-1])
		if step > maxStep {
			maxStep = step
		}
	}
	if maxStep > 0.35 {
		t.Errorf("detected banding step of %.3f DN between adjacent columns (want <= 0.35)", maxStep)
	}
	if ditheredColumns < w*90/100 {
		t.Errorf("expected >= 90%% of columns to have blue-noise dither variance, got %d/%d", ditheredColumns, w)
	}

	_ = saveRGBAToPNG("../../../docs/plan/screenshots/ramp_0_5_percent.png", rgba, w, h)
	t.Logf("0-5%% gray ramp verified: left=%.2f/255, right=%.2f/255, maxAdjacentStep=%.4f DN, ditheredCols=%d/%d",
		colAvg[0], colAvg[w-1], maxStep, ditheredColumns, w)
}

func TestThreeActsVisualParityAndScreenshots(t *testing.T) {
	r := New()
	err := r.Init(render.Config{
		Width:       1280,
		Height:      720,
		QualityTier: "Ultra",
		Headless:    true,
		ShaderDir:   "../../../shaders",
	})
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	defer r.Close()

	// Upload a rich synthetic album cover to test triplanar projection
	artImg := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			artImg.SetRGBA(x, y, color.RGBA{
				R: uint8((x * 220) / 256),
				G: uint8((y * 140) / 256),
				B: uint8(180 - (x*100)/256),
				A: 255,
			})
		}
	}
	_ = r.Load(nil, render.AssetRef{Image: artImg})

	acts := []struct {
		id   render.WorldID
		file string
	}{
		{render.WorldMonolith, "../../../docs/plan/screenshots/act1_monolith.png"},
		{render.WorldOrganism, "../../../docs/plan/screenshots/act2_organism.png"},
		{render.WorldConstellation, "../../../docs/plan/screenshots/act3_constellation.png"},
	}

	var meanLumas [3]float64
	for idx, act := range acts {
		// Render 4 frames so temporal accumulation stabilizes cleanly
		for fIdx := uint64(0); fIdx < 4; fIdx++ {
			frame := &render.Frame{
				Time:               4.2 + float32(idx)*2.5,
				DT:                 1.0 / 120.0,
				FrameIndex:         fIdx,
				Features:           clock.Features{Bass: 0.65, Mid: 0.55, Treble: 0.50, Onset: 0.35},
				Clock:              clock.Clock{BPM: 126, BeatPhase: 0.2, Bar: 4},
				SmoothBass:         0.60,
				SmoothMid:          0.50,
				SmoothTreble:       0.45,
				ActiveAct:          act.id,
				TransitionProgress: 1.0,
				Evolution:          1.8,
				ArtFeatures:        gfx.DefaultArtFeatures(),
			}
			if _, err := r.Draw(frame); err != nil {
				t.Fatalf("Draw(%s) failed: %v", act.id, err)
			}
		}

		rgba, w, h, err := r.ReadbackRGBA()
		if err != nil {
			t.Fatalf("ReadbackRGBA(%s) failed: %v", act.id, err)
		}

		var lumaSum float64
		for i := 0; i < len(rgba); i += 4 {
			lumaSum += 0.2126*float64(rgba[i]) + 0.7152*float64(rgba[i+1]) + 0.0722*float64(rgba[i+2])
		}
		meanLumas[idx] = lumaSum / float64(w*h)
		if meanLumas[idx] < 5.0 || meanLumas[idx] > 240.0 {
			t.Errorf("act %s produced unexpected mean luminance %.2f", act.id, meanLumas[idx])
		}

		if err := saveRGBAToPNG(act.file, rgba, w, h); err != nil {
			t.Errorf("saveRGBAToPNG(%s): %v", act.file, err)
		}
		t.Logf("Act %s rendered and saved to %s (meanLuma=%.2f/255)", act.id, act.file, meanLumas[idx])
	}
}
