package gfx

import (
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type TextureLibrary struct {
	mu       sync.Mutex
	Images   []image.Image
	Features []ArtFeatures
	Names    []string
	Current  int
	Next     int
}

func NewTextureLibrary() (*TextureLibrary, error) {
	lib := &TextureLibrary{
		Images:   make([]image.Image, 0),
		Features: make([]ArtFeatures, 0),
		Names:    make([]string, 0),
	}

	_ = os.MkdirAll("assets", 0755)

	// Scan assets directory for existing user artwork (png, jpg, jpeg)
	entries, err := os.ReadDir("assets")
	if err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(entry.Name()))
			if ext == ".png" || ext == ".jpg" || ext == ".jpeg" {
				fullPath := filepath.Join("assets", entry.Name())
				img, feats, err := LoadArtworkImageAndAnalyze(fullPath)
				if err == nil {
					lib.Images = append(lib.Images, img)
					lib.Features = append(lib.Features, feats)
					lib.Names = append(lib.Names, entry.Name())
				}
			}
		}
	}

	// If no images are found in assets/, create an in-memory neutral placeholder texture
	if len(lib.Images) == 0 {
		placeholder := image.NewRGBA(image.Rect(0, 0, 16, 16))
		for y := 0; y < 16; y++ {
			for x := 0; x < 16; x++ {
				placeholder.Set(x, y, color.RGBA{R: 20, G: 20, B: 30, A: 255})
			}
		}
		lib.Images = append(lib.Images, placeholder)
		lib.Features = append(lib.Features, DefaultArtFeatures())
		lib.Names = append(lib.Names, "default_placeholder")
	}

	lib.Current = 0
	if len(lib.Images) > 1 {
		lib.Next = 1
	}

	return lib, nil
}

func LoadArtworkImageAndAnalyze(path string) (image.Image, ArtFeatures, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, DefaultArtFeatures(), err
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return nil, DefaultArtFeatures(), err
	}

	feats := AnalyzeArtwork(img)
	return img, feats, nil
}

func (tl *TextureLibrary) AddArtworkWithFeatures(img image.Image, feats ArtFeatures, name string) {
	if img == nil {
		return
	}
	tl.mu.Lock()
	defer tl.mu.Unlock()

	tl.Images = append(tl.Images, img)
	tl.Features = append(tl.Features, feats)
	tl.Names = append(tl.Names, filepath.Base(name))

	newIdx := len(tl.Images) - 1
	tl.Current = newIdx
	tl.Next = (newIdx + 1) % len(tl.Images)
}

func (tl *TextureLibrary) GetCurrentImage() image.Image {
	tl.mu.Lock()
	defer tl.mu.Unlock()

	if len(tl.Images) == 0 || tl.Current < 0 || tl.Current >= len(tl.Images) {
		return nil
	}
	return tl.Images[tl.Current]
}

func (tl *TextureLibrary) GetCurrentName() string {
	tl.mu.Lock()
	defer tl.mu.Unlock()

	if len(tl.Names) == 0 || tl.Current < 0 || tl.Current >= len(tl.Names) {
		return ""
	}
	return tl.Names[tl.Current]
}

func (tl *TextureLibrary) GetCurrentFeatures() ArtFeatures {
	tl.mu.Lock()
	defer tl.mu.Unlock()

	if len(tl.Features) == 0 || tl.Current < 0 || tl.Current >= len(tl.Features) {
		return DefaultArtFeatures()
	}
	return tl.Features[tl.Current]
}

func (tl *TextureLibrary) SwitchOnBeat() {
	tl.mu.Lock()
	defer tl.mu.Unlock()

	if len(tl.Images) <= 1 {
		return
	}
	tl.Current = (tl.Current + 1) % len(tl.Images)
	tl.Next = (tl.Current + 1) % len(tl.Images)
}

func (tl *TextureLibrary) SwitchPrev() {
	tl.mu.Lock()
	defer tl.mu.Unlock()

	if len(tl.Images) <= 1 {
		return
	}
	tl.Current = (tl.Current - 1 + len(tl.Images)) % len(tl.Images)
	tl.Next = (tl.Current + 1) % len(tl.Images)
}
