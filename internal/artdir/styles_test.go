package artdir

import (
	"path/filepath"
	"testing"
)

func TestLoadAndValidateAllStarterFamilies(t *testing.T) {
	lib, err := LoadStyleLibrary(filepath.Join("..", "..", "styles", "families"))
	if err != nil {
		t.Fatalf("LoadStyleLibrary failed: %v", err)
	}
	if len(lib.Ordered) != 13 {
		t.Fatalf("expected 13 starter families (12 + cover_native), got %d", len(lib.Ordered))
	}
	required := []string{
		"chrome_cathedral",
		"abyssal_bioluminescence",
		"brutal_sun",
		"glass_botanica",
		"rain_city_brutalism",
		"ink_and_smoke",
		"cosmic_architecture",
		"foundry",
		"arctic_silence",
		"liquid_gloss",
		"analog_memory",
		"ritual_geometry",
		"cover_native",
	}
	for _, id := range required {
		if _, ok := lib.Families[id]; !ok {
			t.Fatalf("missing required starter family %q", id)
		}
	}
}
