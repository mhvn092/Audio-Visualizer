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

	mu          sync.Mutex
	activeID    string
	loadingID   string
	ring        *PlateRingBuffer
	rgbTex      []*wgpu.Texture
	rgbView     []*wgpu.TextureView
	gbTex       []*wgpu.Texture
	gbView      []*wgpu.TextureView
	pairBGs     map[uint64]*wgpu.BindGroup // cached (slotA<<32 | slotB) -> BindGroup, zero per-frame allocs
	curBG       *wgpu.BindGroup
	vramBudget  *StageVRAMBudget
	reservedMB  float64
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
		pairBGs:     make(map[uint64]*wgpu.BindGroup, 24),
		vramBudget:  NewStageVRAMBudget(),
	}
	return nil
}

// UploadPlateRing synchronously uploads a decoded PlateRingBuffer onto GPU textures for immediate playback/testing.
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
	estMB := ring.estVRAMMB
	ring.mu.RUnlock()

	if len(slots) == 0 {
		return nil
	}
	if err := sp.vramBudget.ReservePlate(estMB); err != nil {
		return err
	}

	sp.releaseSlotsLocked()
	sp.reservedMB = estMB
	sp.ring = ring
	sp.activeID = plateID

	rgbW, rgbH := uint32(manifest.Width), uint32(manifest.Height)
	gbW, gbH := uint32(manifest.GBuffWidth), uint32(manifest.GBuffHeight)

	for _, s := range slots {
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
			return err
		}
		_ = r.queue.WriteTexture(&wgpu.ImageCopyTexture{Texture: rt}, s.RGBBytes, &wgpu.ImageDataLayout{
			BytesPerRow:  rgbW * 4,
			RowsPerImage: rgbH,
		}, &wgpu.Extent3D{Width: rgbW, Height: rgbH, DepthOrArrayLayers: 1})
		rv, err := r.device.CreateTextureView(rt, nil)
		if err != nil {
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
			return err
		}
		_ = r.queue.WriteTexture(&wgpu.ImageCopyTexture{Texture: gt}, s.GBuffBytes, &wgpu.ImageDataLayout{
			BytesPerRow:  gbW * 8,
			RowsPerImage: gbH,
		}, &wgpu.Extent3D{Width: gbW, Height: gbH, DepthOrArrayLayers: 1})
		gv, err := r.device.CreateTextureView(gt, nil)
		if err != nil {
			return err
		}

		sp.rgbTex = append(sp.rgbTex, rt)
		sp.rgbView = append(sp.rgbView, rv)
		sp.gbTex = append(sp.gbTex, gt)
		sp.gbView = append(sp.gbView, gv)
	}
	return nil
}

func (sp *stagePlateGPU) releaseSlotsLocked() {
	for _, bg := range sp.pairBGs {
		if bg != nil {
			bg.Release()
		}
	}
	clear(sp.pairBGs)
	sp.curBG = nil
	for _, v := range sp.rgbView {
		v.Release()
	}
	for _, t := range sp.rgbTex {
		t.Release()
	}
	for _, v := range sp.gbView {
		v.Release()
	}
	for _, t := range sp.gbTex {
		t.Release()
	}
	sp.rgbView = nil
	sp.rgbTex = nil
	sp.gbView = nil
	sp.gbTex = nil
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

	if sp.activeID != f.PlateID || len(sp.rgbView) == 0 {
		// Launch async background NVDEC load once if valid plate files exist, keeping Stage procedural until ready.
		if f.PlateRGBPath != "" && f.PlateGBuffPath != "" && sp.loadingID != f.PlateID {
			sp.loadingID = f.PlateID
			id, rgbP, gbP := f.PlateID, f.PlateRGBPath, f.PlateGBuffPath
			go func() {
				manifest, merr := LoadPlateManifest(filepath.Join(filepath.Dir(rgbP), "plate.json"))
				if merr != nil {
					manifest = PlateManifest{PlateID: id, Width: 3840, Height: 2160, GBuffWidth: 960, GBuffHeight: 540, Frames: 120, CanonicalBeats: 16}
				}
				ring := NewPlateRingBuffer(manifest, 18)
				if ring.DecodeHardwareNVDEC(context.Background(), rgbP, gbP, 0) == nil {
					_ = r.UploadPlateRing(id, ring)
				}
			}()
		}
		return nil, false
	}

	n := len(sp.rgbView)
	fA, fB, alpha := sp.ring.SampleBeatPair(f.PlateCanonicalBeat)
	slotA := fA % n
	slotB := fB % n

	aspect := float32(r.width) / float32(max(r.height, 1))
	PackStageCompUniformsFromFrame(&sp.uniData, f, aspect, alpha)
	packStageUniformBytes(&sp.uboBytes, &sp.uniData)
	_ = r.queue.WriteBuffer(sp.ubo, 0, sp.uboBytes[:128])

	pairKey := (uint64(slotA) << 32) | uint64(slotB)
	bg, ok := sp.pairBGs[pairKey]
	if !ok {
		var err error
		bg, err = r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
			Label:  "StagePlatePairBG",
			Layout: sp.bgl,
			Entries: []wgpu.BindGroupEntry{
				{Binding: 0, Buffer: sp.ubo, Size: 128},
				{Binding: 1, TextureView: sp.rgbView[slotA]},
				{Binding: 2, TextureView: sp.rgbView[slotB]},
				{Binding: 3, TextureView: sp.gbView[slotA]},
				{Binding: 4, TextureView: sp.gbView[slotB]},
				{Binding: 5, Sampler: sp.linearSamp},
				{Binding: 6, Sampler: sp.nearestSamp},
			},
		})
		if err != nil {
			return nil, false
		}
		sp.pairBGs[pairKey] = bg
	}
	sp.curBG = bg
	return bg, true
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
