package frontier

import (
	"net"
	"testing"
	"time"

	"visualizer/internal/artdir"
	"visualizer/internal/director"
	"visualizer/internal/listen"
)

func TestStageLinkSwitchFallbackAndLiveUDP(t *testing.T) {
	// 1. Off by default -> zero impact on live frame
	off, err := NewStageLinkSender(false, "")
	if err != nil {
		t.Fatal(err)
	}
	if off.SendFrame(director.DirectorFrame{}) {
		t.Fatalf("expected disabled StageLinkSender to no-op")
	}

	// 2. Enabled -> non-blocking UDP delivery to loopback listener
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()

	on, err := NewStageLinkSender(true, pc.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer on.Close()

	if !on.SendFrame(director.DirectorFrame{FrameIndex: 77, Intensity: 4, Look: director.LookState{FamilyID: "chrome_cathedral"}}) {
		t.Fatalf("expected enabled StageLinkSender to send UDP frame")
	}
	buf := make([]byte, 512)
	_ = pc.SetReadDeadline(time.Now().Add(time.Second))
	n, _, err := pc.ReadFrom(buf)
	if err != nil || n == 0 {
		t.Fatalf("expected StageLink UDP packet received, n=%d err=%v", n, err)
	}
}

func TestLearnedTasteAndNewFamilyDiscovery(t *testing.T) {
	events := []artdir.FeedbackEvent{
		{FamilyID: "chrome_cathedral", Kind: artdir.FeedbackLoveWorld},
		{FamilyID: "chrome_cathedral", Kind: artdir.FeedbackLoveWorld},
		{FamilyID: "foundry", Kind: artdir.FeedbackWrongVibe},
	}
	mOff := TrainLearnedTaste(false, events)
	if mOff.ScoreBoost("chrome_cathedral") != 0 {
		t.Fatalf("expected disabled LearnedTaste fallback=0")
	}
	mOn := TrainLearnedTaste(true, events)
	if mOn.ScoreBoost("chrome_cathedral") <= 0 || mOn.ScoreBoost("foundry") >= 0 {
		t.Fatalf("unexpected learned taste weights: %+v", mOn.FamilyWeights)
	}

	lowTracks := []*listen.TrackProfile{
		{Title: "Outlier 1", Mood: listen.MoodVector{Valence: 0.72, Energy: 0.78, Warmth: 0.65, GenreProbs: map[string]float32{"breakbeat": 1}}},
		{Title: "Outlier 2", Mood: listen.MoodVector{Valence: 0.68, Energy: 0.82, Warmth: 0.62, GenreProbs: map[string]float32{"breakbeat": 1}}},
	}
	props, err := DiscoverNewFamilies(true, lowTracks, []float32{0.35, 0.40}, 0.55)
	if err != nil || len(props) != 1 {
		t.Fatalf("expected 1 schema-valid discovered family proposal, props=%d err=%v", len(props), err)
	}

	args, err := ExportMusicVideo4KArgs(true, "rgb.mkv", "track.flac", "out.mp4")
	if err != nil || len(args) < 8 {
		t.Fatalf("expected valid 4K music video ffmpeg args, err=%v", err)
	}
}
