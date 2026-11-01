package main

import (
	"testing"

	"visualizer/gfx"
	"visualizer/internal/clock"
	"visualizer/internal/ear"
)

func TestZeroAllocSteadyStateDraw(t *testing.T) {
	g := &Game{}
	g.initUniforms()

	meta := ear.TrackMetadata{HueOffset: 0.4, GeoMode: 1}
	feat := clock.Features{Bass: 0.8, Mid: 0.5, Treble: 0.3, Onset: 0.9}
	clk := clock.Clock{BPM: 126.0, BeatPhase: 0.25, Bar: 12}
	art := gfx.DefaultArtFeatures()

	allocs := testing.AllocsPerRun(1000, func() {
		g.populateUniforms(1920, 1080, 12.34, meta, feat, clk, art)
		g.populateFrame(12.34, 1.0/120.0, meta, feat, clk, art)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocations in populateUniforms/populateFrame, got %.2f allocs/run", allocs)
	}
}

func TestSmoothedFeaturesDecayWithinOneSecond(t *testing.T) {
	g := &Game{
		smoothBass:   1.0,
		smoothMid:    1.0,
		smoothTreble: 1.0,
	}
	for tick := 0; tick < 60; tick++ {
		g.smoothBass = lerp(g.smoothBass, 0, 0.07)
		g.smoothMid = lerp(g.smoothMid, 0, 0.07)
		g.smoothTreble = lerp(g.smoothTreble, 0, 0.07)
	}
	if g.smoothBass > 0.02 || g.smoothMid > 0.02 || g.smoothTreble > 0.02 {
		t.Fatalf("expected smoothed features <= 0.02 after 60 ticks (1s), got bass=%.4f mid=%.4f treble=%.4f",
			g.smoothBass, g.smoothMid, g.smoothTreble)
	}
}
