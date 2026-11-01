//go:build legacy

package gfx

import (
	"math"

	"github.com/hajimehoshi/ebiten/v2"
)

func LoadSingleImage(path string) (*ebiten.Image, error) {
	img, _, err := LoadArtworkImageAndAnalyze(path)
	if err != nil {
		return nil, err
	}
	return ebiten.NewImageFromImage(img), nil
}

func LoadSingleImageWithAnalysis(path string) (*ebiten.Image, ArtFeatures, error) {
	img, feats, err := LoadArtworkImageAndAnalyze(path)
	if err != nil {
		return nil, feats, err
	}
	return ebiten.NewImageFromImage(img), feats, nil
}

func (tl *TextureLibrary) GetCurrentResized(targetW, targetH int) *ebiten.Image {
	img := tl.GetCurrentImage()
	if img == nil {
		return nil
	}
	src := ebiten.NewImageFromImage(img)
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	if sw == targetW && sh == targetH {
		return src
	}

	dst := ebiten.NewImage(targetW, targetH)
	op := &ebiten.DrawImageOptions{}

	scale := math.Max(float64(targetW)/float64(sw), float64(targetH)/float64(sh))
	scaledW := float64(sw) * scale
	scaledH := float64(sh) * scale
	offsetX := (float64(targetW) - scaledW) / 2.0
	offsetY := (float64(targetH) - scaledH) / 2.0

	op.GeoM.Scale(scale, scale)
	op.GeoM.Translate(offsetX, offsetY)
	op.Filter = ebiten.FilterLinear
	dst.DrawImage(src, op)
	return dst
}
