package hud

import (
	"fmt"
	"sort"
	"time"

	"visualizer/internal/clock"
	"visualizer/internal/render"
)

// MetricsHUD tracks performance and audio intelligence diagnostics toggled via F3.
type MetricsHUD struct {
	visible    bool
	frameTimes [120]float64
	frameIdx   int
	lastFrame  time.Time
	sortBuf    [120]float64
	p50        float64
	p95        float64
	p99        float64
	lastPcalc  time.Time
}

// NewMetricsHUD initializes the metrics HUD.
func NewMetricsHUD() *MetricsHUD {
	return &MetricsHUD{
		visible:   false,
		lastFrame: time.Now(),
	}
}

// Toggle flips visibility when F3 is pressed.
func (h *MetricsHUD) Toggle() {
	h.visible = !h.visible
}

// IsVisible returns whether the HUD is active.
func (h *MetricsHUD) IsVisible() bool {
	return h.visible
}

// Update records frame intervals and updates percentiles.
func (h *MetricsHUD) Update() {
	now := time.Now()
	dt := now.Sub(h.lastFrame).Seconds() * 1000.0 // ms
	h.lastFrame = now

	h.frameTimes[h.frameIdx] = dt
	h.frameIdx = (h.frameIdx + 1) % 120

	if now.Sub(h.lastPcalc) > 200*time.Millisecond {
		copy(h.sortBuf[:], h.frameTimes[:])
		sort.Float64s(h.sortBuf[:])
		h.p50 = h.sortBuf[60]
		h.p95 = h.sortBuf[114]
		h.p99 = h.sortBuf[118]
		h.lastPcalc = now
	}
}

// FormatSummary formats the current HUD metrics for window title / console display.
func (h *MetricsHUD) FormatSummary(stats render.Stats, clk clock.Clock, latencyMs float64) string {
	fps := 0.0
	if stats.FrameMs > 0 {
		fps = 1000.0 / float64(stats.FrameMs)
	} else if h.p50 > 0 {
		fps = 1000.0 / h.p50
	}
	return fmt.Sprintf(
		"[F3 HUD | %.0f FPS | p50:%.2fms p95:%.2fms p99:%.2fms | Scale:%.0f%% (%s) | GPU(sdf:%.2f comp:%.2f bloom:%.2f fin:%.2fms) | Lat:%.1fms | %s]",
		fps,
		stats.P50Ms, stats.P95Ms, stats.P99Ms,
		stats.RenderScale*100.0, stats.QualityTier,
		stats.GPUms["sdf"], stats.GPUms["composite"], stats.GPUms["bloom"], stats.GPUms["finish"],
		latencyMs,
		clk.Section.String(),
	)
}
