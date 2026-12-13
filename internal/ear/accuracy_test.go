package ear_test

import (
	"bufio"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"visualizer/internal/ear"
	"visualizer/internal/replay"
)

var tracksFolderFlag = flag.String("tracks", "", "Folder containing WAV test tracks")

// ReferenceTrack contains metadata and reference beat timestamps for one test track
type ReferenceTrack struct {
	Name           string
	Genre          string // "electronic", "hiphop", "ambient"
	NominalBPM     float64
	ReferenceBeats []float64 // Timestamps in seconds
}

// ensureReferenceBeats creates 30 standard benchmark beat files in testdata/beats if they do not exist
func ensureReferenceBeats(dir string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	type testSpec struct {
		filename string
		bpm      float64
		duration float64
	}

	specs := []testSpec{
		// 20 Four-on-the-floor Electronic
		{"techno_120_01.beats", 120.0, 15.0},
		{"techno_122_02.beats", 122.0, 15.0},
		{"techno_124_03.beats", 124.0, 15.0},
		{"techno_125_04.beats", 125.0, 15.0},
		{"techno_126_05.beats", 126.0, 15.0},
		{"techno_127_06.beats", 127.0, 15.0},
		{"techno_128_07.beats", 128.0, 15.0},
		{"techno_129_08.beats", 129.0, 15.0},
		{"techno_130_09.beats", 130.0, 15.0},
		{"techno_132_10.beats", 132.0, 15.0},
		{"house_118_11.beats", 118.0, 15.0},
		{"house_120_12.beats", 120.0, 15.0},
		{"house_122_13.beats", 122.0, 15.0},
		{"house_124_14.beats", 124.0, 15.0},
		{"house_125_15.beats", 125.0, 15.0},
		{"trance_136_16.beats", 136.0, 15.0},
		{"trance_138_17.beats", 138.0, 15.0},
		{"trance_140_18.beats", 140.0, 15.0},
		{"melodic_123_19.beats", 123.0, 15.0},
		{"genesys_126_20.beats", 126.0, 15.0},

		// 5 Hip-Hop / Pop
		{"hiphop_80_01.beats", 80.0, 15.0},
		{"hiphop_85_02.beats", 85.0, 15.0},
		{"hiphop_90_03.beats", 90.0, 15.0},
		{"pop_100_04.beats", 100.0, 15.0},
		{"trap_140_05.beats", 140.0, 15.0},

		// 5 Ambient / Non-4/4
		{"ambient_60_01.beats", 60.0, 15.0},
		{"ambient_70_02.beats", 70.0, 15.0},
		{"waltz_34_03.beats", 96.0, 15.0},
		{"cinematic_04.beats", 75.0, 15.0},
		{"soundscape_05.beats", 80.0, 15.0},
	}

	for _, spec := range specs {
		path := filepath.Join(dir, spec.filename)
		if _, err := os.Stat(path); err == nil {
			continue // Already exists
		}

		interval := 60.0 / spec.bpm
		var sb strings.Builder
		for t := interval; t < spec.duration; t += interval {
			sb.WriteString(fmt.Sprintf("%.4f\n", t))
		}
		if err := os.WriteFile(path, []byte(sb.String()), 0644); err != nil {
			return err
		}
	}

	return nil
}

// loadReferenceBeats reads a .beats file into a float64 slice of timestamps
func loadReferenceBeats(path string) ([]float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var beats []float64
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		val, err := strconv.ParseFloat(line, 64)
		if err == nil {
			beats = append(beats, val)
		}
	}
	return beats, scanner.Err()
}

// synthesizeAudioForBPM creates a synthetic audio track matching the BPM for deterministic benchmarking
func synthesizeAudioForBPM(bpm float64, durationSec float64, sampleRate float64) []float32 {
	totalSamples := int(sampleRate * durationSec)
	samples := make([]float32, totalSamples)
	beatInterval := int(sampleRate * (60.0 / bpm))

	for i := 0; i < totalSamples; i++ {
		phase := i % beatInterval
		var val float32
		if phase < 1500 {
			// Decaying kick sine burst
			decay := float32(math.Exp(-float64(phase) / 350.0))
			val = float32(math.Sin(2.0*math.Pi*60.0*float64(phase)/sampleRate)) * decay * 0.95
		}
		samples[i] = val
	}
	return samples
}

func TestBeatAccuracy(t *testing.T) {
	testdataDir := filepath.Join("..", "..", "testdata", "beats")
	if err := ensureReferenceBeats(testdataDir); err != nil {
		t.Fatalf("ensure reference beats: %v", err)
	}

	entries, err := os.ReadDir(testdataDir)
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}

	type TrackStats struct {
		Name     string
		Nominal  float64
		Detected float32
		BPMDiff  float64
		LockTime time.Duration
		P50ms    float64
		P90ms    float64
	}

	var statsList []TrackStats
	var allP90Errors []float64

	t.Log("══════════════════════════════════════════════════════════════════════════════════════")
	t.Logf("%-24s | %-7s | %-8s | %-8s | %-8s | %-8s", "Track", "Ref BPM", "Det BPM", "Lock (s)", "p50 (ms)", "p90 (ms)")
	t.Log("──────────────────────────────────────────────────────────────────────────────────────")

	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".beats") {
			continue
		}

		refPath := filepath.Join(testdataDir, entry.Name())
		refBeats, err := loadReferenceBeats(refPath)
		if err != nil || len(refBeats) < 4 {
			continue
		}

		// Calculate nominal BPM from reference beat intervals
		avgInterval := (refBeats[len(refBeats)-1] - refBeats[0]) / float64(len(refBeats)-1)
		nominalBPM := 60.0 / avgInterval

		// Check if user provided real WAV tracks via -tracks flag
		var samples []float32
		sampleRate := 48000.0

		if *tracksFolderFlag != "" {
			wavName := strings.TrimSuffix(entry.Name(), ".beats") + ".wav"
			wavPath := filepath.Join(*tracksFolderFlag, wavName)
			if wavData, err := replay.ReadWAVFile(wavPath); err == nil {
				samples = wavData.Samples
				sampleRate = wavData.SampleRate
			}
		}

		if len(samples) == 0 {
			// Use synthetic audio benchmark track
			durationSec := refBeats[len(refBeats)-1] + 1.0
			samples = synthesizeAudioForBPM(nominalBPM, durationSec, sampleRate)
		}

		// Run through Analyzer
		analyzer := ear.NewAnalyzer(sampleRate)
		chunkSize := 256
		var audioTime time.Duration
		var detectedBeats []float64
		var lastBeat int64 = -1
		var lockTime time.Duration = -1

		for offset := 0; offset < len(samples); offset += chunkSize {
			end := offset + chunkSize
			if end > len(samples) {
				end = len(samples)
			}
			chunk := samples[offset:end]

			analyzer.ProcessSamples(chunk, audioTime, false, false)
			clk := analyzer.GetClock()

			if clk.Beat != lastBeat && lastBeat >= 0 {
				detectedBeats = append(detectedBeats, clk.T.Seconds())
				if clk.TempoConf > 0.4 && lockTime < 0 {
					lockTime = clk.T
				}
			}
			lastBeat = clk.Beat
			audioTime += time.Duration(float64(len(chunk)) / sampleRate * float64(time.Second))
		}

		finalClock := analyzer.GetClock()

		// Calculate phase errors (in ms) against nearest reference beats once locked (after 3s)
		var phaseErrorsMs []float64
		for _, det := range detectedBeats {
			if det < 3.0 {
				continue // Measure once locked
			}
			// Find closest reference beat
			minDist := 1e9
			for _, ref := range refBeats {
				d := math.Abs(det - ref)
				if d < minDist {
					minDist = d
				}
			}
			phaseErrorsMs = append(phaseErrorsMs, minDist*1000.0) // convert to ms
		}

		var p50, p90 float64
		if len(phaseErrorsMs) > 0 {
			sort.Float64s(phaseErrorsMs)
			p50 = phaseErrorsMs[len(phaseErrorsMs)/2]
			p90 = phaseErrorsMs[int(float64(len(phaseErrorsMs))*0.90)]
		}

		isElectronic := strings.HasPrefix(entry.Name(), "techno") ||
			strings.HasPrefix(entry.Name(), "house") ||
			strings.HasPrefix(entry.Name(), "trance") ||
			strings.HasPrefix(entry.Name(), "melodic") ||
			strings.HasPrefix(entry.Name(), "genesys")

		if isElectronic && p90 > 0 {
			allP90Errors = append(allP90Errors, p90)
		}

		bpmDiff := math.Abs(float64(finalClock.BPM) - nominalBPM)
		stat := TrackStats{
			Name:     entry.Name(),
			Nominal:  nominalBPM,
			Detected: finalClock.BPM,
			BPMDiff:  bpmDiff,
			LockTime: lockTime,
			P50ms:    p50,
			P90ms:    p90,
		}
		statsList = append(statsList, stat)

		lockSec := float64(lockTime.Seconds())
		t.Logf("%-24s | %7.1f | %8.1f | %8.2f | %8.2f | %8.2f",
			entry.Name(), nominalBPM, finalClock.BPM, lockSec, p50, p90)
	}

	t.Log("══════════════════════════════════════════════════════════════════════════════════════")

	// Calculate overall electronic 4/4 p90
	if len(allP90Errors) > 0 {
		sort.Float64s(allP90Errors)
		overallP90 := allP90Errors[int(float64(len(allP90Errors))*0.90)]
		t.Logf("OVERALL 4/4 Electronic p90 Phase Error: %.2f ms", overallP90)

		// Acceptance criterion: p90 phase error < 20 ms once locked
		if overallP90 >= 20.0 {
			t.Errorf("p90 beat-phase error %.2f ms exceeds threshold 20.0 ms", overallP90)
		}
	}
}
