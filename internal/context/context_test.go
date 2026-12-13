package context

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestOKLabRoundTrip(t *testing.T) {
	samples := [][3]float32{
		{0, 0, 0},
		{1, 1, 1},
		{1, 0.2, 0.05},
		{0.15, 0.72, 0.96},
		{0.55, 0.52, 0.48},
	}
	for _, s := range samples {
		lab := SRGBToOKLab(s[0], s[1], s[2])
		r, g, b := lab.ToSRGB()
		if math.Abs(float64(r-s[0])) > 1e-4 || math.Abs(float64(g-s[1])) > 1e-4 || math.Abs(float64(b-s[2])) > 1e-4 {
			t.Fatalf("OKLab round-trip mismatch for %v: got (%f,%f,%f)", s, r, g, b)
		}
	}
}

func TestExtractOKLabPaletteAndAccent(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if x < 48 {
				img.SetRGBA(x, y, color.RGBA{12, 14, 18, 255}) // 75% dark charcoal
			} else {
				img.SetRGBA(x, y, color.RGBA{250, 70, 30, 255}) // 25% vibrant orange accent
			}
		}
	}
	st := ExtractOKLabPalette(img)
	if st.Palette[0].Area < 0.65 {
		t.Fatalf("expected dominant dark area >= 0.65, got %.2f", st.Palette[0].Area)
	}
	accent := st.Palette[st.AccentIdx]
	if accent.Chroma() < 0.15 {
		t.Fatalf("expected chromatic accent cluster >= 0.15 chroma, got %.3f", accent.Chroma())
	}
}

func TestAnalyzeRealCoversInAssets(t *testing.T) {
	assetsDir := filepath.Join("..", "..", "assets")
	matches, err := filepath.Glob(filepath.Join(assetsDir, "album_*.jpg"))
	if err != nil || len(matches) == 0 {
		t.Skip("no album cover assets present")
	}

	r := NewCoverResolver(assetsDir, false)
	for _, p := range matches {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		img, _, src, err := r.ResolveImage(context.Background(), raw, "", "", "", "", "")
		if err != nil {
			t.Fatalf("ResolveImage %s: %v", p, err)
		}
		cp := AnalyzeCover(context.Background(), img, raw, src, filepath.Base(p), "Artist")
		if len(cp.Embedding) != 22 || len(cp.WorldSeeds) < 3 || cp.Setting == "" {
			t.Fatalf("incomplete CoverProfile for %s: %+v", p, cp)
		}
		b, err := json.Marshal(cp)
		if err != nil {
			t.Fatal(err)
		}
		var back CoverProfile
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatal(err)
		}
		if back.AccentIndex != cp.AccentIndex || back.Resolution != cp.Resolution {
			t.Fatalf("CoverProfile JSON round-trip mismatch")
		}
	}
}

func TestNormalizeKeysAndTags(t *testing.T) {
	k1 := NormalizeTrackKey("Kygo", "Chasing Paradise (Official Video)", 190)
	k2 := NormalizeTrackKey("kygo", "Chasing Paradise", 190)
	if k1 != k2 || k1 != "kygo|chasing paradise|190" {
		t.Fatalf("unexpected keys: %q vs %q", k1, k2)
	}
	tags := NormalizeTags([]string{"Melodic Techno", "melodic techno", "  Deep House ", ""})
	if len(tags) != 2 || tags[0] != "melodic techno" || tags[1] != "deep house" {
		t.Fatalf("unexpected normalized tags: %v", tags)
	}
}
