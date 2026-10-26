package main

import (
	"encoding/csv"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"visualizer/internal/replay"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("Usage: analyze <track.wav>")
		os.Exit(1)
	}

	wavPath := os.Args[1]
	fmt.Printf("Analyzing %s...\n", wavPath)

	wav, err := replay.ReadWAVFile(wavPath)
	if err != nil {
		log.Fatalf("Error reading WAV: %v", err)
	}

	baseName := strings.TrimSuffix(wavPath, filepath.Ext(wavPath))
	frecPath := baseName + ".frec"
	csvPath := baseName + ".beats.csv"

	rec, err := replay.CreateRecorder(frecPath, wav.SampleRate)
	if err != nil {
		log.Fatalf("Error creating frec recorder: %v", err)
	}
	defer rec.Close()

	res, err := replay.AnalyzeTrack(wav, rec)
	if err != nil {
		log.Fatalf("Error during analysis: %v", err)
	}

	// Write CSV of beats
	csvFile, err := os.Create(csvPath)
	if err != nil {
		log.Fatalf("Error creating CSV: %v", err)
	}
	defer csvFile.Close()

	writer := csv.NewWriter(csvFile)
	defer writer.Flush()

	_ = writer.Write([]string{"timestamp_sec", "bpm", "beat_index", "bar", "beat_in_bar", "confidence"})
	for _, b := range res.Beats {
		_ = writer.Write([]string{
			fmt.Sprintf("%.4f", b.Timestamp.Seconds()),
			fmt.Sprintf("%.2f", b.BPM),
			fmt.Sprintf("%d", b.Beat),
			fmt.Sprintf("%d", b.Bar),
			fmt.Sprintf("%d", b.BeatInBar),
			fmt.Sprintf("%.3f", b.Confidence),
		})
	}

	fmt.Println("──────────────────────────────────────────")
	fmt.Printf("Audio Duration:   %.2fs\n", res.Duration.Seconds())
	fmt.Printf("Detected BPM:     %.2f\n", res.BPM)
	if res.LockTime >= 0 {
		fmt.Printf("Tempo Lock Time:  %.2fs\n", res.LockTime.Seconds())
	} else {
		fmt.Println("Tempo Lock Time:  Not locked")
	}
	fmt.Printf("Total Beats:      %d\n", res.TotalBeats)
	fmt.Printf("Recorded FREC:    %s\n", frecPath)
	fmt.Printf("Recorded CSV:     %s\n", csvPath)
	fmt.Println("──────────────────────────────────────────")
}
