//go:build legacy

package ebiten

import (
	"context"
	"os"
	"path/filepath"
	"sync"

	"visualizer/gfx"
	"visualizer/internal/render"

	"github.com/hajimehoshi/ebiten/v2"
)

// LegacyRenderer wraps the original Ebiten + Kage pipeline behind render.Renderer (Task 2).
type LegacyRenderer struct {
	cfg           render.Config
	shaderWatcher *gfx.ShaderWatcher
	postPipeline  *gfx.PostPipeline

	artMu      sync.Mutex
	currentImg *ebiten.Image
}

func New() render.Renderer {
	return &LegacyRenderer{}
}

func (r *LegacyRenderer) Init(cfg render.Config) error {
	r.cfg = cfg
	shaderDir := cfg.ShaderDir
	if shaderDir == "" {
		shaderDir = "shaders"
	}
	visSrc, err := os.ReadFile(filepath.Join(shaderDir, "visualizer.kage"))
	if err != nil {
		return err
	}
	postSrc, err := os.ReadFile(filepath.Join(shaderDir, "postprocess.kage"))
	if err != nil {
		return err
	}
	r.shaderWatcher, err = gfx.NewShaderWatcher(filepath.Join(shaderDir, "visualizer.kage"), visSrc)
	if err != nil {
		return err
	}
	r.shaderWatcher.Start()

	r.postPipeline, err = gfx.NewPostPipeline(postSrc)
	if err != nil {
		return err
	}
	ebiten.SetWindowSize(cfg.Width, cfg.Height)
	ebiten.SetWindowTitle(cfg.Title)
	ebiten.SetWindowResizingMode(ebiten.WindowResizingModeEnabled)
	return nil
}

func (r *LegacyRenderer) Resize(w, h int) {
	r.cfg.Width = w
	r.cfg.Height = h
}

func (r *LegacyRenderer) Load(_ context.Context, a render.AssetRef) error {
	if a.Image == nil {
		return nil
	}
	r.artMu.Lock()
	r.currentImg = ebiten.NewImageFromImage(a.Image)
	r.artMu.Unlock()
	return nil
}

func (r *LegacyRenderer) Prewarm(_ render.WorldID) error { return nil }

func (r *LegacyRenderer) Draw(_ *render.Frame) (render.Stats, error) {
	return render.Stats{
		QualityTier: "Legacy-Ebiten",
		RenderScale: 1.0,
	}, nil
}

func (r *LegacyRenderer) PollInput() render.InputEvents {
	return render.InputEvents{}
}

func (r *LegacyRenderer) SetWindowTitle(title string) {
	ebiten.SetWindowTitle(title)
}

func (r *LegacyRenderer) ReadbackRGBA() ([]byte, int, int, error) {
	return nil, 0, 0, nil
}

func (r *LegacyRenderer) Close() {
	if r.shaderWatcher != nil {
		r.shaderWatcher.Stop()
	}
	if r.postPipeline != nil {
		r.postPipeline.Stop()
	}
}
