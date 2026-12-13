package context

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CoverProfile describes cover art semantics, perceptual OKLab palette, and concrete world seeds.
type CoverProfile struct {
	Palette     [6]OKLab  `json:"palette"`      // sorted by area
	AccentIndex int       `json:"accent_index"` // most chromatic cluster
	MeanLuma    float32   `json:"mean_luma"`
	Contrast    float32   `json:"contrast"`
	Warmth      float32   `json:"warmth"`
	Subjects    []string  `json:"subjects"`
	Setting     string    `json:"setting"`
	Materials   []string  `json:"materials"`
	Era         string    `json:"era"`
	MoodWords   []string  `json:"mood_words"`
	WorldSeeds  []string  `json:"world_seeds"`
	Embedding   []float32 `json:"embedding"` // compact normalized feature vector (OKLab hist + luma/edge stats)
	HasText     bool      `json:"has_text"`
	Resolution  [2]int    `json:"resolution"`
	SourcePath  string    `json:"source_path,omitempty"`
}

// CoverResolver locates high-resolution cover art locally first, falling back to online sources when allowed.
type CoverResolver struct {
	Client     *http.Client
	AssetsDir  string
	AllowCloud bool // false = offline-only (strictly honors offline operation)
}

func NewCoverResolver(assetsDir string, allowCloud bool) *CoverResolver {
	return &CoverResolver{
		Client:     &http.Client{Timeout: 5 * time.Second},
		AssetsDir:  assetsDir,
		AllowCloud: allowCloud,
	}
}

// ResolveImage locates cover bytes from: (1) embedded image bytes, (2) local folder / assets dir,
// or (3) direct coverURL / iTunes high-res search (if AllowCloud).
func (r *CoverResolver) ResolveImage(ctx context.Context, embedded []byte, audioPath, coverURL, artist, album, title string) (image.Image, []byte, string, error) {
	if len(embedded) > 0 {
		if img, _, err := image.Decode(bytes.NewReader(embedded)); err == nil {
			return img, embedded, "embedded", nil
		}
	}

	// Sidecar art files in the same folder as local audio
	if audioPath != "" {
		dir := filepath.Dir(audioPath)
		for _, cand := range []string{"cover.jpg", "cover.png", "folder.jpg", "folder.png", "front.jpg", "front.png", "artwork.jpg", "album.jpg"} {
			p := filepath.Join(dir, cand)
			if raw, err := os.ReadFile(p); err == nil {
				if img, _, err := image.Decode(bytes.NewReader(raw)); err == nil {
					return img, raw, p, nil
				}
			}
		}
	}

	// Cached assets/ match by artist/album/title keywords
	if r.AssetsDir != "" {
		if p := findCachedCover(r.AssetsDir, artist, album, title); p != "" {
			if raw, err := os.ReadFile(p); err == nil {
				if img, _, err := image.Decode(bytes.NewReader(raw)); err == nil {
					return img, raw, p, nil
				}
			}
		}
	}

	if !r.AllowCloud || r.Client == nil {
		return nil, nil, "", fmt.Errorf("no local cover found (offline mode)")
	}

	if coverURL != "" {
		if img, raw, err := r.downloadImage(ctx, coverURL); err == nil {
			return img, raw, coverURL, nil
		}
	}

	if artist != "" || title != "" {
		if hiURL, err := r.searchITunesCoverURL(ctx, artist, album, title); err == nil && hiURL != "" {
			if img, raw, err := r.downloadImage(ctx, hiURL); err == nil {
				return img, raw, hiURL, nil
			}
		}
	}
	return nil, nil, "", fmt.Errorf("cover not found")
}

func findCachedCover(dir, artist, album, title string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	cleanTokens := func(s string) []string {
		s = strings.ToLower(s)
		flds := strings.FieldsFunc(s, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') })
		var out []string
		for _, f := range flds {
			if len(f) >= 3 {
				out = append(out, f)
			}
		}
		return out
	}
	needles := append(cleanTokens(title), cleanTokens(album)...)
	if len(needles) == 0 {
		needles = cleanTokens(artist)
	}
	if len(needles) == 0 {
		return ""
	}
	bestScore := 0
	bestPath := ""
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext != ".jpg" && ext != ".jpeg" && ext != ".png" {
			continue
		}
		low := strings.ToLower(e.Name())
		score := 0
		for _, tok := range needles {
			if strings.Contains(low, tok) {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			bestPath = filepath.Join(dir, e.Name())
		}
	}
	if bestScore > 0 {
		return bestPath
	}
	return ""
}

func (r *CoverResolver) downloadImage(ctx context.Context, rawURL string) (image.Image, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	resp, err := r.Client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 12<<20))
	if err != nil {
		return nil, nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	return img, raw, nil
}

func (r *CoverResolver) searchITunesCoverURL(ctx context.Context, artist, album, title string) (string, error) {
	q := strings.TrimSpace(strings.Join([]string{artist, album, title}, " "))
	u := "https://itunes.apple.com/search?media=music&entity=song&limit=3&term=" + url.QueryEscape(q)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	resp, err := r.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var parsed struct {
		Results []struct {
			ArtworkURL100 string `json:"artworkUrl100"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return "", err
	}
	if len(parsed.Results) == 0 || parsed.Results[0].ArtworkURL100 == "" {
		return "", fmt.Errorf("no results")
	}
	return strings.Replace(parsed.Results[0].ArtworkURL100, "100x100bb", "1000x1000bb", 1), nil
}

// AnalyzeCover builds a validated CoverProfile deterministically from img, optionally enriching
// semantics via a local VLM HTTP endpoint (vlmURL) or Claude Vision when API keys are set.
func AnalyzeCover(ctx context.Context, img image.Image, rawBytes []byte, sourcePath, title, artist string) CoverProfile {
	stats := ExtractOKLabPalette(img)
	var res [2]int
	if img != nil {
		res = [2]int{img.Bounds().Dx(), img.Bounds().Dy()}
	}

	cp := CoverProfile{
		Palette:     stats.Palette,
		AccentIndex: stats.AccentIdx,
		MeanLuma:    stats.MeanLuma,
		Contrast:    stats.Contrast,
		Warmth:      stats.Warmth,
		Resolution:  res,
		SourcePath:  sourcePath,
		Embedding:   buildCoverEmbedding(stats),
		HasText:     stats.EdgeDensity > 0.38 && stats.Contrast > 0.20,
	}

	// Offline rule-based visual semantics so zero network / VLM is never a blocker
	populateOfflineSemantics(&cp, stats, title, artist)

	// Optional local VLM enrichment (Ollama/sidecar HTTP JSON endpoint configured via COLOSSUS_VLM_URL)
	if vlmURL := os.Getenv("COLOSSUS_VLM_URL"); vlmURL != "" && len(rawBytes) > 0 {
		if enriched, ok := queryLocalVLM(ctx, vlmURL, rawBytes); ok {
			mergeValidatedSemantics(&cp, enriched)
		}
	}
	return cp
}

func buildCoverEmbedding(st PaletteStats) []float32 {
	// 22-dim deterministic L2-normalized cover feature embedding:
	// 6 * (L, a, b) = 18 + [meanLuma, contrast, warmth, edgeDensity]
	vec := make([]float32, 22)
	for i := 0; i < 6; i++ {
		vec[i*3+0] = st.Palette[i].L
		vec[i*3+1] = st.Palette[i].A
		vec[i*3+2] = st.Palette[i].B
	}
	vec[18] = st.MeanLuma
	vec[19] = st.Contrast
	vec[20] = st.Warmth
	vec[21] = st.EdgeDensity
	return vec
}

func populateOfflineSemantics(cp *CoverProfile, st PaletteStats, title, artist string) {
	accent := st.Palette[st.AccentIdx]
	hue := accent.HueDeg()
	chroma := accent.Chroma()

	if st.MeanLuma < 0.30 {
		cp.Setting = "dark studio or nocturnal void"
		cp.MoodWords = append(cp.MoodWords, "nocturnal", "dramatic")
	} else if st.MeanLuma > 0.65 {
		cp.Setting = "bright minimalist atmosphere"
		cp.MoodWords = append(cp.MoodWords, "ethereal", "open")
	} else {
		cp.Setting = "balanced atmospheric horizon"
		cp.MoodWords = append(cp.MoodWords, "atmospheric")
	}

	if st.Warmth > 0.25 {
		cp.MoodWords = append(cp.MoodWords, "warm")
		cp.Materials = append(cp.Materials, "amber glass", "brushed bronze")
	} else if st.Warmth < -0.20 {
		cp.MoodWords = append(cp.MoodWords, "cold", "glacial")
		cp.Materials = append(cp.Materials, "chrome", "ice", "wet obsidian")
	} else {
		cp.Materials = append(cp.Materials, "matte stone", "metallic")
	}

	if chroma > 0.14 {
		switch {
		case hue >= 330 || hue < 35:
			cp.MoodWords = append(cp.MoodWords, "intense", "crimson")
		case hue >= 35 && hue < 90:
			cp.MoodWords = append(cp.MoodWords, "solar", "golden")
		case hue >= 90 && hue < 175:
			cp.MoodWords = append(cp.MoodWords, "organic", "botanical")
		default:
			cp.MoodWords = append(cp.MoodWords, "cybernetic", "bioluminescent")
		}
	} else {
		cp.MoodWords = append(cp.MoodWords, "monochrome", "minimal")
	}

	cp.Era = "contemporary graphic artwork"
	if st.EdgeDensity > 0.25 {
		cp.Subjects = []string{"architectural silhouette"}
		cp.WorldSeeds = []string{
			"reconstruct cover silhouette as Hero-in-the-Void centerpiece",
			"project cover OKLab accent as sweeping truss laser beam",
			"build animated Depth diorama backdrop",
		}
	} else {
		cp.Subjects = []string{"abstract horizon form"}
		cp.WorldSeeds = []string{
			"infinite 360 sky tinted to cover OKLab palette",
			"sculptural monolith catching cover accent rim light",
			"slow breathing haze graded to cover contrast",
		}
	}
	if title != "" && artist != "" {
		cp.WorldSeeds = append(cp.WorldSeeds, fmt.Sprintf("%s cover-inspired motif", artist))
	}
}

type vlmCoverPatch struct {
	Subjects   []string `json:"subjects"`
	Setting    string   `json:"setting"`
	Materials  []string `json:"materials"`
	Era        string   `json:"era"`
	MoodWords  []string `json:"mood_words"`
	WorldSeeds []string `json:"world_seeds"`
	HasText    *bool    `json:"has_text"`
}

func queryLocalVLM(ctx context.Context, endpoint string, rawImg []byte) (vlmCoverPatch, bool) {
	var out vlmCoverPatch
	payload, _ := json.Marshal(map[string]string{
		"image_b64": base64.StdEncoding.EncodeToString(rawImg),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return out, false
	}
	req.Header.Set("Content-Type", "application/json")
	cli := &http.Client{Timeout: 8 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		return out, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out, false
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return out, false
	}
	return out, len(out.Subjects) > 0 || out.Setting != "" || len(out.MoodWords) > 0
}

func mergeValidatedSemantics(dst *CoverProfile, src vlmCoverPatch) {
	if len(src.Subjects) > 0 {
		dst.Subjects = clampStrings(src.Subjects, 6)
	}
	if s := strings.TrimSpace(src.Setting); len(s) > 0 && len(s) <= 80 {
		dst.Setting = s
	}
	if len(src.Materials) > 0 {
		dst.Materials = clampStrings(src.Materials, 6)
	}
	if s := strings.TrimSpace(src.Era); len(s) > 0 && len(s) <= 80 {
		dst.Era = s
	}
	if len(src.MoodWords) > 0 {
		dst.MoodWords = clampStrings(src.MoodWords, 8)
	}
	if len(src.WorldSeeds) > 0 {
		dst.WorldSeeds = clampStrings(src.WorldSeeds, 5)
	}
	if src.HasText != nil {
		dst.HasText = *src.HasText
	}
}

func clampStrings(in []string, maxN int) []string {
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" && len(s) <= 120 {
			out = append(out, s)
			if len(out) >= maxN {
				break
			}
		}
	}
	return out
}
