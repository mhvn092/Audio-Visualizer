package wgpu

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"visualizer/gfx"
	"visualizer/internal/clock"
	"visualizer/internal/render"

	"github.com/gogpu/naga"
)

// TestColossusWGSLCompiles verifies all 5 Phase 2 WGSL shader modules compile to SPIR-V cleanly.
func TestColossusWGSLCompiles(t *testing.T) {
	modules := map[string]string{
		"colossus.wgsl":           embeddedColossusWGSL,
		"colossus_particles.wgsl": embeddedColossusCommonWGSL + "\n" + embeddedColossusParticlesWGSL,
		"colossus_cull.wgsl":      embeddedColossusCommonWGSL + "\n" + embeddedColossusCullWGSL,
		"colossus_froxel.wgsl":    embeddedColossusCommonWGSL + "\n" + embeddedColossusFroxelWGSL,
		"colossus_post.wgsl":      embeddedColossusCommonWGSL + "\n" + embeddedColossusPostWGSL,
	}
	for name, src := range modules {
		spv, err := naga.Compile(src)
		if err != nil {
			t.Fatalf("%s failed to compile: %v", name, err)
		}
		if len(spv) == 0 || len(spv)%4 != 0 {
			t.Fatalf("%s unexpected SPIR-V size %d", name, len(spv))
		}
	}
}

// TestColossusShaderCopiesInSync keeps shaders/colossus.wgsl (hot-reload source) identical to the embedded copy.
func TestColossusShaderCopiesInSync(t *testing.T) {
	a, err := os.ReadFile("colossus.wgsl")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "shaders", "colossus.wgsl"))
	if err != nil {
		t.Fatal(err)
	}
	if string(a) != string(b) {
		t.Fatal("shaders/colossus.wgsl and internal/render/wgpu/colossus.wgsl differ")
	}
}

// TestWorldConfigYAMLRoundTrip checks the world file loads, matches the built-in defaults on the
// key look parameters, and survives a save/load cycle ("all look parameters saved to the world file").
func TestWorldConfigYAMLRoundTrip(t *testing.T) {
	path := filepath.Join("..", "..", "..", "shows", "worlds", "chrome_colossus.yaml")
	cfg, err := LoadWorldConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name == "" || len(cfg.LightCards) == 0 || len(cfg.SpotLights) == 0 {
		t.Fatalf("world file incomplete: %+v", cfg.Name)
	}
	if len(cfg.Looks) < 3 {
		t.Fatalf("expected ice_white/warm_amber/laser_red looks, got %d", len(cfg.Looks))
	}

	tmp := filepath.Join(t.TempDir(), "w.yaml")
	if err := SaveWorldConfig(tmp, cfg); err != nil {
		t.Fatal(err)
	}
	back, err := LoadWorldConfig(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if back.Hero != cfg.Hero || back.Lens != cfg.Lens || back.Volumetrics.HazeDensity != cfg.Volumetrics.HazeDensity {
		t.Fatal("round trip changed look parameters")
	}
}

// TestChromeColossusStaticScene checks the procedural hero/stage geometry is non-degenerate.
func TestChromeColossusStaticScene(t *testing.T) {
	cfg := DefaultChromeColossusConfig()
	verts, _ := buildChromeColossusStaticScene(cfg)
	if len(verts) < 300 || len(verts)%3 != 0 {
		t.Fatalf("static scene has %d vertices (want >=300, multiple of 3)", len(verts))
	}
	for i, v := range verts {
		for _, c := range append(v.Pos[:], v.Normal[:]...) {
			if math.IsNaN(float64(c)) || math.IsInf(float64(c), 0) {
				t.Fatalf("vertex %d has non-finite attribute: %+v", i, v)
			}
		}
		n := v.Normal
		l := math.Sqrt(float64(n[0]*n[0] + n[1]*n[1] + n[2]*n[2]))
		if math.Abs(l-1) > 1e-2 {
			t.Fatalf("vertex %d normal not unit length (%.4f)", i, l)
		}
	}
	if got := len(serializeVertices(verts)); got != len(verts)*colossusVertexStride {
		t.Fatalf("serialized %d bytes, want %d", got, len(verts)*colossusVertexStride)
	}
	crowd, shards := buildCrowdAndShardSeeds(cfg)
	if len(crowd) != cfg.Crowd.Count || len(shards) != cfg.Shards.Count {
		t.Fatalf("seed counts %d/%d, want %d/%d", len(crowd), len(shards), cfg.Crowd.Count, cfg.Shards.Count)
	}
}

// TestLightCardBasisOrthonormal checks the Euler-rotated light-card frames used for IBL and LTC.
func TestLightCardBasisOrthonormal(t *testing.T) {
	dot := func(a, b [3]float32) float64 {
		return float64(a[0]*b[0] + a[1]*b[1] + a[2]*b[2])
	}
	for _, c := range buildGPULightCards(DefaultChromeColossusConfig().LightCards) {
		if math.Abs(dot(c.AxisX, c.AxisX)-1) > 1e-4 || math.Abs(dot(c.AxisY, c.AxisY)-1) > 1e-4 || math.Abs(dot(c.Normal, c.Normal)-1) > 1e-4 {
			t.Fatalf("non-unit axes: %+v", c)
		}
		if math.Abs(dot(c.AxisX, c.AxisY)) > 1e-4 || math.Abs(dot(c.AxisX, c.Normal)) > 1e-4 || math.Abs(dot(c.AxisY, c.Normal)) > 1e-4 {
			t.Fatalf("non-orthogonal axes: %+v", c)
		}
	}
}

// TestStrobePhotosensitivityCap verifies the non-negotiable photosensitivity rule:
// full-screen strobe flashes never exceed 3 flashes per second even under continuous 120 Hz onset spikes.
func TestStrobePhotosensitivityCap(t *testing.T) {
	cfg := DefaultChromeColossusConfig()
	var dir colossusDirector
	dt := float32(1.0 / 120.0)
	flashes := 0
	var prevFlash float32

	// Simulate 10 seconds at 120 Hz with maximum onset & kick on every single frame in Drop section.
	for i := 0; i < 1200; i++ {
		f := &render.Frame{
			Time:       float32(i) * dt,
			DT:         dt,
			FrameIndex: uint64(i),
			ActiveAct:  render.WorldChromeColossus,
			Features:   clock.Features{Bass: 1.0, Mid: 1.0, Treble: 1.0, Onset: 1.0, Kick: 1.0, Snare: 1.0, Loudness: 1.0},
			Clock:      clock.Clock{BPM: 128, Bar: 16, BeatPhase: 0.01, Section: clock.SectionDrop},
			SmoothBass: 1.0,
		}
		s := dir.update(f, &cfg, nil, true)
		if s.flash > 0.30 && prevFlash <= 0.30 {
			flashes++
		}
		prevFlash = s.flash
	}

	flashesPerSec := float64(flashes) / 10.0
	t.Logf("10s continuous-onset stress test: %d total strobe triggers (%.2f flashes/s)", flashes, flashesPerSec)
	if flashesPerSec > 3.0 {
		t.Fatalf("photosensitivity violation: %.2f flashes/s exceeds 3.0 flashes/s limit", flashesPerSec)
	}
	if flashes == 0 {
		t.Fatalf("expected at least 1 strobe flash during Drop section, got 0")
	}
}

// TestLookDevLiveEditAndSave verifies Task 9: live look-dev web server edits look parameters in real time
// and saves presets directly back to the world YAML file.
func TestLookDevLiveEditAndSave(t *testing.T) {
	tmpWorld := filepath.Join(t.TempDir(), "chrome_colossus.yaml")
	if err := SaveWorldConfig(tmpWorld, DefaultChromeColossusConfig()); err != nil {
		t.Fatal(err)
	}

	r := New()
	err := r.Init(render.Config{
		Width:       640,
		Height:      360,
		QualityTier: "High",
		Headless:    true,
		WorldPath:   tmpWorld,
		LookDevAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Skipf("WebGPU/Vulkan device unavailable: %v", err)
	}
	defer r.Close()

	addr := r.LookDevAddr()
	if addr == "" {
		t.Fatal("expected LookDevAddr to be bound")
	}
	baseURL := "http://" + addr

	// 1. GET / serves the HTML control page.
	resp, err := http.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("GET / failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d", resp.StatusCode)
	}

	// 2. GET /api/state returns current LookDevPayload.
	resp, err = http.Get(baseURL + "/api/state")
	if err != nil {
		t.Fatalf("GET /api/state failed: %v", err)
	}
	var state LookDevPayload
	if err := json.NewDecoder(resp.Body).Decode(&state); err != nil {
		resp.Body.Close()
		t.Fatalf("decode /api/state failed: %v", err)
	}
	resp.Body.Close()

	// 3. Modify parameters via POST /api/state and verify live update.
	state.World.Hero.Roughness = 0.14
	state.World.Hero.SeamBaseEmission = 19.5
	state.World.Volumetrics.HazeDensity = 0.042
	state.World.Lens.FocalLengthMm = 65.0
	state.Look = "laser_red"

	bodyBytes, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	postResp, err := http.Post(baseURL+"/api/state", "application/json", bytes.NewReader(bodyBytes))
	if err != nil {
		t.Fatalf("POST /api/state failed: %v", err)
	}
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/state status = %d", postResp.StatusCode)
	}

	gotCfg := r.GetWorldConfig()
	if math.Abs(float64(gotCfg.Hero.Roughness-0.14)) > 1e-5 || math.Abs(float64(gotCfg.Lens.FocalLengthMm-65.0)) > 1e-5 {
		t.Fatalf("live config did not update: %+v", gotCfg.Hero)
	}

	// 4. POST /api/save writes the live parameters back to tmpWorld on disk.
	saveResp, err := http.Post(baseURL+"/api/save", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /api/save failed: %v", err)
	}
	saveResp.Body.Close()
	if saveResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/save status = %d", saveResp.StatusCode)
	}

	reloaded, err := LoadWorldConfig(tmpWorld)
	if err != nil {
		t.Fatalf("LoadWorldConfig after save failed: %v", err)
	}
	if math.Abs(float64(reloaded.Hero.Roughness-0.14)) > 1e-4 ||
		math.Abs(float64(reloaded.Hero.SeamBaseEmission-19.5)) > 1e-4 ||
		math.Abs(float64(reloaded.Volumetrics.HazeDensity-0.042)) > 1e-4 ||
		math.Abs(float64(reloaded.Lens.FocalLengthMm-65.0)) > 1e-4 {
		t.Fatalf("saved YAML did not persist edited look parameters: %+v", reloaded)
	}
}

type frameMetrics struct {
	darkPct   float64
	midPct    float64
	brightPct float64
	maxLuma   float64
	avgR      float64
	avgG      float64
	avgB      float64
}

func analyzeRGBA(rgba []byte) frameMetrics {
	total := len(rgba) / 4
	if total == 0 {
		return frameMetrics{}
	}
	var dark, mid, bright int
	var maxLuma, sumR, sumG, sumB float64
	for i := 0; i < len(rgba); i += 4 {
		r := float64(rgba[i])
		g := float64(rgba[i+1])
		b := float64(rgba[i+2])
		luma := 0.2126*r + 0.7152*g + 0.0722*b
		if luma < 25.5 { // < 10% luminance
			dark++
		} else if luma < 180.0 {
			mid++
		} else {
			bright++
		}
		if luma > maxLuma {
			maxLuma = luma
		}
		sumR += r
		sumG += g
		sumB += b
	}
	return frameMetrics{
		darkPct:   100.0 * float64(dark) / float64(total),
		midPct:    100.0 * float64(mid) / float64(total),
		brightPct: 100.0 * float64(bright) / float64(total),
		maxLuma:   maxLuma,
		avgR:      sumR / float64(total),
		avgG:      sumG / float64(total),
		avgB:      sumB / float64(total),
	}
}

// TestChromeColossusShotsAndLooks renders the Chrome Colossus world across key camera shots and looks,
// saves stills for inspection under docs/plan/screenshots/, and verifies art-direction rules:
//   - >= 60% of the frame is below 10% luminance in normal shots (true stage black, no gray haze veil)
//   - Crisp specular light-card reflections, emissive seam, halo arcs, and beams reach high brightness
//   - Distinct color grading between ice_white, warm_amber, and laser_red looks
func TestChromeColossusShotsAndLooks(t *testing.T) {
	const w, h = 1280, 720
	r := New()
	err := r.Init(render.Config{
		Width:       w,
		Height:      h,
		QualityTier: "Ultra",
		Headless:    true,
		WorldPath:   filepath.Join("..", "..", "..", "shows", "worlds", "chrome_colossus.yaml"),
	})
	if err != nil {
		t.Skipf("WebGPU/Vulkan device unavailable: %v", err)
	}
	defer r.Close()

	shots := []struct {
		name       string
		section    clock.SectionKind
		bar        int
		cameraShot string
		look       string
		pose       string
		dissolve   float32
		bass       float32
		mid        float32
		treble     float32
		onset      float32
	}{
		{
			name:       "colossus_drop1_ice_white",
			section:    clock.SectionDrop,
			bar:        16,
			cameraShot: "wide",
			look:       "ice_white",
			pose:       "wings",
			dissolve:   0.0,
			bass:       0.92,
			mid:        0.78,
			treble:     0.72,
			onset:      0.65,
		},
		{
			name:       "colossus_drop2_laser_red",
			section:    clock.SectionDrop,
			bar:        40,
			cameraShot: "reveal",
			look:       "laser_red",
			pose:       "wings",
			dissolve:   0.0,
			bass:       0.95,
			mid:        0.85,
			treble:     0.88,
			onset:      0.70,
		},
		{
			name:       "colossus_break_warm_amber_seam",
			section:    clock.SectionBreak,
			bar:        32,
			cameraShot: "seam",
			look:       "warm_amber",
			pose:       "shatter",
			dissolve:   0.28,
			bass:       0.45,
			mid:        0.82,
			treble:     0.64,
			onset:      0.20,
		},
		{
			name:       "colossus_crowd_pov",
			section:    clock.SectionBuild,
			bar:        20,
			cameraShot: "crowd",
			look:       "ice_white",
			pose:       "awaken",
			dissolve:   0.0,
			bass:       0.88,
			mid:        0.70,
			treble:     0.65,
			onset:      0.50,
		},
	}

	metricsByName := make(map[string]frameMetrics)
	dt := float32(1.0 / 60.0)
	frameIdx := uint64(1)

	for _, s := range shots {
		// Warm up 12 frames so froxel temporal history, particle simulation, and TAAU settle.
		for i := 0; i < 12; i++ {
			f := &render.Frame{
				Time:               float32(frameIdx) * dt,
				DT:                 dt,
				FrameIndex:         frameIdx,
				ActiveAct:          render.WorldChromeColossus,
				PrevAct:            render.WorldChromeColossus,
				TransitionProgress: 1.0,
				SmoothBass:         s.bass,
				SmoothMid:          s.mid,
				SmoothTreble:       s.treble,
				Features: clock.Features{
					Bass:   s.bass,
					Mid:    s.mid,
					Treble: s.treble,
					Onset:  s.onset,
					Kick:   s.bass,
					Snare:  s.mid,
					Hat:    s.treble,
				},
				Clock: clock.Clock{
					BPM:       128.0,
					BeatPhase: 0.12,
					Bar:       s.bar,
					Section:   s.section,
				},
				ArtFeatures:  gfx.DefaultArtFeatures(),
				CameraShot:   s.cameraShot,
				LookOverride: s.look,
				PoseOverride: s.pose,
				Dissolve:     s.dissolve,
			}
			if _, err := r.Draw(f); err != nil {
				t.Fatalf("Draw(%s) failed: %v", s.name, err)
			}
			frameIdx++
		}

		rgba, _, _, err := r.ReadbackRGBA()
		if err != nil {
			t.Fatalf("ReadbackRGBA(%s) failed: %v", s.name, err)
		}
		outPath := filepath.Join("..", "..", "..", "docs", "plan", "screenshots", s.name+".png")
		if err := saveRGBAToPNG(outPath, rgba, w, h); err != nil {
			t.Fatalf("saveRGBAToPNG(%s) failed: %v", s.name, err)
		}

		m := analyzeRGBA(rgba)
		metricsByName[s.name] = m
		t.Logf("Shot %-32s: dark(<10%%)=%.1f%% mid=%.1f%% bright(>70%%)=%.2f%% maxLuma=%.1f avgRGB=(%.1f, %.1f, %.1f)",
			s.name, m.darkPct, m.midPct, m.brightPct, m.maxLuma, m.avgR, m.avgG, m.avgB)

		// Art-direction Rule 1: >= 60% of the frame is below 10% luminance in normal shots.
		if m.darkPct < 60.0 {
			t.Fatalf("%s violated art direction black-floor rule: darkPct=%.1f%% (want >= 60%%)", s.name, m.darkPct)
		}
		// Art-direction Rule 2: Crisp light-card reflections, seam, halo, and beams must produce bright highlights.
		if m.maxLuma < 180.0 {
			t.Fatalf("%s lacks specular/emissive highlights: maxLuma=%.1f (want >= 180)", s.name, m.maxLuma)
		}
	}

	// Verify distinct color palettes between ice_white (cool blue-silver) and laser_red / warm_amber (warm red-amber).
	ice := metricsByName["colossus_drop1_ice_white"]
	red := metricsByName["colossus_drop2_laser_red"]
	amber := metricsByName["colossus_break_warm_amber_seam"]
	if ice.avgB <= ice.avgR && red.avgR <= red.avgB && amber.avgR <= amber.avgB {
		t.Fatalf("expected distinct color grading between ice_white RGB(%.1f,%.1f,%.1f), laser_red RGB(%.1f,%.1f,%.1f), warm_amber RGB(%.1f,%.1f,%.1f)",
			ice.avgR, ice.avgG, ice.avgB, red.avgR, red.avgG, red.avgB, amber.avgR, amber.avgG, amber.avgB)
	}
}

// TestLaserAndHaloTemporalStability verifies that across consecutive frames with TAA Halton jitter and
// camera drift, the laser fan and halo arcs do not exhibit high-frequency aliasing shimmer.
func TestLaserAndHaloTemporalStability(t *testing.T) {
	const w, h = 1280, 720
	r := New()
	err := r.Init(render.Config{
		Width:       w,
		Height:      h,
		QualityTier: "High",
		Headless:    true,
		WorldPath:   filepath.Join("..", "..", "..", "shows", "worlds", "chrome_colossus.yaml"),
	})
	if err != nil {
		t.Skipf("WebGPU/Vulkan device unavailable: %v", err)
	}
	defer r.Close()

	dt := float32(1.0 / 60.0)
	var prevRGBA []byte
	var maxMeanDiff float64

	for i := 1; i <= 24; i++ {
		f := &render.Frame{
			Time:               10.0 + float32(i)*dt,
			DT:                 dt,
			FrameIndex:         uint64(i),
			ActiveAct:          render.WorldChromeColossus,
			PrevAct:            render.WorldChromeColossus,
			TransitionProgress: 1.0,
			SmoothBass:         0.85,
			SmoothMid:          0.75,
			SmoothTreble:       0.70,
			Features:           clock.Features{Bass: 0.85, Mid: 0.75, Treble: 0.70, Onset: 0.3, Kick: 0.85, Hat: 0.70},
			Clock:              clock.Clock{BPM: 128.0, BeatPhase: float32(i%30) / 30.0, Bar: 16, Section: clock.SectionDrop},
			ArtFeatures:        gfx.DefaultArtFeatures(),
			CameraShot:         "wide",
			LookOverride:       "ice_white",
			PoseOverride:       "wings",
		}
		if _, err := r.Draw(f); err != nil {
			t.Fatalf("Draw frame %d failed: %v", i, err)
		}
		if i < 8 {
			continue // let TAAU and froxel temporal history warm up
		}
		curr, _, _, err := r.ReadbackRGBA()
		if err != nil {
			t.Fatalf("ReadbackRGBA frame %d failed: %v", i, err)
		}
		if prevRGBA != nil {
			var sumDiff float64
			for p := 0; p < len(curr); p += 4 {
				dr := math.Abs(float64(curr[p]) - float64(prevRGBA[p]))
				dg := math.Abs(float64(curr[p+1]) - float64(prevRGBA[p+1]))
				db := math.Abs(float64(curr[p+2]) - float64(prevRGBA[p+2]))
				sumDiff += (dr + dg + db) / 3.0
			}
			meanDiff := sumDiff / float64(w*h)
			if meanDiff > maxMeanDiff {
				maxMeanDiff = meanDiff
			}
		}
		prevRGBA = append(prevRGBA[:0], curr...)
	}

	t.Logf("Temporal stability across 16 settled TAA frames: max frame-to-frame mean pixel delta = %.2f / 255", maxMeanDiff)
	if maxMeanDiff > 8.0 {
		t.Fatalf("excessive temporal shimmer detected: max frame-to-frame mean delta %.2f > 8.0", maxMeanDiff)
	}
}

// TestChromeColossus1440pBenchmark verifies Phase 2 Acceptance Criterion 1:
// "Chrome Colossus renders at 1440p <= 8.3 ms p99 on the target GPU, all passes on."
func TestChromeColossus1440pBenchmark(t *testing.T) {
	const w, h = 2560, 1440
	r := New()
	err := r.Init(render.Config{
		Width:       w,
		Height:      h,
		QualityTier: "High",
		Headless:    true,
		WorldPath:   filepath.Join("..", "..", "..", "shows", "worlds", "chrome_colossus.yaml"),
	})
	if err != nil {
		t.Skipf("WebGPU/Vulkan device unavailable: %v", err)
	}
	defer r.Close()

	dt := float32(1.0 / 120.0)
	// Warm up 30 frames (shaders, caches, pipelines, command buffers).
	for i := 1; i <= 30; i++ {
		f := &render.Frame{
			Time:               float32(i) * dt,
			DT:                 dt,
			FrameIndex:         uint64(i),
			ActiveAct:          render.WorldChromeColossus,
			PrevAct:            render.WorldChromeColossus,
			TransitionProgress: 1.0,
			SmoothBass:         0.90,
			SmoothMid:          0.75,
			SmoothTreble:       0.70,
			Features:           clock.Features{Bass: 0.90, Mid: 0.75, Treble: 0.70, Onset: 0.55, Kick: 0.90, Hat: 0.70},
			Clock:              clock.Clock{BPM: 128.0, BeatPhase: float32(i%60) / 60.0, Bar: 16, Section: clock.SectionDrop},
			ArtFeatures:        gfx.DefaultArtFeatures(),
		}
		if _, err := r.Draw(f); err != nil {
			t.Fatalf("warmup Draw failed: %v", err)
		}
	}

	const benchFrames = 240
	durations := make([]float64, 0, benchFrames)
	var lastStats render.Stats

	for i := 1; i <= benchFrames; i++ {
		f := &render.Frame{
			Time:               1.0 + float32(i)*dt,
			DT:                 dt,
			FrameIndex:         uint64(30 + i),
			ActiveAct:          render.WorldChromeColossus,
			PrevAct:            render.WorldChromeColossus,
			TransitionProgress: 1.0,
			SmoothBass:         0.88,
			SmoothMid:          0.74,
			SmoothTreble:       0.68,
			Features:           clock.Features{Bass: 0.88, Mid: 0.74, Treble: 0.68, Onset: float32(i%15) / 15.0, Kick: 0.88, Hat: 0.68},
			Clock:              clock.Clock{BPM: 128.0, BeatPhase: float32(i%60) / 60.0, Bar: 16 + (i / 60), Section: clock.SectionDrop},
			ArtFeatures:        gfx.DefaultArtFeatures(),
			CameraShot:         "wide",
			LookOverride:       "ice_white",
			PoseOverride:       "wings",
		}
		start := time.Now()
		stats, err := r.Draw(f)
		if err != nil {
			t.Fatalf("benchmark Draw(%d) failed: %v", i, err)
		}
		// Wait for GPU queue completion every frame so we measure true GPU execution time, not just submission.
		_ = r.device.WaitIdle()
		elapsedMs := float64(time.Since(start).Nanoseconds()) / 1e6
		durations = append(durations, elapsedMs)
		lastStats = stats
	}

	// Also save a 2560x1440 benchmark still.
	if rgba1440, _, _, err := r.ReadbackRGBA(); err == nil {
		_ = saveRGBAToPNG(filepath.Join("..", "..", "..", "docs", "plan", "screenshots", "colossus_1440p_benchmark.png"), rgba1440, w, h)
	}

	sort.Float64s(durations)
	p50 := durations[benchFrames*50/100]
	p95 := durations[benchFrames*95/100]
	p99 := durations[benchFrames*99/100]

	var passSummary string
	for name, ms := range lastStats.GPUms {
		passSummary += fmt.Sprintf("%s=%.2fms ", name, ms)
	}

	t.Logf("Chrome Colossus 2560x1440 (%d frames, scale=%.2f, internal=%dx%d): p50=%.2f ms, p95=%.2f ms, p99=%.2f ms | passes: %s",
		benchFrames, lastStats.RenderScale, r.sdfW, r.sdfH, p50, p95, p99, passSummary)

	if p99 > 8.3 {
		t.Fatalf("1440p p99 frame time %.2f ms exceeds 8.3 ms budget", p99)
	}
}


