package show

import (
	"net"
	"path/filepath"
	"testing"
	"time"

	"visualizer/internal/clock"
	"visualizer/internal/ear"
	"visualizer/internal/render"
)

func TestShowEngineEndToEndPipelineAndHotkeys(t *testing.T) {
	tmp := t.TempDir()

	// Ephemeral UDP listener for WLED DDP & StageLink output checks
	ddpConn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ddpConn.Close()

	cfg := DefaultConfig()
	cfg.StylesDir = filepath.Join("..", "..", "styles", "families")
	cfg.VaultDir = filepath.Join(tmp, "vault")
	cfg.ConfigJSON = filepath.Join(tmp, "config.json")
	cfg.FeedbackJSON = filepath.Join(tmp, "feedback.json")
	cfg.ProfilesDir = filepath.Join(tmp, "profiles")
	cfg.AssetsDir = filepath.Join("..", "..", "assets")
	cfg.DDPAddr = ddpConn.LocalAddr().String()
	cfg.SidecarURL = "" // deterministic offline run
	cfg.BoxMode = false

	eng, err := NewEngine(cfg)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	// Notify real cover-matched track -> background worker builds CoverProfile, TrackProfile, ShowScript, Vault entry
	eng.NotifyTrackMetadata(ear.TrackMetadata{
		Artist:    "Sigur Ros",
		Title:     "Agaetis Byrjun",
		Album:     "Agaetis Byrjun",
		FullTrack: "Sigur Ros - Agaetis Byrjun",
	}, "")

	// Wait briefly (non-blocking) for async worker to publish active ShowScript
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		eng.mu.RLock()
		ready := eng.activeScript != nil
		eng.mu.RUnlock()
		if ready {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	eng.mu.RLock()
	if eng.activeScript == nil {
		eng.mu.RUnlock()
		t.Fatalf("expected active ShowScript built asynchronously")
	}
	fam := eng.activeFamily
	eng.mu.RUnlock()
	if fam == "" {
		t.Fatalf("expected chosen family ID")
	}

	// Step live frame with BoxMode toggle + StrobeKill hotkey + check DDP UDP transmit
	clk := clock.Clock{T: 5 * time.Second, BPM: 120, Beat: 10, Section: clock.SectionDrop, TempoConf: 0.9}
	feat := clock.Features{Kick: 0.85, Hat: 0.6, Bass: 0.7}
	rf := eng.Step(clk, feat, render.InputEvents{ToggleBoxMode: true, LoveWorld: true}, 1.0/60.0)
	if !rf.OffAxisEnabled || rf.OffAxisProj[0] == 0 {
		t.Fatalf("expected BoxMode OffAxisProj active on render.Frame, got %+v", rf.OffAxisProj)
	}
	if rf.LookOverride == "" || rf.CameraShot == "" {
		t.Fatalf("expected Procedural Stage mapping fields populated, got look=%q shot=%q", rf.LookOverride, rf.CameraShot)
	}

	// Verify DDP packet received over UDP
	buf := make([]byte, 256)
	_ = ddpConn.SetReadDeadline(time.Now().Add(time.Second))
	if n, _, rerr := ddpConn.ReadFrom(buf); rerr != nil || n == 0 || buf[0] != 0x41 {
		t.Fatalf("expected live DDP packet from ShowEngine, n=%d err=%v", n, rerr)
	}

	if hudStr := eng.HUDStatus(); hudStr == "" {
		t.Fatalf("expected non-empty HUD status string")
	}
}
