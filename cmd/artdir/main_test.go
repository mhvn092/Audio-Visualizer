package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestArtDirEval30Tracks(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "eval")
	st, err := runEval(filepath.Join("..", "..", "styles", "families"), "", outDir, false)
	if err != nil {
		t.Fatalf("runEval failed: %v", err)
	}
	if st.TrackCount != 30 {
		t.Fatalf("expected 30 tracks, got %d", st.TrackCount)
	}
	if st.UniqueFamilies < 8 {
		t.Fatalf("expected >= 8 families, got %d", st.UniqueFamilies)
	}
	if st.UniqueHashes != 30 {
		t.Fatalf("expected 30 unique WorldDNA hashes, got %d", st.UniqueHashes)
	}
	if st.ConsecRepeats != 0 {
		t.Fatalf("expected 0 consecutive repeats, got %d", st.ConsecRepeats)
	}
	for _, p := range []string{st.CSVPath, st.ContactSheetPath} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("missing output %s: %v", p, err)
		}
	}
}
