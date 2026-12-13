package replay

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// generateTestWAV creates a valid in-memory PCM 16-bit 48kHz WAV with kick pulses at a specified BPM.
func generateTestWAV(bpm float64, durationSec float64) []byte {
	sampleRate := 48000
	totalSamples := int(float64(sampleRate) * durationSec)
	beatInterval := int(float64(sampleRate) * (60.0 / bpm))

	buf := new(bytes.Buffer)

	// RIFF Header
	dataSize := totalSamples * 2
	riffSize := 36 + dataSize
	buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(riffSize))
	buf.WriteString("WAVE")

	// fmt chunk
	buf.WriteString("fmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16)) // Subchunk1Size
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))  // AudioFormat (PCM)
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))  // NumChannels (1 mono)
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate*2)) // ByteRate
	_ = binary.Write(buf, binary.LittleEndian, uint16(2))            // BlockAlign
	_ = binary.Write(buf, binary.LittleEndian, uint16(16))           // BitsPerSample

	// data chunk
	buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, uint32(dataSize))

	for i := 0; i < totalSamples; i++ {
		phase := i % beatInterval
		var val float64
		// Decaying kick sine burst for 2000 samples (~40 ms)
		if phase < 2000 {
			decay := math.Exp(-float64(phase) / 400.0)
			val = math.Sin(2.0*math.Pi*60.0*float64(phase)/float64(sampleRate)) * decay * 0.9
		}
		s := int16(val * 32767.0)
		_ = binary.Write(buf, binary.LittleEndian, s)
	}

	return buf.Bytes()
}

func TestWAVAndFREC_Determinism(t *testing.T) {
	tempDir := t.TempDir()
	wavBytes := generateTestWAV(125.0, 5.0)

	wavPath := filepath.Join(tempDir, "test.wav")
	if err := os.WriteFile(wavPath, wavBytes, 0644); err != nil {
		t.Fatalf("write wav: %v", err)
	}

	wav1, err := ReadWAVFile(wavPath)
	if err != nil {
		t.Fatalf("read wav: %v", err)
	}

	// 1. First Run -> frec1
	frecPath1 := filepath.Join(tempDir, "run1.frec")
	rec1, err := CreateRecorder(frecPath1, wav1.SampleRate)
	if err != nil {
		t.Fatalf("create recorder 1: %v", err)
	}
	res1, err := AnalyzeTrack(wav1, rec1)
	if err != nil {
		t.Fatalf("analyze 1: %v", err)
	}
	_ = rec1.Close()

	// 2. Second Run -> frec2
	wav2, _ := ReadWAVFile(wavPath)
	frecPath2 := filepath.Join(tempDir, "run2.frec")
	rec2, err := CreateRecorder(frecPath2, wav2.SampleRate)
	if err != nil {
		t.Fatalf("create recorder 2: %v", err)
	}
	res2, err := AnalyzeTrack(wav2, rec2)
	if err != nil {
		t.Fatalf("analyze 2: %v", err)
	}
	_ = rec2.Close()

	t.Logf("Run 1 BPM: %.2f, Total beats: %d", res1.BPM, res1.TotalBeats)
	t.Logf("Run 2 BPM: %.2f, Total beats: %d", res2.BPM, res2.TotalBeats)

	if res1.BPM != res2.BPM || res1.TotalBeats != res2.TotalBeats {
		t.Errorf("Results mismatch: run1 != run2")
	}

	// Compare byte-for-byte
	bytes1, err := os.ReadFile(frecPath1)
	if err != nil {
		t.Fatalf("read frec1: %v", err)
	}
	bytes2, err := os.ReadFile(frecPath2)
	if err != nil {
		t.Fatalf("read frec2: %v", err)
	}

	if len(bytes1) != len(bytes2) {
		t.Fatalf("frec size mismatch: %d != %d", len(bytes1), len(bytes2))
	}

	if !bytes.Equal(bytes1, bytes2) {
		t.Errorf("FREC files are not bit-for-bit identical (non-deterministic)")
	} else {
		t.Logf("Verified: .frec output is 100%% deterministic across multiple runs (%d bytes)", len(bytes1))
	}

	// 3. Read back FREC
	records, sr, err := ReadFREC(frecPath1)
	if err != nil {
		t.Fatalf("read frec records: %v", err)
	}
	if sr != wav1.SampleRate {
		t.Errorf("expected sampleRate %.0f, got %.0f", wav1.SampleRate, sr)
	}
	if len(records) == 0 {
		t.Errorf("expected > 0 records in frec")
	}
	t.Logf("Successfully read back %d frames from .frec", len(records))
}
