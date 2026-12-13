package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"visualizer/internal/listen"
)

func writeTestWAV(t *testing.T, path string, sec int) {
	t.Helper()
	sr := 44100
	n := sr * sec
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	dataBytes := uint32(n * 2)
	var hdr [44]byte
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], 36+dataBytes)
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16)
	binary.LittleEndian.PutUint16(hdr[20:22], 1)
	binary.LittleEndian.PutUint16(hdr[22:24], 1)
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(sr))
	binary.LittleEndian.PutUint32(hdr[28:32], uint32(sr*2))
	binary.LittleEndian.PutUint16(hdr[32:34], 2)
	binary.LittleEndian.PutUint16(hdr[34:36], 16)
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], dataBytes)
	if _, err := f.Write(hdr[:]); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, dataBytes)
	for i := 0; i < n; i++ {
		tm := float64(i) / float64(sr)
		phase := math.Mod(tm*2.0, 1.0)
		amp := 0.35 + 0.55*math.Exp(-phase*9.0)
		s := amp * math.Sin(2*math.Pi*110.0*tm)
		v := int16(math.Max(-1, math.Min(1, s)) * 28000)
		binary.LittleEndian.PutUint16(buf[i*2:i*2+2], uint16(v))
	}
	if _, err := f.Write(buf); err != nil {
		t.Fatal(err)
	}
}

func TestRunAnalyzeWritesProfileAndFREC(t *testing.T) {
	dir := t.TempDir()
	wavPath := filepath.Join(dir, "sample.wav")
	writeTestWAV(t, wavPath, 8)

	coverPath := filepath.Join("..", "..", "assets", "album_Sigur_R_s_g_tis_Byrjun.jpg")
	opts, err := parseArgs([]string{wavPath, "-cover", coverPath, "-sidecar", ""})
	if err != nil {
		t.Fatalf("parseArgs failed: %v", err)
	}

	sum, err := runAnalyze(context.Background(), opts)
	if err != nil {
		t.Fatalf("runAnalyze failed: %v", err)
	}
	if sum.SidecarUsed {
		t.Fatalf("expected offline run when sidecar=\"\"")
	}
	if sum.Profile == nil || sum.Profile.Cover == nil || len(sum.Profile.Sections) == 0 {
		t.Fatalf("expected populated TrackProfile with CoverProfile and Sections")
	}
	for _, p := range []string{sum.FRECPath, sum.CSVPath, sum.JSONPath} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected output file %s: %v", p, err)
		}
	}

	raw, err := os.ReadFile(sum.JSONPath)
	if err != nil {
		t.Fatal(err)
	}
	var decoded listen.TrackProfile
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal profile JSON: %v", err)
	}
	if decoded.Mood.Energy <= 0 || len(decoded.MoodCurve) != len(decoded.Sections) {
		t.Fatalf("unexpected decoded profile: mood=%+v sections=%d curve=%d",
			decoded.Mood, len(decoded.Sections), len(decoded.MoodCurve))
	}
}
