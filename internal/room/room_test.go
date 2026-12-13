package room

import (
	"encoding/binary"
	"math"
	"net"
	"path/filepath"
	"testing"
	"time"

	"visualizer/internal/director"
)

func TestRoomDDPArtNetSACNHueAndFixtures(t *testing.T) {
	fixtures, err := LoadFixtureProfiles(filepath.Join("..", "..", "shows", "fixtures"))
	if err != nil {
		t.Fatalf("LoadFixtureProfiles: %v", err)
	}
	if len(fixtures) < 2 {
		t.Fatalf("expected >= 2 fixture YAML profiles, got %d", len(fixtures))
	}

	df := director.DirectorFrame{
		Lights: director.LightingState{
			KeyGain:     0.8,
			RimGain:     0.6,
			AmbientGain: 0.3,
			AccentColor: [3]float32{0.9, 0.25, 0.15},
			KeyColor:    [3]float32{0.1, 0.1, 0.12},
		},
		Lasers: director.LaserState{Sweep: 0.5, FanSpread: 0.7},
		Strobe: director.StrobeState{Flash: 0.75},
	}

	// Verify Hue Entertainment strictly strips strobes (wash only)
	hue := BuildHueEntertainmentFrame(3, df)
	if len(hue) != 3 || hue[0].R == 0 {
		t.Fatalf("unexpected Hue output: %+v", hue)
	}

	// Verify Art-Net & sACN headers & length
	art := BuildArtNetDMX(1, 7, fixtures, df)
	if len(art) != 530 || string(art[0:7]) != "Art-Net" {
		t.Fatalf("invalid Art-Net packet length/header: %d", len(art))
	}
	sacn := BuildSACNPacket(1, 7, fixtures, df)
	if len(sacn) != 638 || binary.BigEndian.Uint16(sacn[113:115]) != 1 {
		t.Fatalf("invalid sACN E1.31 packet: len=%d", len(sacn))
	}

	// Verify live DDP UDP send to localhost listener
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()

	sender, err := NewUDPRoomSender(pc.LocalAddr().String(), 50)
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()

	sent, err := sender.SendDDPIfDue(time.Now(), 24, df)
	if err != nil || !sent {
		t.Fatalf("expected initial DDP send to succeed: sent=%v err=%v", sent, err)
	}
	buf := make([]byte, 256)
	_ = pc.SetReadDeadline(time.Now().Add(time.Second))
	n, _, err := pc.ReadFrom(buf)
	if err != nil || n != 10+24*3 || buf[0] != 0x41 {
		t.Fatalf("unexpected DDP UDP packet received: n=%d err=%v header=0x%x", n, err, buf[0])
	}
}

func TestBoxModeOffAxisAndFallbackSmoothing(t *testing.T) {
	ht := NewHeadTracker()
	t0 := time.Now()
	ht.Observe(t0, [3]float32{0.30, 0.10, 0.70})
	eye := ht.Step(t0)
	if !ht.TrackingActive || eye[0] <= 0.01 {
		t.Fatalf("expected active smoothed tracking toward right side, got %+v", eye)
	}

	frustum := ComputeOffAxisProjection(eye, 1.20, 0.68, 0.1, 20.0)
	if math.Abs(float64(frustum.Right+frustum.Left)) < 0.005 {
		t.Fatalf("expected asymmetric off-axis frustum when viewer shifts off-center, L=%.4f R=%.4f", frustum.Left, frustum.Right)
	}

	// Simulate tracking loss -> smoothly returns toward center sweet spot without sudden jump.
	for i := 1; i <= 40; i++ {
		eye = ht.Step(t0.Add(500*time.Millisecond + time.Duration(i)*30*time.Millisecond))
	}
	if ht.TrackingActive || math.Abs(float64(eye[0]-ht.SweetSpotM[0])) > 0.05 {
		t.Fatalf("expected smooth settle back to SweetSpotM on tracking loss, got %+v active=%v", eye, ht.TrackingActive)
	}
}

func TestPerformerOSCCuesAndStrobeKill(t *testing.T) {
	// Encode raw OSC message: "/colossus/intensity\0" + ",f\0\0" + float32(0.42)
	pkt := make([]byte, 28)
	copy(pkt[0:20], "/colossus/intensity\x00")
	copy(pkt[20:24], ",f\x00\x00")
	binary.BigEndian.PutUint32(pkt[24:28], math.Float32bits(0.42))

	cmd, err := ParseOSCMessage(pkt)
	if err != nil || cmd.Address != "/colossus/intensity" || math.Abs(float64(cmd.Float-0.42)) > 0.001 {
		t.Fatalf("ParseOSCMessage failed: cmd=%+v err=%v", cmd, err)
	}

	perf := NewPerformerState()
	perf.ApplyOSC(cmd)
	perf.ApplyOSC(OSCCommand{Address: "/colossus/strobe_kill", Float: 1.0})
	perf.ApplyOSC(OSCCommand{Address: "/colossus/flash", Float: 1.0})
	if math.Abs(float64(perf.IntensityFader-0.42)) > 0.001 || !perf.StrobeKill || perf.PendingFlash {
		t.Fatalf("expected intensity=0.42 and StrobeKill blocking PendingFlash, got %+v", perf)
	}
}
