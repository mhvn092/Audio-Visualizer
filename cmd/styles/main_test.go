package main

import (
	"path/filepath"
	"testing"
)

func TestStylesCheckAndSheet(t *testing.T) {
	dir := filepath.Join("..", "..", "styles", "families")
	if err := runStyles([]string{"check", "-dir", dir}); err != nil {
		t.Fatalf("styles check failed: %v", err)
	}
	out := filepath.Join(t.TempDir(), "families_sheet.png")
	if err := runStyles([]string{"sheet", "-dir", dir, "-out", out}); err != nil {
		t.Fatalf("styles sheet failed: %v", err)
	}
}
