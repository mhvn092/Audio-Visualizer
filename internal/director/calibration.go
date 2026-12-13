package director

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// LatencyConfig stores per-output latency measurements persisted in config.json (Task 6).
type LatencyConfig struct {
	AudioOutputLatencyMs float64            `json:"audio_output_latency_ms"`
	DisplayLatencyMs     float64            `json:"display_latency_ms"`
	BackendOffsetsMs     map[string]float64 `json:"backend_offsets_ms,omitempty"`
}

// NetLeadDuration returns how far ahead visual triggers should read the clock so audio & photons land together.
// Positive means visual rendering lags audio and must look ahead.
func (c LatencyConfig) NetLeadDuration(backend string) time.Duration {
	extra := 0.0
	if c.BackendOffsetsMs != nil {
		extra = c.BackendOffsetsMs[backend]
	}
	netMs := c.DisplayLatencyMs - c.AudioOutputLatencyMs + extra
	return time.Duration(netMs * float64(time.Millisecond))
}

// LoadLatencyConfig reads config.json cleanly (returning defaults if absent).
func LoadLatencyConfig(path string) (LatencyConfig, error) {
	cfg := LatencyConfig{
		AudioOutputLatencyMs: 12.0,
		DisplayLatencyMs:     16.0,
		BackendOffsetsMs:     map[string]float64{"stage": 0.0, "room": 18.0},
	}
	if path == "" {
		return cfg, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, err
	}
	if cfg.BackendOffsetsMs == nil {
		cfg.BackendOffsetsMs = make(map[string]float64)
	}
	return cfg, nil
}

// SaveLatencyConfig atomically writes LatencyConfig to path (`config.json`).
func SaveLatencyConfig(path string, cfg LatencyConfig) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// CalibrationPulse represents one simultaneous click+flash check step for latency alignment.
type CalibrationPulse struct {
	Active    bool
	BeatIndex int64
	ClickAt   time.Duration
	FlashAt   time.Duration
}

// LatencyCalibrator generates periodic click+flash calibration pulses and updates LatencyConfig
// from user slider adjustment or microphone measurement.
type LatencyCalibrator struct {
	Interval time.Duration
	nextAt   time.Duration
	pulseIdx int64
}

// NewLatencyCalibrator initializes a 1 Hz click+flash calibration generator.
func NewLatencyCalibrator(interval time.Duration) *LatencyCalibrator {
	if interval <= 0 {
		interval = time.Second
	}
	return &LatencyCalibrator{Interval: interval}
}

// Step evaluates whether a synchronized click+flash probe should trigger at elapsed `now`.
func (lc *LatencyCalibrator) Step(now time.Duration) CalibrationPulse {
	if now < lc.nextAt {
		return CalibrationPulse{}
	}
	lc.pulseIdx++
	lc.nextAt = now + lc.Interval
	return CalibrationPulse{
		Active:    true,
		BeatIndex: lc.pulseIdx,
		ClickAt:   now,
		FlashAt:   now,
	}
}

// MeasureResidualOffsetMs calculates the residual visual-minus-audio arrival error (ms)
// after compensation. Target after calibration is |residual| < 10 ms.
func MeasureResidualOffsetMs(cfg LatencyConfig, backend string, physicalDisplayMs, physicalAudioMs float64) float64 {
	// Effective visual timestamp = clock + NetLead -> arrival = clock - NetLead + physicalDisplay
	leadMs := float64(cfg.NetLeadDuration(backend)) / float64(time.Millisecond)
	return (physicalDisplayMs - physicalAudioMs) - leadMs
}
