//go:build legacy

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
	uBass       []float32
	uMid        []float32
	uTreble     []float32
	uOnset      []float32
	uBloom      []float32
	uAberration []float32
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

	pp := &PostPipeline{
		shaderWatcher: watcher,
		enabled:       true,
		uniforms:      make(map[string]any, 8),
		screenSize:    make([]float32, 2),
		uBass:         make([]float32, 1),
		uMid:          make([]float32, 1),
		uTreble:       make([]float32, 1),
		uOnset:        make([]float32, 1),
		uBloom:        []float32{1.2},
		uAberration:   []float32{1.0},
	}
	pp.uniforms["ScreenSize"] = pp.screenSize
	pp.uniforms["Bass"] = pp.uBass
	pp.uniforms["Mid"] = pp.uMid
	pp.uniforms["Treble"] = pp.uTreble
	pp.uniforms["Onset"] = pp.uOnset
	pp.uniforms["BloomIntensity"] = pp.uBloom
	pp.uniforms["AberrationAmount"] = pp.uAberration
	return pp, nil
}

func (pp *PostPipeline) UpdateUniforms(w, h int, bass, mid, treble, onset float32) {
	pp.screenSize[0] = float32(w)
	pp.screenSize[1] = float32(h)
	pp.uBass[0] = bass
	pp.uMid[0] = mid
	pp.uTreble[0] = treble
	pp.uOnset[0] = onset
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

	pp.screenSize[0] = float32(w)
	pp.screenSize[1] = float32(h)
	if b, ok := uniforms["Bass"].([]float32); ok && len(b) > 0 {
		pp.uBass[0] = b[0]
	}
	if m, ok := uniforms["Mid"].([]float32); ok && len(m) > 0 {
		pp.uMid[0] = m[0]
	}
	if tr, ok := uniforms["Treble"].([]float32); ok && len(tr) > 0 {
		pp.uTreble[0] = tr[0]
	}
	if on, ok := uniforms["Onset"].([]float32); ok && len(on) > 0 {
		pp.uOnset[0] = on[0]
	}

	pp.drawOptions.Images[0] = pp.offscreenBuffer
	pp.drawOptions.Uniforms = pp.uniforms

	screen.DrawRectShader(w, h, shader, &pp.drawOptions)
}

func (pp *PostPipeline) Stop() {
	if pp.shaderWatcher != nil {
		pp.shaderWatcher.Stop()
	}
}
