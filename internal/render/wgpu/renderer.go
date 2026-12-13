package wgpu

import (
	"context"
	_ "embed"
	"encoding/binary"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"visualizer/internal/render"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	_ "github.com/gogpu/wgpu/hal/allbackends"
)

//go:embed sdf.wgsl
var embeddedSDFWGSL string

// WGPURenderer implements render.Renderer using WebGPU (gogpu/wgpu).
type WGPURenderer struct {
	cfg      render.Config
	width    uint32
	height   uint32
	sdfW     uint32
	sdfH     uint32
	swapFmt  gputypes.TextureFormat
	win      *win32Window
	instance *wgpu.Instance
	adapter  *wgpu.Adapter
	device   *wgpu.Device
	queue    *wgpu.Queue
	surface  *wgpu.Surface

	fg       *FrameGraph
	governor *Governor

	// Samplers
	linearClampSampler  *wgpu.Sampler
	linearRepeatSampler *wgpu.Sampler

	// Persistent textures
	noiseTex   *wgpu.Texture
	noiseView  *wgpu.TextureView
	blueTex    *wgpu.Texture
	blueView   *wgpu.TextureView
	artTex     *wgpu.Texture
	artView    *wgpu.TextureView
	lutTex      [4]*wgpu.Texture
	lutViews    [4]*wgpu.TextureView
	activeWorld render.WorldID

	// Resolution-dependent HDR targets (RGBA16Float)
	sdfTex       *wgpu.Texture
	sdfView      *wgpu.TextureView
	historyTex   [2]*wgpu.Texture
	historyView  [2]*wgpu.TextureView
	historyIdx   int
	bloom        *bloomChain
	headlessTex  *wgpu.Texture
	headlessView *wgpu.TextureView

	// Uniform buffers (preallocated, zero per-frame allocations)
	sdfUBO       *wgpu.Buffer
	compositeUBO *wgpu.Buffer
	finishUBO    *wgpu.Buffer
	sdfData      [112]byte
	compData     [32]byte
	finishData   [48]byte

	// Bind group layouts, pipeline layouts, pipelines, and bind groups
	sdfBGL       *wgpu.BindGroupLayout
	sdfPL        *wgpu.PipelineLayout
	sdfPipe      atomic.Pointer[wgpu.RenderPipeline]
	sdfBG        *wgpu.BindGroup
	reloadNotice atomic.Bool
	stopWatcher  chan struct{}

	compBGL  *wgpu.BindGroupLayout
	compPL   *wgpu.PipelineLayout
	compPipe *wgpu.RenderPipeline
	compBG   [2]*wgpu.BindGroup // [0]: reads history[0], [1]: reads history[1]

	finishBGL      *wgpu.BindGroupLayout
	finishPL       *wgpu.PipelineLayout
	finishPipe     *wgpu.RenderPipeline
	finishPipeRGBA *wgpu.RenderPipeline   // RGBA8Unorm variant for ReadbackRGBA
	finishBG       [2][4]*wgpu.BindGroup // [historyIdx][worldID]

	// Phase 2 Chrome Colossus world state, IBL/LTC/VAT textures, meshes, storage buffers & pipelines
	worldMu    sync.RWMutex
	worldCfg   WorldConfig
	gpuCards   []GPULightCard
	director   colossusDirector
	lookDev    *lookDevControl
	prevViewProj       mat4
	havePrevVP         bool
	shadowCached       bool
	lastShadowVATV     float32
	lastShadowDissolve float32

	envTex          *wgpu.Texture
	envView         *wgpu.TextureView
	brdfTex         *wgpu.Texture
	brdfView        *wgpu.TextureView
	ltcMatTex       *wgpu.Texture
	ltcMatView      *wgpu.TextureView
	ltcMagTex       *wgpu.Texture
	ltcMagView      *wgpu.TextureView
	vatPosTex       *wgpu.Texture
	vatPosView      *wgpu.TextureView
	vatNormTex      *wgpu.Texture
	vatNormView     *wgpu.TextureView
	shadowColorTex  *wgpu.Texture
	shadowColorView *wgpu.TextureView
	shadowDepthTex  *wgpu.Texture
	shadowDepthView *wgpu.TextureView
	sceneColorTex   *wgpu.Texture
	sceneColorView  *wgpu.TextureView
	sceneDepthTex   *wgpu.Texture
	sceneDepthView  *wgpu.TextureView

	staticMeshBuf     *wgpu.Buffer
	staticVertCount   uint32
	crowdMeshBuf      *wgpu.Buffer
	crowdVertCount    uint32
	shardMeshBuf      *wgpu.Buffer
	shardVertCount    uint32
	crowdSeedsBuf     *wgpu.Buffer
	shardSeedsBuf     *wgpu.Buffer
	visibleCrowdBuf   *wgpu.Buffer
	visibleShardsBuf  *wgpu.Buffer
	crowdIndirectBuf  *wgpu.Buffer
	shardIndirectBuf  *wgpu.Buffer
	crowdResetBytes   [16]byte
	shardResetBytes   [16]byte
	crowdCount        uint32
	shardCount        uint32
	particlesBuf      *wgpu.Buffer
	surfaceTargetsBuf *wgpu.Buffer
	particleCount     uint32
	froxelVolBuf      [2]*wgpu.Buffer
	froxelIntBuf      *wgpu.Buffer
	froxelIdx         int
	colossusUBO       *wgpu.Buffer
	colossusData      [colossusUBOSize]byte

	colossusCullBGL          *wgpu.BindGroupLayout
	colossusCullPL           *wgpu.PipelineLayout
	colossusCullPipe         *wgpu.ComputePipeline
	colossusCullBG           *wgpu.BindGroup
	colossusPartBGL          *wgpu.BindGroupLayout
	colossusPartPL           *wgpu.PipelineLayout
	colossusPartPipe         *wgpu.ComputePipeline
	colossusPartBG           *wgpu.BindGroup
	colossusFroxelBGL        *wgpu.BindGroupLayout
	colossusFroxelPL         *wgpu.PipelineLayout
	colossusFroxelInjectPipe *wgpu.ComputePipeline
	colossusFroxelIntPipe    *wgpu.ComputePipeline
	colossusFroxelBG         [2]*wgpu.BindGroup
	colossusSceneBGL         *wgpu.BindGroupLayout
	colossusScenePL          *wgpu.PipelineLayout
	colossusPipes            atomic.Pointer[colossusScenePipes]
	colossusSceneBG          *wgpu.BindGroup
	colossusPostBGL          *wgpu.BindGroupLayout
	colossusPostPL           *wgpu.PipelineLayout
	colossusPostPipe         *wgpu.RenderPipeline
	colossusPostBG           *wgpu.BindGroup

	// Phase 7 Stage 4K Relightable Plate Compositor pass
	stagePlate    *stagePlateGPU
	lastPlateBG   *wgpu.BindGroup
	lastUsedPlate bool

	// Async artwork upload queue
	artMu      sync.Mutex
	pendingArt image.Image
	hasNewArt  bool

	// Frame timing ring buffer & sampling
	frameRing  [240]float64
	ringSort   [240]float64
	ringIdx    int
	ringCount  int
	p50Ms      float32
	p95Ms      float32
	p99Ms      float32
	lastSample time.Time
	lastGPUms  float32
}

// New creates a new WGPURenderer instance.
func New() *WGPURenderer {
	return &WGPURenderer{}
}

func (r *WGPURenderer) Init(cfg render.Config) error {
	if cfg.Width <= 0 {
		cfg.Width = 1280
	}
	if cfg.Height <= 0 {
		cfg.Height = 720
	}
	if cfg.Title == "" {
		cfg.Title = "Colossus Audio-Visualizer (WebGPU HDR)"
	}
	r.cfg = cfg
	r.width = uint32(cfg.Width)
	r.height = uint32(cfg.Height)
	r.fg = NewFrameGraph()
	r.governor = NewGovernor(cfg.QualityTier)

	inst, err := wgpu.CreateInstance(&wgpu.InstanceDescriptor{
		Backends: gputypes.BackendsVulkan | gputypes.BackendsDX12,
	})
	if err != nil {
		return fmt.Errorf("wgpu CreateInstance: %w", err)
	}
	r.instance = inst

	if !cfg.Headless {
		win, err := createWin32Window(cfg.Title, cfg.Width, cfg.Height)
		if err != nil {
			return fmt.Errorf("createWin32Window: %w", err)
		}
		r.win = win
		r.surface, err = inst.CreateSurfaceUnsafe(wgpu.SurfaceTargetFromWindowsHWND(win.hinstance, win.hwnd))
		if err != nil {
			return fmt.Errorf("wgpu CreateSurface(Win32): %w", err)
		}
	}

	adapter, err := inst.RequestAdapter(&wgpu.RequestAdapterOptions{
		PowerPreference:   gputypes.PowerPreferenceHighPerformance,
		CompatibleSurface: r.surface,
	})
	if err != nil {
		return fmt.Errorf("wgpu RequestAdapter: %w", err)
	}
	r.adapter = adapter

	device, err := adapter.RequestDevice(&wgpu.DeviceDescriptor{
		Label:            "ColossusWebGPUDevice",
		RequiredFeatures: gputypes.Features(gputypes.FeatureTimestampQuery),
	})
	if err != nil {
		return fmt.Errorf("wgpu RequestDevice: %w", err)
	}
	r.device = device
	r.queue = device.Queue()

	if cfg.Headless {
		r.swapFmt = gputypes.TextureFormatRGBA8Unorm
	} else {
		r.swapFmt = gputypes.TextureFormatBGRA8Unorm
		presentMode := wgpu.PresentModeFifo
		if !cfg.VSync {
			presentMode = wgpu.PresentModeImmediate
		}
		if err := r.surface.Configure(device, &wgpu.SurfaceConfiguration{
			Usage:       gputypes.TextureUsageRenderAttachment,
			Format:      r.swapFmt,
			Width:       r.width,
			Height:      r.height,
			PresentMode: presentMode,
			AlphaMode:   gputypes.CompositeAlphaModeOpaque,
		}); err != nil {
			return fmt.Errorf("surface.Configure: %w", err)
		}
	}

	if err := r.initStaticResources(); err != nil {
		return err
	}
	if err := r.initPipelines(); err != nil {
		return err
	}
	if err := r.allocateRenderTargets(r.width, r.height, r.governor.RenderScale()); err != nil {
		return err
	}

	r.stopWatcher = make(chan struct{})
	sdfPath := "shaders/sdf.wgsl"
	colossusPath := "shaders/colossus.wgsl"
	if cfg.ShaderDir != "" {
		sdfPath = filepath.Join(cfg.ShaderDir, "sdf.wgsl")
		colossusPath = filepath.Join(cfg.ShaderDir, "colossus.wgsl")
	}
	r.startSDFHotReload(sdfPath)
	r.startColossusHotReload(colossusPath)
	return nil
}

func (r *WGPURenderer) initStaticResources() error {
	var err error
	r.linearClampSampler, err = r.device.CreateSampler(&wgpu.SamplerDescriptor{
		Label:        "LinearClampSampler",
		AddressModeU: gputypes.AddressModeClampToEdge,
		AddressModeV: gputypes.AddressModeClampToEdge,
		AddressModeW: gputypes.AddressModeClampToEdge,
		MagFilter:    gputypes.FilterModeLinear,
		MinFilter:    gputypes.FilterModeLinear,
		MipmapFilter: gputypes.FilterModeLinear,
	})
	if err != nil {
		return err
	}

	r.linearRepeatSampler, err = r.device.CreateSampler(&wgpu.SamplerDescriptor{
		Label:        "LinearRepeatSampler",
		AddressModeU: gputypes.AddressModeRepeat,
		AddressModeV: gputypes.AddressModeRepeat,
		AddressModeW: gputypes.AddressModeRepeat,
		MagFilter:    gputypes.FilterModeLinear,
		MinFilter:    gputypes.FilterModeLinear,
		MipmapFilter: gputypes.FilterModeLinear,
	})
	if err != nil {
		return err
	}

	r.noiseTex, r.noiseView, err = createTiling3DNoiseTexture(r.device, r.queue)
	if err != nil {
		return err
	}
	r.blueTex, r.blueView, err = createBlueNoiseTexture(r.device, r.queue)
	if err != nil {
		return err
	}

	// Precompute 33^3 RGBA16F 3D LUTs for all four worlds (including Chrome Colossus)
	for w := render.WorldMonolith; w <= render.WorldChromeColossus; w++ {
		r.lutTex[w], r.lutViews[w], err = createWorld3DLUT(r.device, r.queue, w)
		if err != nil {
			return err
		}
	}

	// 256x256 Album Artwork Texture
	r.artTex, err = r.device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "AlbumArtwork256",
		Size:          wgpu.Extent3D{Width: 256, Height: 256, DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        gputypes.TextureFormatRGBA8Unorm,
		Usage:         gputypes.TextureUsageTextureBinding | gputypes.TextureUsageCopyDst,
	})
	if err != nil {
		return err
	}
	r.artView, err = r.device.CreateTextureView(r.artTex, nil)
	if err != nil {
		return err
	}
	if err := uploadArtworkTexture(r.device, r.queue, r.artTex, nil); err != nil {
		return err
	}

	// Preallocate UBOs
	r.sdfUBO, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "SDFUniformsUBO",
		Size:  128,
		Usage: gputypes.BufferUsageUniform | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return err
	}
	r.compositeUBO, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "CompositeUBO",
		Size:  32,
		Usage: gputypes.BufferUsageUniform | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return err
	}
	r.finishUBO, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "FinishUBO",
		Size:  48,
		Usage: gputypes.BufferUsageUniform | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return err
	}
	return r.initColossusResources()
}

func (r *WGPURenderer) buildSDFPipeline(wgslSrc string) (*wgpu.RenderPipeline, error) {
	mod, err := compileWGSL(r.device, "SDFShader", wgslSrc)
	if err != nil {
		return nil, err
	}
	pipe, err := r.device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "SDFRaymarchPipeline",
		Layout: r.sdfPL,
		Vertex: wgpu.VertexState{
			Module:     mod,
			EntryPoint: "vs_sdf",
		},
		Fragment: &wgpu.FragmentState{
			Module:     mod,
			EntryPoint: "fs_sdf",
			Targets: []gputypes.ColorTargetState{
				{
					Format:    gputypes.TextureFormatRGBA16Float,
					WriteMask: gputypes.ColorWriteMaskAll,
				},
			},
		},
		Primitive: gputypes.PrimitiveState{
			Topology: gputypes.PrimitiveTopologyTriangleList,
		},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	if err != nil {
		mod.Release()
		return nil, err
	}
	return pipe, nil
}

func (r *WGPURenderer) initPipelines() error {
	var err error
	r.sdfBGL, err = r.device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "SDFBGL",
		Entries: []gputypes.BindGroupLayoutEntry{
			{
				Binding:    0,
				Visibility: gputypes.ShaderStageFragment,
				Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform},
			},
			{
				Binding:    1,
				Visibility: gputypes.ShaderStageFragment,
				Texture: &gputypes.TextureBindingLayout{
					SampleType:    gputypes.TextureSampleTypeFloat,
					ViewDimension: gputypes.TextureViewDimension3D,
				},
			},
			{
				Binding:    2,
				Visibility: gputypes.ShaderStageFragment,
				Sampler:    &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering},
			},
			{
				Binding:    3,
				Visibility: gputypes.ShaderStageFragment,
				Texture: &gputypes.TextureBindingLayout{
					SampleType:    gputypes.TextureSampleTypeFloat,
					ViewDimension: gputypes.TextureViewDimension2D,
				},
			},
			{
				Binding:    4,
				Visibility: gputypes.ShaderStageFragment,
				Sampler:    &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering},
			},
		},
	})
	if err != nil {
		return err
	}
	r.sdfPL, err = r.device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "SDFPL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{r.sdfBGL},
	})
	if err != nil {
		return err
	}

	sdfSrc := embeddedSDFWGSL
	if disk, err := os.ReadFile("shaders/sdf.wgsl"); err == nil && len(disk) > 0 {
		sdfSrc = string(disk)
	}
	sdfPipe, err := r.buildSDFPipeline(sdfSrc)
	if err != nil {
		return err
	}
	r.sdfPipe.Store(sdfPipe)

	r.sdfBG, err = r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:  "SDFBG",
		Layout: r.sdfBGL,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: r.sdfUBO, Size: 112},
			{Binding: 1, TextureView: r.noiseView},
			{Binding: 2, Sampler: r.linearRepeatSampler},
			{Binding: 3, TextureView: r.artView},
			{Binding: 4, Sampler: r.linearClampSampler},
		},
	})
	if err != nil {
		return err
	}

	// Composite / TAAU pipeline
	r.compBGL, err = r.device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "CompositeBGL",
		Entries: []gputypes.BindGroupLayoutEntry{
			{
				Binding:    0,
				Visibility: gputypes.ShaderStageFragment,
				Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform},
			},
			{
				Binding:    1,
				Visibility: gputypes.ShaderStageFragment,
				Texture: &gputypes.TextureBindingLayout{
					SampleType:    gputypes.TextureSampleTypeFloat,
					ViewDimension: gputypes.TextureViewDimension2D,
				},
			},
			{
				Binding:    2,
				Visibility: gputypes.ShaderStageFragment,
				Texture: &gputypes.TextureBindingLayout{
					SampleType:    gputypes.TextureSampleTypeFloat,
					ViewDimension: gputypes.TextureViewDimension2D,
				},
			},
			{
				Binding:    3,
				Visibility: gputypes.ShaderStageFragment,
				Sampler:    &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering},
			},
		},
	})
	if err != nil {
		return err
	}
	r.compPL, err = r.device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "CompositePL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{r.compBGL},
	})
	if err != nil {
		return err
	}
	compMod, err := compileWGSL(r.device, "CompositeShader", compositeWGSL)
	if err != nil {
		return err
	}
	r.compPipe, err = r.device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "CompositePipeline",
		Layout: r.compPL,
		Vertex: wgpu.VertexState{
			Module:     compMod,
			EntryPoint: "vs_fullscreen",
		},
		Fragment: &wgpu.FragmentState{
			Module:     compMod,
			EntryPoint: "fs_composite",
			Targets: []gputypes.ColorTargetState{
				{
					Format:    gputypes.TextureFormatRGBA16Float,
					WriteMask: gputypes.ColorWriteMaskAll,
				},
			},
		},
		Primitive: gputypes.PrimitiveState{
			Topology: gputypes.PrimitiveTopologyTriangleList,
		},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	if err != nil {
		return err
	}

	// Bloom chain
	r.bloom, err = newBloomChain(r.device)
	if err != nil {
		return err
	}

	// Finish pipeline
	r.finishBGL, err = r.device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "FinishBGL",
		Entries: []gputypes.BindGroupLayoutEntry{
			{
				Binding:    0,
				Visibility: gputypes.ShaderStageFragment,
				Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform},
			},
			{
				Binding:    1,
				Visibility: gputypes.ShaderStageFragment,
				Texture: &gputypes.TextureBindingLayout{
					SampleType:    gputypes.TextureSampleTypeFloat,
					ViewDimension: gputypes.TextureViewDimension2D,
				},
			},
			{
				Binding:    2,
				Visibility: gputypes.ShaderStageFragment,
				Texture: &gputypes.TextureBindingLayout{
					SampleType:    gputypes.TextureSampleTypeFloat,
					ViewDimension: gputypes.TextureViewDimension2D,
				},
			},
			{
				Binding:    3,
				Visibility: gputypes.ShaderStageFragment,
				Texture: &gputypes.TextureBindingLayout{
					SampleType:    gputypes.TextureSampleTypeFloat,
					ViewDimension: gputypes.TextureViewDimension3D,
				},
			},
			{
				Binding:    4,
				Visibility: gputypes.ShaderStageFragment,
				Texture: &gputypes.TextureBindingLayout{
					SampleType:    gputypes.TextureSampleTypeFloat,
					ViewDimension: gputypes.TextureViewDimension2D,
				},
			},
			{
				Binding:    5,
				Visibility: gputypes.ShaderStageFragment,
				Sampler:    &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering},
			},
		},
	})
	if err != nil {
		return err
	}
	r.finishPL, err = r.device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "FinishPL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{r.finishBGL},
	})
	if err != nil {
		return err
	}
	finishMod, err := compileWGSL(r.device, "FinishShader", finishWGSL)
	if err != nil {
		return err
	}
	r.finishPipe, err = r.device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "FinishPipeline",
		Layout: r.finishPL,
		Vertex: wgpu.VertexState{
			Module:     finishMod,
			EntryPoint: "vs_finish",
		},
		Fragment: &wgpu.FragmentState{
			Module:     finishMod,
			EntryPoint: "fs_finish",
			Targets: []gputypes.ColorTargetState{
				{
					Format:    r.swapFmt,
					WriteMask: gputypes.ColorWriteMaskAll,
				},
			},
		},
		Primitive: gputypes.PrimitiveState{
			Topology: gputypes.PrimitiveTopologyTriangleList,
		},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	if err != nil {
		return err
	}

	r.finishPipeRGBA, err = r.device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "FinishPipelineRGBA8",
		Layout: r.finishPL,
		Vertex: wgpu.VertexState{
			Module:     finishMod,
			EntryPoint: "vs_finish",
		},
		Fragment: &wgpu.FragmentState{
			Module:     finishMod,
			EntryPoint: "fs_finish",
			Targets: []gputypes.ColorTargetState{
				{
					Format:    gputypes.TextureFormatRGBA8Unorm,
					WriteMask: gputypes.ColorWriteMaskAll,
				},
			},
		},
		Primitive: gputypes.PrimitiveState{
			Topology: gputypes.PrimitiveTopologyTriangleList,
		},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	if err != nil {
		return err
	}
	if err := r.initStagePlatePass(); err != nil {
		return err
	}
	return r.initColossusPipelines()
}

func (r *WGPURenderer) allocateRenderTargets(width, height uint32, scale float32) error {
	sdfW := uint32(math.Max(1, math.Round(float64(width)*float64(scale))))
	sdfH := uint32(math.Max(1, math.Round(float64(height)*float64(scale))))

	fullChanged := (r.historyTex[0] == nil || width != r.width || height != r.height)
	sdfChanged := (r.sdfTex == nil || sdfW != r.sdfW || sdfH != r.sdfH)

	r.width = width
	r.height = height
	r.sdfW = sdfW
	r.sdfH = sdfH

	if sdfChanged {
		if r.sdfView != nil {
			r.sdfView.Release()
		}
		if r.sdfTex != nil {
			r.sdfTex.Release()
		}
		var err error
		r.sdfTex, err = r.device.CreateTexture(&wgpu.TextureDescriptor{
			Label:         "SDFHalfHDR",
			Size:          wgpu.Extent3D{Width: sdfW, Height: sdfH, DepthOrArrayLayers: 1},
			MipLevelCount: 1,
			SampleCount:   1,
			Dimension:     gputypes.TextureDimension2D,
			Format:        gputypes.TextureFormatRGBA16Float,
			Usage:         gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageTextureBinding,
		})
		if err != nil {
			return err
		}
		r.sdfView, err = r.device.CreateTextureView(r.sdfTex, nil)
		if err != nil {
			return err
		}
		if err := r.allocateColossusTargets(sdfW, sdfH); err != nil {
			return err
		}
	}

	if fullChanged {
		for i := 0; i < 2; i++ {
			if r.historyView[i] != nil {
				r.historyView[i].Release()
			}
			if r.historyTex[i] != nil {
				r.historyTex[i].Release()
			}
			var err error
			r.historyTex[i], err = r.device.CreateTexture(&wgpu.TextureDescriptor{
				Label:         "HistorySceneHDR",
				Size:          wgpu.Extent3D{Width: width, Height: height, DepthOrArrayLayers: 1},
				MipLevelCount: 1,
				SampleCount:   1,
				Dimension:     gputypes.TextureDimension2D,
				Format:        gputypes.TextureFormatRGBA16Float,
				Usage:         gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageTextureBinding,
			})
			if err != nil {
				return err
			}
			r.historyView[i], err = r.device.CreateTextureView(r.historyTex[i], nil)
			if err != nil {
				return err
			}
		}

		if err := r.bloom.allocateTargets(r.device, r.queue, r.historyView, r.linearClampSampler, width, height); err != nil {
			return err
		}

		if r.cfg.Headless {
			if r.headlessView != nil {
				r.headlessView.Release()
			}
			if r.headlessTex != nil {
				r.headlessTex.Release()
			}
			var err error
			r.headlessTex, err = r.device.CreateTexture(&wgpu.TextureDescriptor{
				Label:         "HeadlessSwapRGBA8",
				Size:          wgpu.Extent3D{Width: width, Height: height, DepthOrArrayLayers: 1},
				MipLevelCount: 1,
				SampleCount:   1,
				Dimension:     gputypes.TextureDimension2D,
				Format:        r.swapFmt,
				Usage:         gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageCopySrc,
			})
			if err != nil {
				return err
			}
			r.headlessView, err = r.device.CreateTextureView(r.headlessTex, nil)
			if err != nil {
				return err
			}
		}
	}

	// Rebuild Composite and Finish bind groups
	for i := 0; i < 2; i++ {
		if r.compBG[i] != nil {
			r.compBG[i].Release()
		}
		var err error
		r.compBG[i], err = r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
			Label:  "CompositeBG",
			Layout: r.compBGL,
			Entries: []wgpu.BindGroupEntry{
				{Binding: 0, Buffer: r.compositeUBO, Size: 32},
				{Binding: 1, TextureView: r.sdfView},
				{Binding: 2, TextureView: r.historyView[i]},
				{Binding: 3, Sampler: r.linearClampSampler},
			},
		})
		if err != nil {
			return err
		}

		for w := render.WorldMonolith; w <= render.WorldChromeColossus; w++ {
			if r.finishBG[i][w] != nil {
				r.finishBG[i][w].Release()
			}
			r.finishBG[i][w], err = r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
				Label:  "FinishBG",
				Layout: r.finishBGL,
				Entries: []wgpu.BindGroupEntry{
					{Binding: 0, Buffer: r.finishUBO, Size: 48},
					{Binding: 1, TextureView: r.historyView[i]},
					{Binding: 2, TextureView: r.bloom.mipViews[0]},
					{Binding: 3, TextureView: r.lutViews[w]},
					{Binding: 4, TextureView: r.blueView},
					{Binding: 5, Sampler: r.linearClampSampler},
				},
			})
			if err != nil {
				return err
			}
		}
	}

	return nil
}

func (r *WGPURenderer) startSDFHotReload(sdfPath string) {
	info, err := os.Stat(sdfPath)
	var lastMod time.Time
	if err == nil {
		lastMod = info.ModTime()
	}

	go func() {
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-r.stopWatcher:
				return
			case <-ticker.C:
				st, err := os.Stat(sdfPath)
				if err != nil || !st.ModTime().After(lastMod) {
					continue
				}
				lastMod = st.ModTime()
				srcBytes, err := os.ReadFile(sdfPath)
				if err != nil || len(srcBytes) == 0 {
					continue
				}
				nextPipe, err := r.buildSDFPipeline(string(srcBytes))
				if err != nil {
					continue
				}
				r.sdfPipe.Store(nextPipe)
				r.reloadNotice.Store(true)
			}
		}
	}()
}

// Load uploads a new artwork image asynchronously onto the GPU on the next frame prelude.
func (r *WGPURenderer) Load(_ context.Context, a render.AssetRef) error {
	if a.Image == nil {
		return nil
	}
	r.artMu.Lock()
	r.pendingArt = a.Image
	r.hasNewArt = true
	r.artMu.Unlock()
	return nil
}

// Prewarm ensures pipelines and LUTs for the given world are ready before a cut.
func (r *WGPURenderer) Prewarm(_ render.WorldID) error {
	return nil
}

func (r *WGPURenderer) PollInput() render.InputEvents {
	if r.win == nil {
		return render.InputEvents{}
	}
	return r.win.pollInput()
}

func (r *WGPURenderer) SetWindowTitle(title string) {
	if r.win != nil {
		r.win.setTitle(title)
	}
}

func (r *WGPURenderer) updateUniforms(f *render.Frame) {
	// SDFUniforms (112 bytes)
	putF32 := func(b []byte, off int, v float32) {
		binary.LittleEndian.PutUint32(b[off:], math.Float32bits(v))
	}
	putF32(r.sdfData[:], 0, float32(r.sdfW))
	putF32(r.sdfData[:], 4, float32(r.sdfH))
	putF32(r.sdfData[:], 8, f.Time)
	putF32(r.sdfData[:], 12, f.Evolution)

	putF32(r.sdfData[:], 16, f.Features.Bass)
	putF32(r.sdfData[:], 20, f.Features.Mid)
	putF32(r.sdfData[:], 24, f.Features.Treble)
	putF32(r.sdfData[:], 28, f.Features.Onset)

	putF32(r.sdfData[:], 32, f.SmoothBass)
	putF32(r.sdfData[:], 36, f.SmoothMid)
	putF32(r.sdfData[:], 40, f.SmoothTreble)
	putF32(r.sdfData[:], 44, f.Clock.BeatPhase)

	putF32(r.sdfData[:], 48, float32(f.ActiveAct))
	putF32(r.sdfData[:], 52, float32(f.Clock.Bar))
	putF32(r.sdfData[:], 56, f.HueOffset)
	putF32(r.sdfData[:], 60, float32(f.GeoMode))

	putF32(r.sdfData[:], 64, f.ArtFeatures.DominantColors[0][0])
	putF32(r.sdfData[:], 68, f.ArtFeatures.DominantColors[0][1])
	putF32(r.sdfData[:], 72, f.ArtFeatures.DominantColors[0][2])
	putF32(r.sdfData[:], 76, f.ArtFeatures.Brightness)

	putF32(r.sdfData[:], 80, f.ArtFeatures.DominantColors[1][0])
	putF32(r.sdfData[:], 84, f.ArtFeatures.DominantColors[1][1])
	putF32(r.sdfData[:], 88, f.ArtFeatures.DominantColors[1][2])
	putF32(r.sdfData[:], 92, f.ArtFeatures.Warmth)

	putF32(r.sdfData[:], 96, f.ArtFeatures.DominantColors[2][0])
	putF32(r.sdfData[:], 100, f.ArtFeatures.DominantColors[2][1])
	putF32(r.sdfData[:], 104, f.ArtFeatures.DominantColors[2][2])
	putF32(r.sdfData[:], 108, f.ArtFeatures.Complexity)
	_ = r.queue.WriteBuffer(r.sdfUBO, 0, r.sdfData[:])

	// CompositeParams (32 bytes)
	temporalAlpha := float32(0.18)
	if f.FrameIndex == 0 || (r.sdfW == r.width && r.sdfH == r.height) {
		temporalAlpha = 1.0
	}
	transProg := f.TransitionProgress
	if transProg <= 0 {
		transProg = 1.0
	}
	putF32(r.compData[:], 0, 1.0/float32(r.sdfW))
	putF32(r.compData[:], 4, 1.0/float32(r.sdfH))
	putF32(r.compData[:], 8, temporalAlpha)
	putF32(r.compData[:], 12, transProg)
	putF32(r.compData[:], 16, float32(f.TransitionKind))
	putF32(r.compData[:], 20, f.Time)
	_ = r.queue.WriteBuffer(r.compositeUBO, 0, r.compData[:])

	// FinishParams (48 bytes)
	testPattern := f.TestPattern
	if testPattern == "" {
		testPattern = r.cfg.TestPattern
	}
	testMode := float32(0.0)
	if testPattern == "ramp" {
		testMode = 1.0
	}
	showHUD := float32(0.0)
	if f.ShowHUD {
		showHUD = 1.0
	}
	exposure := float32(1.15)
	bloomStrength := 0.065 + f.SmoothBass*0.025
	if f.ActiveAct == render.WorldChromeColossus {
		exposure, bloomStrength = r.updateColossusUniforms(f)
	}
	putF32(r.finishData[:], 0, float32(r.width))
	putF32(r.finishData[:], 4, float32(r.height))
	putF32(r.finishData[:], 8, f.Time)
	putF32(r.finishData[:], 12, float32(f.FrameIndex))
	putF32(r.finishData[:], 16, exposure)                           // exposure
	putF32(r.finishData[:], 20, bloomStrength)                      // energy-conserving bloomStrength
	putF32(r.finishData[:], 24, 0.0008+f.Features.Onset*0.0006)     // chromAb <= 0.14%
	putF32(r.finishData[:], 28, 0.012)                              // grainStrength
	putF32(r.finishData[:], 32, testMode)                           // testMode
	putF32(r.finishData[:], 36, showHUD)                            // showHUD
	putF32(r.finishData[:], 40, f.Clock.BeatPhase)                  // beatPhase
	putF32(r.finishData[:], 44, r.governor.RenderScale())           // renderScale
	_ = r.queue.WriteBuffer(r.finishUBO, 0, r.finishData[:])
}

func (r *WGPURenderer) Draw(f *render.Frame) (render.Stats, error) {
	frameQPC := qpcNow()
	now := time.Now()

	// Process any pending async artwork upload
	r.artMu.Lock()
	if r.hasNewArt {
		img := r.pendingArt
		r.pendingArt = nil
		r.hasNewArt = false
		r.artMu.Unlock()
		_ = uploadArtworkTexture(r.device, r.queue, r.artTex, img)
	} else {
		r.artMu.Unlock()
	}

	r.updateUniforms(f)

	var surfTex *wgpu.SurfaceTexture
	var swapView *wgpu.TextureView
	if r.cfg.Headless {
		swapView = r.headlessView
	} else {
		var err error
		surfTex, _, err = r.surface.GetCurrentTexture()
		if err != nil {
			return render.Stats{}, err
		}
		swapView, err = surfTex.CreateView(nil)
		if err != nil {
			return render.Stats{}, err
		}
	}

	prevHist := r.historyIdx
	currHist := 1 - r.historyIdx
	r.historyIdx = currHist

	world := f.ActiveAct
	if world < 0 || world > render.WorldChromeColossus {
		world = render.WorldMonolith
	}
	r.activeWorld = world

	// Build FrameGraph (sdf/colossus -> composite -> bloom -> finish -> swapchain)
	r.fg.Reset()
	if plateBG, ok := r.prepareStagePlateForFrame(f); ok {
		r.lastPlateBG = plateBG
		r.lastUsedPlate = true
		r.fg.AddPass(PassNode{
			Name:    "stage_plate",
			Outputs: []string{"swapchain"},
			Record: func(enc *wgpu.CommandEncoder) error {
				rp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
					Label: "StagePlateCompPass",
					ColorAttachments: []wgpu.RenderPassColorAttachment{
						{
							View:    swapView,
							LoadOp:  gputypes.LoadOpClear,
							StoreOp: gputypes.StoreOpStore,
						},
					},
				})
				if err != nil {
					return err
				}
				rp.SetPipeline(r.stagePlate.pipeSwap)
				rp.SetBindGroup(0, plateBG, nil)
				rp.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
				return rp.End()
			},
		})
	} else {
		r.lastUsedPlate = false
		r.lastPlateBG = nil
		r.fg.SetResource("noise_3d", r.noiseView)
		r.fg.SetResource("art_2d", r.artView)
		r.fg.SetResource("history_prev", r.historyView[prevHist])
		r.fg.SetResource("world_lut_3d", r.lutViews[world])
		r.fg.SetResource("blue_noise_2d", r.blueView)

		if world == render.WorldChromeColossus {
			r.addColossusPasses()
		} else {
			sdfPipe := r.sdfPipe.Load()
			r.fg.AddPass(PassNode{
				Name:    "sdf",
				Inputs:  []string{"noise_3d", "art_2d"},
				Outputs: []string{"sdf_half"},
				Record: func(enc *wgpu.CommandEncoder) error {
					rp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
						Label: "SDFHalfResPass",
						ColorAttachments: []wgpu.RenderPassColorAttachment{
							{
								View:    r.sdfView,
								LoadOp:  gputypes.LoadOpClear,
								StoreOp: gputypes.StoreOpStore,
							},
						},
					})
					if err != nil {
						return err
					}
					rp.SetPipeline(sdfPipe)
					rp.SetBindGroup(0, r.sdfBG, nil)
					rp.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
					if err := rp.End(); err != nil {
						return err
					}
					transitionGeneralToSampled(enc, r.sdfTex)
					return nil
				},
			})
		}

		r.fg.AddPass(PassNode{
			Name:    "composite",
			Inputs:  []string{"sdf_half", "history_prev"},
			Outputs: []string{"history_curr"},
			Record: func(enc *wgpu.CommandEncoder) error {
				rp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
					Label: "CompositeTAAUPass",
					ColorAttachments: []wgpu.RenderPassColorAttachment{
						{
							View:    r.historyView[currHist],
							LoadOp:  gputypes.LoadOpClear,
							StoreOp: gputypes.StoreOpStore,
						},
					},
				})
				if err != nil {
					return err
				}
				rp.SetPipeline(r.compPipe)
				rp.SetBindGroup(0, r.compBG[prevHist], nil)
				rp.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
				if err := rp.End(); err != nil {
					return err
				}
				transitionGeneralToSampled(enc, r.historyTex[currHist])
				return nil
			},
		})

		r.fg.AddPass(PassNode{
			Name:    "bloom",
			Inputs:  []string{"history_curr"},
			Outputs: []string{"bloom_mip_0"},
			Record: func(enc *wgpu.CommandEncoder) error {
				return r.bloom.record(enc, currHist)
			},
		})

		r.fg.AddPass(PassNode{
			Name:    "finish",
			Inputs:  []string{"history_curr", "bloom_mip_0", "world_lut_3d", "blue_noise_2d"},
			Outputs: []string{"swapchain"},
			Record: func(enc *wgpu.CommandEncoder) error {
				rp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
					Label: "FinishPass",
					ColorAttachments: []wgpu.RenderPassColorAttachment{
						{
							View:    swapView,
							LoadOp:  gputypes.LoadOpClear,
							StoreOp: gputypes.StoreOpStore,
						},
					},
				})
				if err != nil {
					return err
				}
				rp.SetPipeline(r.finishPipe)
				rp.SetBindGroup(0, r.finishBG[currHist][world], nil)
				rp.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
				return rp.End()
			},
		})
	}

	if err := r.fg.Validate(); err != nil {
		if !r.cfg.Headless {
			swapView.Release()
		}
		return render.Stats{}, err
	}

	sampleGPU := now.Sub(r.lastSample) >= time.Second || r.lastSample.IsZero()
	if sampleGPU {
		r.lastSample = now
	}
	gpuMs, err := r.fg.Execute(r.device, r.queue, sampleGPU)
	if err != nil {
		if !r.cfg.Headless {
			swapView.Release()
		}
		return render.Stats{}, err
	}
	if !r.cfg.Headless {
		_ = r.surface.Present(surfTex)
		swapView.Release()
	}

	frameMs := qpcSinceMs(frameQPC)
	if sampleGPU && gpuMs > 0 {
		r.lastGPUms = gpuMs
	}

	// Update frame percentile ring buffer
	r.frameRing[r.ringIdx] = frameMs
	r.ringIdx = (r.ringIdx + 1) % len(r.frameRing)
	if r.ringCount < len(r.frameRing) {
		r.ringCount++
	}
	if f.FrameIndex%15 == 0 && r.ringCount > 0 {
		copy(r.ringSort[:r.ringCount], r.frameRing[:r.ringCount])
		sub := r.ringSort[:r.ringCount]
		sort.Float64s(sub)
		r.p50Ms = float32(sub[len(sub)*50/100])
		r.p95Ms = float32(sub[len(sub)*95/100])
		r.p99Ms = float32(sub[len(sub)*99/100])
	}

	// Budget governor check using actual GPU pass time (never VSync wall-clock wait)
	if r.lastGPUms > 0 && r.governor.Observe(r.lastGPUms, f.DT) {
		_ = r.allocateRenderTargets(r.width, r.height, r.governor.RenderScale())
	}

	reloaded := r.reloadNotice.Swap(false)

	return render.Stats{
		GPUms:       r.fg.Timings(),
		TotalGPUms:  r.lastGPUms,
		FrameMs:     float32(frameMs),
		P50Ms:       r.p50Ms,
		P95Ms:       r.p95Ms,
		P99Ms:       r.p99Ms,
		RenderScale: r.governor.RenderScale(),
		QualityTier: string(r.governor.Tier()),
		HotReloaded: reloaded,
	}, nil
}

// ReadbackRGBA renders the current Finish pass into an RGBA8Unorm offscreen texture
// and reads the pixels back to CPU memory for verification tests and screenshots.
func (r *WGPURenderer) ReadbackRGBA() ([]byte, int, int, error) {
	w, h := r.width, r.height
	bytesPerRow := (w*4 + 255) &^ 255
	bufSize := uint64(bytesPerRow * h)

	tex, err := r.device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "ReadbackRGBA8Tex",
		Size:          wgpu.Extent3D{Width: w, Height: h, DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        gputypes.TextureFormatRGBA8Unorm,
		Usage:         gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageCopySrc,
	})
	if err != nil {
		return nil, 0, 0, err
	}
	defer tex.Release()

	view, err := r.device.CreateTextureView(tex, nil)
	if err != nil {
		return nil, 0, 0, err
	}
	defer view.Release()

	buf, err := r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ReadbackStagingBuf",
		Size:  bufSize,
		Usage: gputypes.BufferUsageCopyDst | gputypes.BufferUsageMapRead,
	})
	if err != nil {
		return nil, 0, 0, err
	}
	defer buf.Release()

	r.queue.SetSwapchainSuppressed(true)
	defer r.queue.SetSwapchainSuppressed(false)

	enc, err := r.device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "ReadbackEnc"})
	if err != nil {
		return nil, 0, 0, err
	}
	rp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
		Label: "ReadbackFinishPass",
		ColorAttachments: []wgpu.RenderPassColorAttachment{
			{
				View:    view,
				LoadOp:  gputypes.LoadOpClear,
				StoreOp: gputypes.StoreOpStore,
			},
		},
	})
	if err != nil {
		return nil, 0, 0, err
	}
	if r.lastUsedPlate && r.lastPlateBG != nil && r.stagePlate != nil {
		rp.SetPipeline(r.stagePlate.pipeRGBA)
		rp.SetBindGroup(0, r.lastPlateBG, nil)
	} else {
		rp.SetPipeline(r.finishPipeRGBA)
		rp.SetBindGroup(0, r.finishBG[r.historyIdx][r.activeWorld], nil)
	}
	rp.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
	_ = rp.End()

	enc.TransitionTextures([]wgpu.TextureBarrier{
		{
			Texture: tex,
			Usage: wgpu.TextureUsageTransition{
				OldUsage: gputypes.TextureUsageRenderAttachment,
				NewUsage: gputypes.TextureUsageCopySrc,
			},
		},
	})

	enc.CopyTextureToBuffer(tex, buf, []wgpu.BufferTextureCopy{
		{
			BufferLayout: wgpu.ImageDataLayout{
				Offset:       0,
				BytesPerRow:  bytesPerRow,
				RowsPerImage: h,
			},
			TextureBase: wgpu.ImageCopyTexture{
				Texture:  tex,
				MipLevel: 0,
			},
			Size: wgpu.Extent3D{Width: w, Height: h, DepthOrArrayLayers: 1},
		},
	})

	cb, err := enc.Finish()
	if err != nil {
		return nil, 0, 0, err
	}
	if _, err := r.queue.Submit(cb); err != nil {
		return nil, 0, 0, err
	}
	_ = r.device.WaitIdle()

	if err := buf.Map(context.Background(), wgpu.MapModeRead, 0, bufSize); err != nil {
		return nil, 0, 0, err
	}
	defer buf.Unmap()

	rng, err := buf.MappedRange(0, bufSize)
	if err != nil {
		return nil, 0, 0, err
	}
	raw := rng.Bytes()

	out := make([]byte, int(w*h*4))
	for y := uint32(0); y < h; y++ {
		srcOff := y * bytesPerRow
		dstOff := y * w * 4
		copy(out[dstOff:dstOff+w*4], raw[srcOff:srcOff+w*4])
	}
	return out, int(w), int(h), nil
}

func (r *WGPURenderer) Resize(w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	if uint32(w) == r.width && uint32(h) == r.height {
		return
	}
	_ = r.device.WaitIdle()
	if !r.cfg.Headless && r.surface != nil {
		_ = r.surface.Configure(r.device, &wgpu.SurfaceConfiguration{
			Usage:       gputypes.TextureUsageRenderAttachment,
			Format:      r.swapFmt,
			Width:       uint32(w),
			Height:      uint32(h),
			PresentMode: wgpu.PresentModeFifo,
			AlphaMode:   gputypes.CompositeAlphaModeOpaque,
		})
	}
	_ = r.allocateRenderTargets(uint32(w), uint32(h), r.governor.RenderScale())
}

func (r *WGPURenderer) Close() {
	if r.stopWatcher != nil {
		close(r.stopWatcher)
		r.stopWatcher = nil
	}
	if r.device != nil {
		_ = r.device.WaitIdle()
	}
	if r.sdfBG != nil {
		r.sdfBG.Release()
		r.sdfBG = nil
	}
	for i := 0; i < 2; i++ {
		if r.compBG[i] != nil {
			r.compBG[i].Release()
			r.compBG[i] = nil
		}
		for w := render.WorldMonolith; w <= render.WorldChromeColossus; w++ {
			if r.finishBG[i][w] != nil {
				r.finishBG[i][w].Release()
				r.finishBG[i][w] = nil
			}
		}
		if r.historyView[i] != nil {
			r.historyView[i].Release()
			r.historyView[i] = nil
		}
		if r.historyTex[i] != nil {
			r.historyTex[i].Release()
			r.historyTex[i] = nil
		}
	}
	r.releaseColossusResources()
	if r.stagePlate != nil {
		r.stagePlate.release()
		r.stagePlate = nil
	}
	if r.sdfUBO != nil {
		r.sdfUBO.Release()
		r.sdfUBO = nil
	}
	if r.compositeUBO != nil {
		r.compositeUBO.Release()
		r.compositeUBO = nil
	}
	if r.finishUBO != nil {
		r.finishUBO.Release()
		r.finishUBO = nil
	}
	if r.sdfView != nil {
		r.sdfView.Release()
		r.sdfView = nil
	}
	if r.sdfTex != nil {
		r.sdfTex.Release()
		r.sdfTex = nil
	}
	if r.headlessView != nil {
		r.headlessView.Release()
		r.headlessView = nil
	}
	if r.headlessTex != nil {
		r.headlessTex.Release()
		r.headlessTex = nil
	}
	if r.noiseView != nil {
		r.noiseView.Release()
		r.noiseView = nil
	}
	if r.noiseTex != nil {
		r.noiseTex.Release()
		r.noiseTex = nil
	}
	if r.blueView != nil {
		r.blueView.Release()
		r.blueView = nil
	}
	if r.blueTex != nil {
		r.blueTex.Release()
		r.blueTex = nil
	}
	if r.artView != nil {
		r.artView.Release()
		r.artView = nil
	}
	if r.artTex != nil {
		r.artTex.Release()
		r.artTex = nil
	}
	for w := render.WorldMonolith; w <= render.WorldChromeColossus; w++ {
		if r.lutViews[w] != nil {
			r.lutViews[w].Release()
			r.lutViews[w] = nil
		}
		if r.lutTex[w] != nil {
			r.lutTex[w].Release()
			r.lutTex[w] = nil
		}
	}
	if r.bloom != nil {
		r.bloom.releaseTargets()
	}
	if r.surface != nil {
		r.surface.Release()
		r.surface = nil
	}
	if r.device != nil {
		r.device.Release()
		r.device = nil
	}
	if r.adapter != nil {
		r.adapter.Release()
		r.adapter = nil
	}
	if r.instance != nil {
		r.instance.Release()
		r.instance = nil
	}
	if r.win != nil {
		r.win.destroy()
		r.win = nil
	}
}
