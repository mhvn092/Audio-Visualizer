package artdir

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ValueKey enumerates the allowed luminance distributions per art-direction.md §1.
type ValueKey string

const (
	ValueKeyLow       ValueKey = "low"
	ValueKeyHigh      ValueKey = "high"
	ValueKeyMist      ValueKey = "mist"
	ValueKeyFromCover ValueKey = "from_cover"
)

// FamilyPalette defines neutrals, cover-derived accent rules, and hue bounds for a family.
type FamilyPalette struct {
	Neutrals          []string `yaml:"neutrals" json:"neutrals"`
	NeutralHexes      []string `yaml:"neutral_hexes" json:"neutral_hexes"`
	AccentFromCover   bool     `yaml:"accent_from_cover" json:"accent_from_cover"`
	AccentHueRangeDeg [2]int   `yaml:"accent_hue_range_deg" json:"accent_hue_range_deg"`
	DefaultAccent     string   `yaml:"default_accent" json:"default_accent"`
}

// FamilyLights configures lighting roles for a style family.
type FamilyLights struct {
	Key        string `yaml:"key" json:"key"`
	Rim        string `yaml:"rim" json:"rim"`
	Practicals string `yaml:"practicals" json:"practicals"`
	Beams      string `yaml:"beams" json:"beams"`
}

// FamilyAtmosphere configures mist/haze and particle archetype.
type FamilyAtmosphere struct {
	Haze      string `yaml:"haze" json:"haze"`
	Particles string `yaml:"particles" json:"particles"`
}

// FamilyCamera configures lens choices, moves, cut rate, and handheld limits.
type FamilyCamera struct {
	LensesMM []int   `yaml:"lenses_mm" json:"lenses_mm"`
	Moves    []string `yaml:"moves" json:"moves"`
	CutRate  string  `yaml:"cut_rate" json:"cut_rate"`
	Handheld float32 `yaml:"handheld" json:"handheld"`
}

// FamilyGrade configures color grading parameters (exposure, contrast, bloom, grain, LUT).
type FamilyGrade struct {
	ExposureEV     float32 `yaml:"exposure_ev" json:"exposure_ev"`
	Contrast       float32 `yaml:"contrast" json:"contrast"`
	BloomThreshold float32 `yaml:"bloom_threshold" json:"bloom_threshold"`
	Grain          float32 `yaml:"grain" json:"grain"`
	LUT            string  `yaml:"lut" json:"lut"`
}

// MusicFit configures normalized mood ranges [min, max] and genre affinities.
type MusicFit struct {
	Valence  [2]float32         `yaml:"valence" json:"valence"`
	Arousal  [2]float32         `yaml:"arousal" json:"arousal"`
	Organic  [2]float32         `yaml:"organic" json:"organic"`
	Darkness [2]float32         `yaml:"darkness" json:"darkness"`
	Genres   map[string]float32 `yaml:"genres" json:"genres"`
}

// StyleFamily defines one complete aesthetic family loaded from styles/families/<id>.yaml.
type StyleFamily struct {
	ID              string            `yaml:"id" json:"id"`
	Name            string            `yaml:"name" json:"name"`
	ValueKey        ValueKey          `yaml:"value_key" json:"value_key"`
	VoidModeDefault bool              `yaml:"void_mode_default" json:"void_mode_default"`
	Layer1Shells    []string          `yaml:"layer1_shells" json:"layer1_shells"`
	SkyPresets      []string          `yaml:"sky_presets" json:"sky_presets"`
	Palette         FamilyPalette     `yaml:"palette" json:"palette"`
	Environments    []string          `yaml:"environments" json:"environments"`
	Heroes          []string          `yaml:"heroes" json:"heroes"`
	Materials       []string          `yaml:"materials" json:"materials"`
	Lights          FamilyLights      `yaml:"lights" json:"lights"`
	Atmosphere      FamilyAtmosphere  `yaml:"atmosphere" json:"atmosphere"`
	FX              []string          `yaml:"fx" json:"fx"`
	Camera          FamilyCamera      `yaml:"camera" json:"camera"`
	Grade           FamilyGrade       `yaml:"grade" json:"grade"`
	Motion          string            `yaml:"motion" json:"motion"`
	Transitions     []string          `yaml:"transitions" json:"transitions"`
	Reaction        map[string]string `yaml:"reaction" json:"reaction"`
	VisualKeywords  []string          `yaml:"visual_keywords" json:"visual_keywords"`
	MusicFit        MusicFit          `yaml:"music_fit" json:"music_fit"`
}

// StyleLibrary holds validated style families indexed by ID.
type StyleLibrary struct {
	Families map[string]*StyleFamily
	Ordered  []*StyleFamily
}

var hexColorRe = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// LoadStyleLibrary loads and validates every *.yaml file inside dir (e.g. "styles/families").
func LoadStyleLibrary(dir string) (*StyleLibrary, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read styles dir %q: %w", dir, err)
	}
	lib := &StyleLibrary{
		Families: make(map[string]*StyleFamily),
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext != ".yaml" && ext != ".yml" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil, fmt.Errorf("read style %s: %w", path, rerr)
		}
		var fam StyleFamily
		if uerr := yaml.Unmarshal(raw, &fam); uerr != nil {
			return nil, fmt.Errorf("parse YAML %s: %w", path, uerr)
		}
		if verr := ValidateStyleFamily(&fam); verr != nil {
			return nil, fmt.Errorf("invalid style %s: %w", path, verr)
		}
		if _, dup := lib.Families[fam.ID]; dup {
			return nil, fmt.Errorf("duplicate style family id %q in %s", fam.ID, path)
		}
		fCopy := fam
		lib.Families[fCopy.ID] = &fCopy
		lib.Ordered = append(lib.Ordered, &fCopy)
	}
	if len(lib.Ordered) == 0 {
		return nil, fmt.Errorf("no style YAML files found in %q", dir)
	}
	sort.Slice(lib.Ordered, func(i, j int) bool {
		return lib.Ordered[i].ID < lib.Ordered[j].ID
	})
	return lib, nil
}

// ValidateStyleFamily enforces schema completeness, craft ranges, and closed vocabulary invariants.
func ValidateStyleFamily(f *StyleFamily) error {
	if f == nil {
		return fmt.Errorf("nil StyleFamily")
	}
	if strings.TrimSpace(f.ID) == "" || strings.ContainsAny(f.ID, " \t/") {
		return fmt.Errorf("invalid family id %q", f.ID)
	}
	if strings.TrimSpace(f.Name) == "" {
		return fmt.Errorf("missing family name")
	}
	switch f.ValueKey {
	case ValueKeyLow, ValueKeyHigh, ValueKeyMist, ValueKeyFromCover:
	default:
		return fmt.Errorf("invalid value_key %q (must be low|high|mist|from_cover)", f.ValueKey)
	}
	if len(f.Layer1Shells) == 0 {
		return fmt.Errorf("layer1_shells must not be empty")
	}
	if len(f.SkyPresets) == 0 {
		return fmt.Errorf("sky_presets must not be empty")
	}
	if len(f.Palette.Neutrals) < 2 || len(f.Palette.NeutralHexes) < 2 {
		return fmt.Errorf("palette neutrals and neutral_hexes require at least 2 entries")
	}
	for _, hx := range f.Palette.NeutralHexes {
		if !hexColorRe.MatchString(hx) {
			return fmt.Errorf("invalid neutral hex %q", hx)
		}
	}
	if !hexColorRe.MatchString(f.Palette.DefaultAccent) {
		return fmt.Errorf("invalid default_accent hex %q", f.Palette.DefaultAccent)
	}
	if f.Palette.AccentHueRangeDeg[0] < 0 || f.Palette.AccentHueRangeDeg[0] > 360 ||
		f.Palette.AccentHueRangeDeg[1] < 0 || f.Palette.AccentHueRangeDeg[1] > 360 {
		return fmt.Errorf("accent_hue_range_deg out of [0,360]: %v", f.Palette.AccentHueRangeDeg)
	}
	if len(f.Environments) == 0 || len(f.Heroes) == 0 || len(f.Materials) == 0 || len(f.FX) == 0 {
		return fmt.Errorf("environments, heroes, materials, and fx must all be non-empty")
	}
	if len(f.Camera.LensesMM) == 0 || len(f.Camera.Moves) == 0 {
		return fmt.Errorf("camera.lenses_mm and camera.moves must be non-empty")
	}
	switch f.Camera.CutRate {
	case "low", "medium", "high":
	default:
		return fmt.Errorf("invalid camera.cut_rate %q", f.Camera.CutRate)
	}
	if f.Camera.Handheld < 0 || f.Camera.Handheld > 0.05 {
		return fmt.Errorf("camera.handheld=%.3f exceeds 5cm craft cap (0.05m)", f.Camera.Handheld)
	}
	if f.Grade.Contrast <= 0 || f.Grade.LUT == "" {
		return fmt.Errorf("grade contrast and lut must be set")
	}
	if len(f.Transitions) == 0 || len(f.Reaction) == 0 {
		return fmt.Errorf("transitions and reaction mapping must be non-empty")
	}
	if err := checkRange("valence", f.MusicFit.Valence); err != nil {
		return err
	}
	if err := checkRange("arousal", f.MusicFit.Arousal); err != nil {
		return err
	}
	if err := checkRange("organic", f.MusicFit.Organic); err != nil {
		return err
	}
	if err := checkRange("darkness", f.MusicFit.Darkness); err != nil {
		return err
	}
	if len(f.MusicFit.Genres) == 0 {
		return fmt.Errorf("music_fit.genres must contain at least 1 genre weight")
	}
	return nil
}

func checkRange(name string, r [2]float32) error {
	if r[0] < 0 || r[1] > 1 || r[0] > r[1] {
		return fmt.Errorf("music_fit.%s invalid range [%.2f, %.2f]", name, r[0], r[1])
	}
	return nil
}
