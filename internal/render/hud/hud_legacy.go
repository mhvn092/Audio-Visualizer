//go:build legacy

package hud

import (
	"fmt"
	"image/color"
	"math"

	"visualizer/internal/clock"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/vector"
)

// Draw renders the metrics overlay on the target Ebiten screen (legacy build only).
func (h *MetricsHUD) Draw(screen *ebiten.Image, clk clock.Clock, feat clock.Features, latencyMs float64) {
	if !h.visible {
		return
	}

	fps := ebiten.ActualFPS()

	panelW := float32(270)
	panelH := float32(130)
	vector.FillRect(screen, 16, 16, panelW, panelH, color.RGBA{10, 12, 16, 210}, false)

	hudText := fmt.Sprintf(
		"COLOSSUS METRICS (F3)\n"+
			"FPS:        %.1f\n"+
			"Frame Time: p50: %.2f ms | p99: %.2f ms\n"+
			"Latency:    ~%.1f ms (audio->analysis)\n"+
			"Tempo:      %.1f BPM (conf: %.0f%%)\n"+
			"Beat Phase: %.2f (Bar %d, Beat %d/4)\n"+
			"Section:    %s",
		fps,
		h.p50, h.p99,
		latencyMs,
		clk.BPM, clk.TempoConf*100.0,
		clk.BeatPhase, clk.Bar+1, clk.BeatInBar+1,
		clk.Section.String(),
	)

	ebitenutil.DebugPrintAt(screen, hudText, 24, 24)

	dotX := float32(258)
	dotY := float32(32)
	dotRadius := float32(6.0)

	phaseDist := float64(clk.BeatPhase)
	if phaseDist > 0.5 {
		phaseDist = 1.0 - phaseDist
	}
	glow := float32(math.Max(0.0, 1.0-phaseDist*6.0))

	r := uint8(math.Min(255, float64(60+glow*195)))
	g := uint8(math.Min(255, float64(180+glow*75)))
	b := uint8(255)

	vector.FillCircle(screen, dotX, dotY, dotRadius+glow*3.0, color.RGBA{r, g, b, 255}, true)
}
