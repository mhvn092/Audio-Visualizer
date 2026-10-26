package gfx

import (
	"log"

	"github.com/hajimehoshi/ebiten/v2"
)

type PostPipeline struct {
	offscreenBuffer *ebiten.Image
	shaderWatcher   *ShaderWatcher
	enabled         bool

	// Preallocated buffers to achieve 0 allocations per frame in Draw()
	uniforms    map[string]any
	screenSize  []float32
	drawOptions ebiten.DrawRectShaderOptions
}

func NewPostPipeline(fallbackSrc []byte) (*PostPipeline, error) {
	watcher, err := NewShaderWatcher("shaders/postprocess.kage", fallbackSrc)
	if err != nil {
		log.Printf("Warning: post-process shader watcher fallback: %v", err)
	}
	if watcher != nil {
		watcher.Start()
	}

	return &PostPipeline{
		shaderWatcher: watcher,
		enabled:       true,
		uniforms:      make(map[string]any, 8),
		screenSize:    make([]float32, 2),
	}, nil
}

func (pp *PostPipeline) Render(screen *ebiten.Image, renderScene func(target *ebiten.Image), uniforms map[string]any) {
	if !pp.enabled || pp.shaderWatcher == nil {
		renderScene(screen)
		return
	}

	w, h := screen.Bounds().Dx(), screen.Bounds().Dy()

	// Ensure offscreen buffer matches screen size
	if pp.offscreenBuffer == nil || pp.offscreenBuffer.Bounds().Dx() != w || pp.offscreenBuffer.Bounds().Dy() != h {
		pp.offscreenBuffer = ebiten.NewImage(w, h)
	}

	// Pass 1: Render 3D Scene + Lasers into offscreen buffer
	pp.offscreenBuffer.Clear()
	renderScene(pp.offscreenBuffer)

	// Pass 2: Apply Post-Processing Shader (Chromatic Aberration + Bloom) to final screen
	shader := pp.shaderWatcher.GetShader()
	if shader == nil {
		screen.DrawImage(pp.offscreenBuffer, nil)
		return
	}

	// Reuse preallocated uniforms and slices
	pp.screenSize[0] = float32(w)
	pp.screenSize[1] = float32(h)

	pp.uniforms["ScreenSize"] = pp.screenSize
	pp.uniforms["Bass"] = uniforms["Bass"]
	pp.uniforms["Mid"] = uniforms["Mid"]
	pp.uniforms["Treble"] = uniforms["Treble"]
	pp.uniforms["Onset"] = uniforms["Onset"]
	pp.uniforms["BloomIntensity"] = float32(1.2)
	pp.uniforms["AberrationAmount"] = float32(1.0)

	pp.drawOptions.Images[0] = pp.offscreenBuffer
	pp.drawOptions.Uniforms = pp.uniforms

	screen.DrawRectShader(w, h, shader, &pp.drawOptions)
}

func (pp *PostPipeline) Stop() {
	if pp.shaderWatcher != nil {
		pp.shaderWatcher.Stop()
	}
}
