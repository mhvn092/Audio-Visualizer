package wgpu

import (
	"context"
	"encoding/binary"
	"math"
	"path/filepath"
	"sync"
	"unsafe"

	"visualizer/internal/render"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

type stagePlateGPU struct {
	bgl         *wgpu.BindGroupLayout
	pl          *wgpu.PipelineLayout
	pipeSwap    *wgpu.RenderPipeline
	pipeRGBA    *wgpu.RenderPipeline
	nearestSamp *wgpu.Sampler
	linearSamp  *wgpu.Sampler
	ubo         *wgpu.Buffer
	uboBytes    [144]byte
	uniData     StageCompUniformData

	mu         sync.Mutex
	activeID   string
	loadingID  string
	ring       *PlateRingBuffer
	slots      []PlateRingSlot
	manifest   PlateManifest
	rgbTex     [2]*wgpu.Texture
	rgbView    [2]*wgpu.TextureView
	gbTex      [2]*wgpu.Texture
	gbView     [2]*wgpu.TextureView
	loadedA    int
	loadedB    int
	curBG      *wgpu.BindGroup
	vramBudget *StageVRAMBudget
	reservedMB float64
}

func (r *WGPURenderer) initStagePlatePass() error {
	fs := gputypes.ShaderStageFragment
	bgl, err := r.device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "StagePlateCompBGL",
		Entries: []gputypes.BindGroupLayoutEntry{
			{Binding: 0, Visibility: fs, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}},
			{Binding: 1, Visibility: fs, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 2, Visibility: fs, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 3, Visibility: fs, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 4, Visibility: fs, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 5, Visibility: fs, Sampler: &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering}},
			{Binding: 6, Visibility: fs, Sampler: &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeNonFiltering}},
		},
	})
	if err != nil {
		return err
	}
	pl, err := r.device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "StagePlateCompPL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{bgl},
	})
	if err != nil {
		return err
	}
	mod, err := compileWGSL(r.device, "StagePlateCompWGSL", StageCompositorSource())
	if err != nil {
		return err
	}
	pipeSwap, err := r.device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "StagePlatePipeSwap",
		Layout: pl,
		Vertex: wgpu.VertexState{Module: mod, EntryPoint: "vs_stage_comp"},
		Fragment: &wgpu.FragmentState{
			Module:     mod,
			EntryPoint: "fs_stage_comp",
			Targets:    []gputypes.ColorTargetState{{Format: r.swapFmt, WriteMask: gputypes.ColorWriteMaskAll}},
		},
		Primitive:   gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	if err != nil {
		return err
	}
	pipeRGBA, err := r.device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "StagePlatePipeRGBA8",
		Layout: pl,
		Vertex: wgpu.VertexState{Module: mod, EntryPoint: "vs_stage_comp"},
		Fragment: &wgpu.FragmentState{
			Module:     mod,
			EntryPoint: "fs_stage_comp",
			Targets:    []gputypes.ColorTargetState{{Format: gputypes.TextureFormatRGBA8Unorm, WriteMask: gputypes.ColorWriteMaskAll}},
		},
		Primitive:   gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	if err != nil {
		return err
	}
	nearSamp, err := r.device.CreateSampler(&wgpu.SamplerDescriptor{
		Label:        "StagePlateNearestSamp",
		AddressModeU: gputypes.AddressModeClampToEdge,
		AddressModeV: gputypes.AddressModeClampToEdge,
		MagFilter:    gputypes.FilterModeNearest,
		MinFilter:    gputypes.FilterModeNearest,
	})
	if err != nil {
		return err
	}
	ubo, err := r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "StagePlateUBO",
		Size:  uint64(unsafe.Sizeof(StageCompUniformData{})),
		Usage: gputypes.BufferUsageUniform | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return err
	}

	r.stagePlate = &stagePlateGPU{
		bgl:         bgl,
		pl:          pl,
		pipeSwap:    pipeSwap,
		pipeRGBA:    pipeRGBA,
		nearestSamp: nearSamp,
		linearSamp:  r.linearClampSampler,
		ubo:         ubo,
		loadedA:     -1,
		loadedB:     -1,
		vramBudget:  NewStageVRAMBudget(),
	}
	return nil
}

// UploadPlateRing allocates a double-buffered GPU texture pair (<= ~80 MB VRAM regardless of clip length)
// and uploads initial slots for immediate zero-stall beat-warped playback.
func (r *WGPURenderer) UploadPlateRing(plateID string, ring *PlateRingBuffer) error {
	if r == nil || r.stagePlate == nil || ring == nil {
		return nil
	}
	sp := r.stagePlate
	sp.mu.Lock()
	defer sp.mu.Unlock()

	ring.mu.RLock()
	slots := make([]PlateRingSlot, len(ring.slots))
	copy(slots, ring.slots)
	manifest := ring.manifest
	ring.mu.RUnlock()

	if len(slots) == 0 {
		return nil
	}
	// 2 active texture pairs (rgbA/rgbB + gbA/gbB)
	pairMB := 2.0 * float64(manifest.Width*manifest.Height*4+manifest.GBuffWidth*manifest.GBuffHeight*8) / (1024.0 * 1024.0)
	if err := sp.vramBudget.ReservePlate(pairMB); err != nil {
		return err
	}

	sp.releaseSlotsLocked()
	sp.reservedMB = pairMB
	sp.ring = ring
	sp.slots = slots
	sp.manifest = manifest
	sp.activeID = plateID

	rgbW, rgbH := uint32(manifest.Width), uint32(manifest.Height)
	gbW, gbH := uint32(manifest.GBuffWidth), uint32(manifest.GBuffHeight)

	for i := 0; i < 2; i++ {
		rt, err := r.device.CreateTexture(&wgpu.TextureDescriptor{
			Label:         "StagePlateRGB",
			Size:          wgpu.Extent3D{Width: rgbW, Height: rgbH, DepthOrArrayLayers: 1},
			MipLevelCount: 1,
			SampleCount:   1,
			Dimension:     gputypes.TextureDimension2D,
			Format:        gputypes.TextureFormatRGBA8Unorm,
			Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
		})
		if err != nil {
			sp.releaseSlotsLocked()
			return err
		}
		rv, err := r.device.CreateTextureView(rt, nil)
		if err != nil {
			rt.Release()
			sp.releaseSlotsLocked()
			return err
		}

		gt, err := r.device.CreateTexture(&wgpu.TextureDescriptor{
			Label:         "StagePlateGBuff",
			Size:          wgpu.Extent3D{Width: gbW, Height: gbH, DepthOrArrayLayers: 1},
			MipLevelCount: 1,
			SampleCount:   1,
			Dimension:     gputypes.TextureDimension2D,
			Format:        gputypes.TextureFormatRGBA16Float,
			Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
		})
		if err != nil {
			rv.Release()
			rt.Release()
			sp.releaseSlotsLocked()
			return err
		}
		gv, err := r.device.CreateTextureView(gt, nil)
		if err != nil {
			gt.Release()
			rv.Release()
			rt.Release()
			sp.releaseSlotsLocked()
			return err
		}

		sp.rgbTex[i] = rt
		sp.rgbView[i] = rv
		sp.gbTex[i] = gt
		sp.gbView[i] = gv
	}

	var err error
	sp.curBG, err = r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:  "StagePlatePairBG",
		Layout: sp.bgl,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: sp.ubo, Size: 128},
			{Binding: 1, TextureView: sp.rgbView[0]},
			{Binding: 2, TextureView: sp.rgbView[1]},
			{Binding: 3, TextureView: sp.gbView[0]},
			{Binding: 4, TextureView: sp.gbView[1]},
			{Binding: 5, Sampler: sp.linearSamp},
			{Binding: 6, Sampler: sp.nearestSamp},
		},
	})
	if err != nil {
		sp.releaseSlotsLocked()
		return err
	}

	slotB := 0
	if len(slots) > 1 {
		slotB = 1
	}
	r.uploadPlateSlotLocked(sp, 0, 0)
	r.uploadPlateSlotLocked(sp, 1, slotB)
	sp.loadedA = 0
	sp.loadedB = slotB
	return nil
}

func (r *WGPURenderer) uploadPlateSlotLocked(sp *stagePlateGPU, gpuIdx, slotIdx int) {
	if slotIdx < 0 || slotIdx >= len(sp.slots) {
		return
	}
	s := sp.slots[slotIdx]
	rgbW, rgbH := uint32(sp.manifest.Width), uint32(sp.manifest.Height)
	gbW, gbH := uint32(sp.manifest.GBuffWidth), uint32(sp.manifest.GBuffHeight)
	_ = r.queue.WriteTexture(&wgpu.ImageCopyTexture{Texture: sp.rgbTex[gpuIdx]}, s.RGBBytes, &wgpu.ImageDataLayout{
		BytesPerRow:  rgbW * 4,
		RowsPerImage: rgbH,
	}, &wgpu.Extent3D{Width: rgbW, Height: rgbH, DepthOrArrayLayers: 1})
	_ = r.queue.WriteTexture(&wgpu.ImageCopyTexture{Texture: sp.gbTex[gpuIdx]}, s.GBuffBytes, &wgpu.ImageDataLayout{
		BytesPerRow:  gbW * 8,
		RowsPerImage: gbH,
	}, &wgpu.Extent3D{Width: gbW, Height: gbH, DepthOrArrayLayers: 1})
}

func (sp *stagePlateGPU) releaseSlotsLocked() {
	if sp.curBG != nil {
		sp.curBG.Release()
		sp.curBG = nil
	}
	for i := 0; i < 2; i++ {
		if sp.rgbView[i] != nil {
			sp.rgbView[i].Release()
			sp.rgbView[i] = nil
		}
		if sp.rgbTex[i] != nil {
			sp.rgbTex[i].Release()
			sp.rgbTex[i] = nil
		}
		if sp.gbView[i] != nil {
			sp.gbView[i].Release()
			sp.gbView[i] = nil
		}
		if sp.gbTex[i] != nil {
			sp.gbTex[i].Release()
			sp.gbTex[i] = nil
		}
	}
	sp.slots = nil
	sp.loadedA = -1
	sp.loadedB = -1
	if sp.reservedMB > 0 && sp.vramBudget != nil {
		sp.vramBudget.ReleasePlate(sp.reservedMB)
		sp.reservedMB = 0
	}
}

func (r *WGPURenderer) prepareStagePlateForFrame(f *render.Frame) (*wgpu.BindGroup, bool) {
	sp := r.stagePlate
	if sp == nil || f == nil || !f.PlateActive || f.PlateID == "" {
		return nil, false
	}

	sp.mu.Lock()
	defer sp.mu.Unlock()

	if sp.activeID != f.PlateID || len(sp.slots) == 0 || sp.curBG == nil {
		// Launch async background NVDEC load once if valid plate files exist, keeping Stage procedural until ready.
		if f.PlateRGBPath != "" && f.PlateGBuffPath != "" && sp.loadingID != f.PlateID {
			sp.loadingID = f.PlateID
			id, rgbP, gbP := f.PlateID, f.PlateRGBPath, f.PlateGBuffPath
			go func() {
				manifest, merr := LoadPlateManifest(filepath.Join(filepath.Dir(rgbP), "plate.json"))
				if merr != nil {
					manifest = PlateManifest{PlateID: id, Width: 2560, Height: 1440, GBuffWidth: 1280, GBuffHeight: 720, Frames: 120, CanonicalBeats: 8}
				}
				ring := NewPlateRingBuffer(manifest, 24)
				if ring.DecodeHardwareNVDEC(context.Background(), rgbP, gbP, 0) == nil {
					_ = r.UploadPlateRing(id, ring)
				}
			}()
		}
		return nil, false
	}

	n := len(sp.slots)
	fA, fB, alpha := sp.ring.SampleBeatPair(f.PlateCanonicalBeat)
	slotA := fA % n
	slotB := fB % n

	if slotA != sp.loadedA {
		r.uploadPlateSlotLocked(sp, 0, slotA)
		sp.loadedA = slotA
	}
	if slotB != sp.loadedB {
		r.uploadPlateSlotLocked(sp, 1, slotB)
		sp.loadedB = slotB
	}

	aspect := float32(r.width) / float32(max(r.height, 1))
	PackStageCompUniformsFromFrame(&sp.uniData, f, aspect, alpha)
	if sp.manifest.FovRad > 0.05 {
		sp.uniData.FOVRad = float32(sp.manifest.FovRad)
	}
	if sp.manifest.FarPlane > sp.manifest.NearPlane && sp.manifest.NearPlane > 0 {
		sp.uniData.NearPlane = float32(sp.manifest.NearPlane)
		sp.uniData.FarPlane = float32(sp.manifest.FarPlane)
	}
	packStageUniformBytes(&sp.uboBytes, &sp.uniData)
	_ = r.queue.WriteBuffer(sp.ubo, 0, sp.uboBytes[:128])

	return sp.curBG, true
}

func (sp *stagePlateGPU) release() {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	sp.releaseSlotsLocked()
	sp.mu.Unlock()
	if sp.ubo != nil {
		sp.ubo.Release()
	}
	if sp.nearestSamp != nil {
		sp.nearestSamp.Release()
	}
	if sp.pipeRGBA != nil {
		sp.pipeRGBA.Release()
	}
	if sp.pipeSwap != nil {
		sp.pipeSwap.Release()
	}
	if sp.pl != nil {
		sp.pl.Release()
	}
	if sp.bgl != nil {
		sp.bgl.Release()
	}
}

func packStageUniformBytes(dst *[144]byte, u *StageCompUniformData) {
	put := func(off int, v float32) {
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
	}
	put(0, u.BlendAlpha)
	put(4, u.BeatPos)
	put(8, u.KickPulse)
	put(12, u.SnareFlash)
	put(16, u.BackdropMode)
	put(20, u.RelightGain)
	put(24, u.DimFactor)
	put(28, u.ExposureEV)
	put(32, u.FOVRad)
	put(36, u.NearPlane)
	put(40, u.FarPlane)
	put(44, u.Aspect)
	put(48, u.LaserSweep)
	put(52, u.LaserGain)
	put(56, u.HazeDensity)
	put(60, u.Contrast)
	for i := 0; i < 4; i++ {
		put(64+i*4, u.KeyColor[i])
		put(80+i*4, u.RimColor[i])
		put(96+i*4, u.AccentColor[i])
		put(112+i*4, u.BGColor[i])
	}
}
