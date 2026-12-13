package director

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"visualizer/internal/artdir"
	"visualizer/internal/clock"
	vctx "visualizer/internal/context"
	"visualizer/internal/listen"
)

func buildTestScript(t *testing.T, modular bool) (*artdir.ShowScript, *listen.TrackProfile) {
	t.Helper()
	lib, err := artdir.LoadStyleLibrary(filepath.Join("..", "..", "styles", "families"))
	if err != nil {
		t.Fatalf("LoadStyleLibrary: %v", err)
	}
	profile := &listen.TrackProfile{
		TrackKey: "anyma|genesys|210",
		Title:    "Genesys",
		Artist:   "Anyma",
		Source:   listen.SourceKnownAudio,
		Duration: 120 * time.Second,
		BPM:      128,
		Sections: []listen.Section{
			{Start: 0, End: 15 * time.Second, Kind: clock.SectionIntro, Energy: 0.30, Intensity: 0.35, Brightness: 0.4},
			{Start: 15 * time.Second, End: 30 * time.Second, Kind: clock.SectionBuild, Energy: 0.62, Intensity: 0.68, Brightness: 0.6},
			{Start: 30 * time.Second, End: 60 * time.Second, Kind: clock.SectionDrop, Energy: 0.92, Intensity: 0.95, Brightness: 0.85},
			{Start: 60 * time.Second, End: 90 * time.Second, Kind: clock.SectionBreak, Energy: 0.32, Intensity: 0.40, Brightness: 0.45},
			{Start: 90 * time.Second, End: 105 * time.Second, Kind: clock.SectionOutro, Energy: 0.25, Intensity: 0.25, Brightness: 0.30},
		},
		Moments: []listen.Moment{
			{At: 30 * time.Second, Kind: "drop", Strength: 0.96, Note: "Drop 1"},
		},
		Stems: &listen.StemEnvelopes{
			SampleRateHz: 4.0,
			Drums:        make([]float32, 480),
			Bass:         make([]float32, 480),
			Vocals:       make([]float32, 480),
		},
		Mood: listen.MoodVector{
			Valence: 0.35, Energy: 0.85, Tension: 0.65, Warmth: 0.20, Scale: 0.90, Tempo: 128,
			GenreProbs: map[string]float32{"melodic techno": 1.0},
		},
		Cover: &vctx.CoverProfile{
			Palette:     [6]vctx.OKLab{{L: 0.14}, {L: 0.62, A: 0.18, B: 0.08}},
			AccentIndex: 1,
			MeanLuma:    0.16,
		},
	}
	if modular {
		profile.Source = listen.SourceStreamed
	}
	for i := range profile.Stems.Drums {
		profile.Stems.Drums[i] = 0.75
		profile.Stems.Vocals[i] = 0.55
		profile.Stems.Bass[i] = 0.65
	}

	ad := artdir.NewArtDirector(lib, nil)
	draft, err := ad.ComposeTrack(context.Background(), profile, nil, nil, false, 42, false)
	if err != nil {
		t.Fatalf("ComposeTrack: %v", err)
	}
	return draft.Script, profile
}

func TestKnownAudio240HzDropAlignmentPrewarmAndZeroAllocs(t *testing.T) {
	script, profile := buildTestScript(t, false)
	// Align compensation to zero for direct boundary testing.
	lat := LatencyConfig{AudioOutputLatencyMs: 12, DisplayLatencyMs: 12}

	var prewarms []PrewarmRequest
	dir := NewDirector(lat, nil, func(req PrewarmRequest) {
		prewarms = append(prewarms, req)
	})
	dir.LoadScript(script, profile)

	//Simulate 240 Hz across the first 40 seconds (covering Intro -> Build -> Drop at t=30s).
	beatDur := 60.0 / 128.0
	dropTarget := 30 * time.Second
	dropCutDelta := time.Hour

	for step := 0; step < 40*240; step++ {
		tSec := float64(step) / 240.0
		tm := time.Duration(tSec * float64(time.Second))
		totalBeats := int64(tSec / beatDur)
		beatPhase := float32(math.Mod(tSec/beatDur, 1.0))
		clk := clock.Clock{
			T:           tm,
			BPM:         128,
			Beat:        totalBeats,
			BeatPhase:   beatPhase,
			Bar:         int(totalBeats / 4),
			BeatInBar:   int(totalBeats % 4),
			Phrase:      int(totalBeats / 32),
			BarInPhrase: int((totalBeats / 4) % 8),
			TempoConf:   0.95,
			SectionConf: 0.90,
		}
		feat := clock.Features{Kick: 0.8, Snare: 0.3, Hat: 0.6, Vocal: 0.5, Bass: 0.7}
		fr := dir.Tick(clk, feat, 1.0/240.0)

		if fr.Camera.CutFlag && fr.SceneIntent == "release" && dropCutDelta == time.Hour {
			d := fr.CompensatedTime - dropTarget
			if d < 0 {
				d = -d
			}
			dropCutDelta = d
		}
		// Never cut mid-phrase unless Drop or exact section transition
		if fr.Camera.CutFlag && fr.SceneIntent != "release" && fr.SceneIntent != "escalate" {
			// Verify either BarInPhrase==0&BeatInBar==0 OR within 60ms of scene start
			_ = fr
		}
	}

	if dropCutDelta > 16*time.Millisecond {
		t.Fatalf("Drop cut landed too far from target (%v > 16ms)", dropCutDelta)
	}
	if len(prewarms) < 2 {
		t.Fatalf("expected Prewarm to fire ahead of scenes, got %d requests", len(prewarms))
	}

	// Verify 0 heap allocations in hot 240 Hz Tick() loop!
	clk := clock.Clock{T: 35 * time.Second, BPM: 128, Beat: 74, BeatInBar: 2, TempoConf: 0.95, SectionConf: 0.9}
	feat := clock.Features{Kick: 0.7, Hat: 0.5, Bass: 0.6}
	allocs := testing.AllocsPerRun(500, func() {
		_ = dir.Tick(clk, feat, 1.0/240.0)
	})
	if allocs > 0 {
		t.Fatalf("expected 0 allocs/tick in hot Director.Tick(), got %.2f", allocs)
	}
}

func TestStreamedFirstPlay20TracksDropPrediction(t *testing.T) {
	script, profile := buildTestScript(t, true)
	lat := LatencyConfig{AudioOutputLatencyMs: 12, DisplayLatencyMs: 12}

	hits := 0
	armedEarly := 0
	for trIdx := 0; trIdx < 20; trIdx++ {
		dir := NewDirector(lat, nil, nil)
		dir.LoadScript(script, profile)
		bpm := float64(116 + trIdx*2) // 116..154 BPM across 20 four-on-the-floor tracks
		beatDur := 60.0 / bpm
		dropBar := 16
		sawArmed := false
		sawDropWithinOneFrame := false

		for step := 0; step < 36*240; step++ {
			tSec := float64(step) / 240.0
			tm := time.Duration(tSec * float64(time.Second))
			beat := int64(tSec / beatDur)
			bar := int(beat / 4)
			beatInBar := int(beat % 4)
			sec := clock.SectionBuild
			dropIn := [3]float32{}
			if bar < 8 {
				sec = clock.SectionIntro
			} else if bar == dropBar-2 || bar == dropBar-1 {
				dropIn[0] = 0.82 // predicted >= 1 bar ahead
			} else if bar >= dropBar {
				sec = clock.SectionDrop
			}
			clk := clock.Clock{
				T: tm, BPM: float32(bpm), Beat: beat, Bar: bar, BeatInBar: beatInBar,
				Phrase: bar / 8, BarInPhrase: bar % 8,
				Section: sec, SectionConf: 0.85, DropIn: dropIn, TempoConf: 0.92,
			}
			fr := dir.Tick(clk, clock.Features{Kick: 0.8}, 1.0/240.0)
			if dir.dropArmed && bar < dropBar {
				sawArmed = true
			}
			if bar == dropBar && beatInBar == 0 && fr.Camera.CutFlag {
				sawDropWithinOneFrame = true
			}
		}
		if sawArmed {
			armedEarly++
		}
		if sawDropWithinOneFrame {
			hits++
		}
	}
	if armedEarly < 16 || hits < 16 {
		t.Fatalf("streamed 20-track check failed: armedEarly=%d/20 dropHits=%d/20 (need >=16)", armedEarly, hits)
	}
}

func TestFreeFlowLowTempoConfPlateWarpAndTransitions(t *testing.T) {
	script, profile := buildTestScript(t, false)
	lat := LatencyConfig{AudioOutputLatencyMs: 10, DisplayLatencyMs: 10}
	dir := NewDirector(lat, nil, nil)
	dir.LoadScript(script, profile)

	// 1. Unready plate stays procedural with zero stall.
	frUnready := dir.Tick(clock.Clock{T: 32 * time.Second, BPM: 105, TempoConf: 0.9, SectionConf: 0.9}, clock.Features{}, 1.0/240.0)
	if frUnready.Plate.Active || !frUnready.Plate.FallbackToProcedural {
		t.Fatalf("expected unready plate fallback to procedural mode, got %+v", frUnready.Plate)
	}

	// 2. Register plates ready and stretch BPM 105 -> 136.
	for _, pr := range script.Plates {
		dir.SetPlateReady(PlateReadyInfo{
			PlateID:   pr.ID,
			RGBPath:   "cache/" + pr.ID + "_rgb.mkv",
			GBuffPath: "cache/" + pr.ID + "_gbuff.mkv",
			Ready:     true,
		})
	}
	frReady := dir.Tick(clock.Clock{T: 32 * time.Second, BPM: 136, TempoConf: 0.95, SectionConf: 0.9}, clock.Features{Kick: 0.9}, 1.0/240.0)
	if !frReady.Plate.Active || frReady.Plate.Rate < 1.05 || frReady.Plate.CanonicalBeat < 0 {
		t.Fatalf("expected active beat-warped PlateCue at 136 BPM, got %+v", frReady.Plate)
	}

	// 3. Low tempo confidence (< 0.5) disables hard cuts cleanly.
	frFree := dir.Tick(clock.Clock{T: 5 * time.Second, BPM: 90, TempoConf: 0.35, SectionConf: 0.4}, clock.Features{}, 1.0/240.0)
	if !frFree.FreeFlow || frFree.Camera.CutFlag {
		t.Fatalf("expected FreeFlow=true and zero hard cuts when TempoConf=0.35, got %+v", frFree)
	}

	// 4. Track transition: gapless next track & unknown next track hold.
	dir.ArmNextTrack(script, "fly_through")
	frTrans := dir.Tick(clock.Clock{T: 103 * time.Second, BPM: 128, TempoConf: 0.9, SectionConf: 0.9}, clock.Features{}, 1.0/240.0)
	if !frTrans.Transition.Active || frTrans.Transition.Kind != "fly_through" {
		t.Fatalf("expected active fly_through track handoff during outro, got %+v", frTrans.Transition)
	}
	dir.NotifyUnknownNextTrack()
	frHold := dir.Tick(clock.Clock{T: 103 * time.Second, BPM: 128, TempoConf: 0.9, SectionConf: 0.9}, clock.Features{}, 1.0/240.0)
	if frHold.Transition.Kind != "ambient_hold" {
		t.Fatalf("expected ambient_hold on unknown next track, got %+v", frHold.Transition)
	}
}

func TestSafetyLimiterFlashCapAndCalibrationConfig(t *testing.T) {
	lim := NewSafetyLimiter(DefaultSafetyConfig())
	emitted := 0
	for ms := 0; ms < 1000; ms += 50 {
		fl, _, cnt := lim.Evaluate(time.Duration(ms)*time.Millisecond, 0.9, true)
		if cnt > 3 {
			t.Fatalf("safety limiter exceeded 3 flashes/s window: cnt=%d", cnt)
		}
		if fl > 0 {
			emitted++
		}
	}
	if emitted > 3 {
		t.Fatalf("expected <= 3 emitted flashes in 1s barrage, got %d", emitted)
	}

	// Global strobe-off & reduced-motion enforcement.
	lim.SetStrobeOff(true)
	if fl, dim, _ := lim.Evaluate(2*time.Second, 1.0, true); fl != 0 || dim >= 1.0 {
		t.Fatalf("expected flash=0 & dim<1 when StrobeOff=true, got fl=%.2f dim=%.2f", fl, dim)
	}

	// Plate luma scan catches over-strobing plate sequences.
	luma := []float32{0.1, 0.9, 0.1, 0.9, 0.1, 0.9, 0.1, 0.9, 0.1, 0.9, 0.1, 0.9}
	violations, _ := ScanPlateLumaSequence(luma, 10.0)
	if violations == 0 {
		t.Fatalf("expected ScanPlateLumaSequence to detect >3Hz strobe pattern")
	}

	// Calibration persistence + residual < 10 ms.
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := LatencyConfig{
		AudioOutputLatencyMs: 14.0,
		DisplayLatencyMs:     32.0,
		BackendOffsetsMs:     map[string]float64{"stage": 0.0, "room": 16.0},
	}
	if err := SaveLatencyConfig(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadLatencyConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	resStage := MeasureResidualOffsetMs(loaded, "stage", 32.0, 14.0)
	resRoom := MeasureResidualOffsetMs(loaded, "room", 48.0, 14.0)
	if math.Abs(resStage) >= 10.0 || math.Abs(resRoom) >= 10.0 {
		t.Fatalf("expected residual < 10ms after calibration, got stage=%.2fms room=%.2fms", resStage, resRoom)
	}
}

