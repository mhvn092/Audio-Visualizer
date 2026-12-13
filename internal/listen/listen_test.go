package listen

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"visualizer/internal/clock"
	vctx "visualizer/internal/context"
	"visualizer/internal/source"
)

func TestMoodFusionClampingAndSpearman(t *testing.T) {
	cover := &vctx.CoverProfile{
		Palette:     [6]vctx.OKLab{{L: 0.75, A: 0.14, B: 0.10, Area: 0.5}},
		AccentIndex: 0,
		MeanLuma:    0.75,
		Contrast:    0.55,
		Warmth:      0.35,
	}

	euphoric := FuseMood(AudioMoodInput{
		BPM:            128,
		Loudness:       0.78,
		Centroid:       0.72,
		DynamicRange:   0.50,
		BassRatio:      0.62,
		Percussiveness: 0.80,
		ModeMajorProb:  0.85,
	}, cover, []string{"tropical house", "edm"}, DefaultFusionWeights())

	brooding := FuseMood(AudioMoodInput{
		BPM:            72,
		Loudness:       0.25,
		Centroid:       0.22,
		DynamicRange:   0.65,
		BassRatio:      0.40,
		Percussiveness: 0.18,
		ModeMajorProb:  0.15,
	}, nil, []string{"dark", "ambient"}, DefaultFusionWeights())

	if euphoric.Valence <= brooding.Valence || euphoric.Energy <= brooding.Energy || euphoric.Euphoria <= brooding.Euphoria {
		t.Fatalf("expected tropical house > dark ambient on valence/energy/euphoria: %+v vs %+v", euphoric, brooding)
	}
	for _, v := range []float32{euphoric.Valence, euphoric.Energy, euphoric.Tension, euphoric.Warmth, euphoric.Intimacy, euphoric.Euphoria, euphoric.Scale} {
		if v < 0 || v > 1 {
			t.Fatalf("mood axis out of [0..1]: %f", v)
		}
	}

	rho := SpearmanCorrelation([]float64{1, 2, 3, 4, 5}, []float64{10, 20, 30, 40, 50})
	if math.Abs(rho-1.0) > 1e-6 {
		t.Fatalf("expected Spearman rho=1.0, got %f", rho)
	}
}

func TestSongMemoryRecordAndSub10msReplayAlignment(t *testing.T) {
	rec := NewLiveMemoryRecorder("artist|song|180", "Song", "Artist", "Album", nil, []string{"electronic"})
	hop := rec.HopSec
	totalSec := 20.0
	nFrames := int(totalSec / hop)
	for i := 0; i < nFrames; i++ {
		tSec := float64(i) * hop
		// Unique non-periodic impulse sequence modulated by golden-ratio spacing so correlation peak is unambiguous.
		pulse := float32(0)
		for k := 1; k <= 16; k++ {
			tPeak := float64(k) * 1.137
			if math.Abs(tSec-tPeak) < 0.035 {
				pulse = float32(0.5 + 0.5*math.Sin(float64(k)*2.1))
			}
		}
		secKind := clock.SectionIntro
		if tSec > 8.0 {
			secKind = clock.SectionDrop
		}
		rec.ObserveFrame(time.Duration(tSec*float64(time.Second)), clock.Features{
			Onset:    pulse,
			Loudness: 0.35 + pulse*0.45,
		}, clock.Clock{
			BPM:     120,
			Beat:    int64(tSec * 2),
			Section: secKind,
		})
	}
	prof := rec.Finalize()
	if prof.Source != SourceStreamedWithMemory || len(prof.Sections) < 2 {
		t.Fatalf("unexpected finalized memory profile: source=%v sections=%d", prof.Source, len(prof.Sections))
	}

	// Simulate replay fragment starting at true track time 7.434s while coarse GSMTC says 6.800s (+634ms drift).
	trueStartSec := 7.434
	startIdx := int(math.Round(trueStartSec / prof.OnsetHopSec))
	fragLen := int(math.Round(4.0 / prof.OnsetHopSec))
	frag := make([]float32, fragLen)
	copy(frag, prof.OnsetEnvelope[startIdx:startIdx+fragLen])

	aligned, conf := AlignReplay(frag, prof.OnsetEnvelope, prof.OnsetHopSec, time.Duration(6.800*float64(time.Second)))
	errMs := math.Abs(aligned.Seconds()-trueStartSec) * 1000.0
	if conf < 0.8 || errMs > 10.0 {
		t.Fatalf("expected <10ms alignment with high confidence, got err=%.2fms conf=%.3f", errMs, conf)
	}
}

func TestOfflineWAVBuildProfileAndStoreRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	wavPath := filepath.Join(tmp, "kick_loop.wav")
	writeSynthKickWAV(t, wavPath, 44100, 6.0, 120.0)

	meta, _, err := source.ParseAudioTags(wavPath)
	if err != nil {
		t.Fatalf("ParseAudioTags: %v", err)
	}
	prof, err := BuildProfile(context.Background(), meta, nil, nil)
	if err != nil {
		t.Fatalf("BuildProfile offline: %v", err)
	}
	if prof.Source != SourceKnownAudio || len(prof.Sections) == 0 || len(prof.MoodCurve) != len(prof.Sections) {
		t.Fatalf("unexpected offline TrackProfile: %+v", prof)
	}

	store, err := NewProfileStore(filepath.Join(tmp, "vault"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(prof); err != nil {
		t.Fatal(err)
	}
	got, ok := store.Get(prof.TrackKey)
	if !ok || got.TrackKey != prof.TrackKey || len(got.OnsetEnvelope) == 0 {
		t.Fatalf("ProfileStore round-trip mismatch: ok=%v got=%+v", ok, got)
	}
}

func TestSidecarHTTPClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/analyze":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(SidecarResponse{
				BPM:         126.0,
				Beats:       []float64{0.47, 0.95, 1.42},
				Downbeats:   []float64{0.47},
				DurationSec: 180.0,
				Key:         "A",
				Mode:        "minor",
				Sections:    []SidecarSection{{StartSec: 0, EndSec: 30, Kind: "intro", Energy: 0.35}},
				Moments:     []SidecarMoment{{AtSec: 30, Kind: "drop", Strength: 0.9}},
				Stems:       &StemEnvelopes{SampleRateHz: 0.5, Drums: []float32{0.8}, Bass: []float32{0.7}},
			})
		}
	}))
	defer srv.Close()

	cli := NewSidecarClient(srv.URL)
	if !cli.Healthy(context.Background()) {
		t.Fatal("expected Healthy() true")
	}
	prof, err := BuildProfile(context.Background(), source.TrackRef{
		TrackKey: "test|song|180",
		FilePath: "song.wav",
		Title:    "Song",
		Artist:   "Test",
	}, nil, cli)
	if err != nil {
		t.Fatalf("BuildProfile with mock sidecar: %v", err)
	}
	if prof.BPM != 126.0 || prof.Mood.Key != "A" || prof.Stems == nil || len(prof.Moments) != 1 {
		t.Fatalf("unexpected sidecar profile: %+v", prof)
	}
}

func writeSynthKickWAV(t *testing.T, path string, sr int, durSec, bpm float64) {
	t.Helper()
	n := int(float64(sr) * durSec)
	pcm := make([]byte, 44+n*2)
	copy(pcm[0:4], "RIFF")
	binary.LittleEndian.PutUint32(pcm[4:8], uint32(36+n*2))
	copy(pcm[8:12], "WAVE")
	copy(pcm[12:16], "fmt ")
	binary.LittleEndian.PutUint32(pcm[16:20], 16)
	binary.LittleEndian.PutUint16(pcm[20:22], 1)
	binary.LittleEndian.PutUint16(pcm[22:24], 1)
	binary.LittleEndian.PutUint32(pcm[24:28], uint32(sr))
	binary.LittleEndian.PutUint32(pcm[28:32], uint32(sr*2))
	binary.LittleEndian.PutUint16(pcm[32:34], 2)
	binary.LittleEndian.PutUint16(pcm[34:36], 16)
	copy(pcm[36:40], "data")
	binary.LittleEndian.PutUint32(pcm[40:44], uint32(n*2))

	beatPeriod := 60.0 / bpm
	for i := 0; i < n; i++ {
		tSec := float64(i) / float64(sr)
		inBeat := math.Mod(tSec, beatPeriod)
		env := math.Exp(-inBeat * 14.0)
		amp := env * math.Sin(2*math.Pi*(55.0+90.0*math.Exp(-inBeat*24.0))*inBeat) * 0.75
		val := int16(amp * 32000)
		binary.LittleEndian.PutUint16(pcm[44+i*2:44+i*2+2], uint16(val))
	}
	if err := os.WriteFile(path, pcm, 0o644); err != nil {
		t.Fatal(err)
	}
}
