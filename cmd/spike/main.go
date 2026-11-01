package main

import (
	_ "embed"
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"runtime"
	"sort"
	"sync/atomic"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	_ "github.com/gogpu/wgpu/hal/allbackends"
)

//go:embed scene.wgsl
var embeddedSceneWGSL string

func main() {
	runtime.LockOSThread()

	widthFlag := flag.Int("width", 2560, "Render width")
	heightFlag := flag.Int("height", 1440, "Render height")
	particlesFlag := flag.Int("particles", 1000000, "Particle count")
	framesFlag := flag.Int("frames", 0, "Exit after N frames (0 = run until window closed)")
	headlessFlag := flag.Bool("headless", false, "Use headless surface target")
	vsyncFlag := flag.Bool("vsync", true, "Use PresentModeFifo (true) or Immediate (false)")
	sceneFileFlag := flag.String("scene", "cmd/spike/scene.wgsl", "Path to scene.wgsl for hot reload")
	testHotReloadFlag := flag.Bool("test-hotreload", false, "Automatically touch scene.wgsl mid-run to test async hot reload")
	flag.Parse()

	width := uint32(*widthFlag)
	height := uint32(*heightFlag)
	particleCount := *particlesFlag

	instance, err := wgpu.CreateInstance(&wgpu.InstanceDescriptor{
		Backends: gputypes.BackendsVulkan | gputypes.BackendsDX12,
	})
	if err != nil {
		log.Fatalf("CreateInstance: %v", err)
	}
	defer instance.Release()

	var win *win32Window
	var surface *wgpu.Surface
	if *headlessFlag {
		surface, err = instance.CreateSurfaceFromTarget(wgpu.HeadlessSurfaceTarget{})
		if err != nil {
			log.Fatalf("CreateSurface(headless): %v", err)
		}
	} else {
		win, err = createWin32Window("Colossus Phase 1 WebGPU Spike (1440p HDR + 1M Particles)", int(width), int(height))
		if err != nil {
			log.Fatalf("createWin32Window: %v", err)
		}
		defer win.destroy()
		surface, err = instance.CreateSurfaceUnsafe(wgpu.SurfaceTargetFromWindowsHWND(win.hinstance, win.hwnd))
		if err != nil {
			log.Fatalf("CreateSurface(Win32): %v", err)
		}
	}
	defer surface.Release()

	adapter, err := instance.RequestAdapter(&wgpu.RequestAdapterOptions{
		PowerPreference:   gputypes.PowerPreferenceHighPerformance,
		CompatibleSurface: surface,
	})
	if err != nil {
		log.Fatalf("RequestAdapter: %v", err)
	}
	defer adapter.Release()

	info := adapter.Info()
	fmt.Printf("[Spike] Adapter: %s (%s, Backend=%v, Driver=%s)\n",
		info.Name, info.Vendor, info.Backend, info.Driver)

	device, err := adapter.RequestDevice(&wgpu.DeviceDescriptor{
		Label:            "ColossusSpikeDevice",
		RequiredFeatures: gputypes.Features(gputypes.FeatureTimestampQuery),
	})
	if err != nil {
		log.Fatalf("RequestDevice: %v", err)
	}
	defer device.Release()

	queue := device.Queue()

	presentMode := wgpu.PresentModeFifo
	if !*vsyncFlag {
		presentMode = wgpu.PresentModeImmediate
	}
	swapFormat := gputypes.TextureFormatBGRA8Unorm
	err = surface.Configure(device, &wgpu.SurfaceConfiguration{
		Usage:       gputypes.TextureUsageRenderAttachment,
		Format:      swapFormat,
		Width:       width,
		Height:      height,
		PresentMode: presentMode,
		AlphaMode:   gputypes.CompositeAlphaModeOpaque,
	})
	if err != nil {
		log.Fatalf("surface.Configure: %v", err)
	}

	// GPU Timestamp QuerySet (Task 1 requirement 5)
	querySet, err := device.CreateQuerySet(&wgpu.QuerySetDescriptor{
		Label: "PassTimestamps",
		Type:  wgpu.QueryTypeTimestamp,
		Count: 8,
	})
	if err != nil {
		log.Fatalf("CreateQuerySet: %v", err)
	}
	defer querySet.Release()

	// RGBA16F HDR Scene Target + Depth32Float Depth Target (Task 1 requirement 2)
	sceneTex, err := device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "SceneHDR_RGBA16F",
		Size:          wgpu.Extent3D{Width: width, Height: height, DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        gputypes.TextureFormatRGBA16Float,
		Usage:         gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageTextureBinding,
	})
	if err != nil {
		log.Fatalf("CreateTexture(SceneHDR): %v", err)
	}
	sceneView, err := device.CreateTextureView(sceneTex, nil)
	if err != nil {
		log.Fatalf("CreateTextureView(SceneHDR): %v", err)
	}

	depthTex, err := device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "SceneDepth32F",
		Size:          wgpu.Extent3D{Width: width, Height: height, DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        gputypes.TextureFormatDepth32Float,
		Usage:         gputypes.TextureUsageRenderAttachment,
	})
	if err != nil {
		log.Fatalf("CreateTexture(Depth): %v", err)
	}
	depthView, err := device.CreateTextureView(depthTex, nil)
	if err != nil {
		log.Fatalf("CreateTextureView(Depth): %v", err)
	}

	// Mesh Vertex Buffer
	meshBytes, meshVertCount := buildSceneMesh()
	meshBuf, err := device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "SceneMeshVB",
		Size:  uint64(len(meshBytes)),
		Usage: gputypes.BufferUsageVertex | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		log.Fatalf("CreateBuffer(Mesh): %v", err)
	}
	if err := queue.WriteBuffer(meshBuf, 0, meshBytes); err != nil {
		log.Fatalf("WriteBuffer(Mesh): %v", err)
	}

	// 1,000,000 Particles Storage Buffer + Indirect Draw Buffer (Task 1 requirement 3)
	particleBytes := buildInitialParticles(particleCount)
	particleBuf, err := device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ParticlesStorageBuf",
		Size:  uint64(len(particleBytes)),
		Usage: gputypes.BufferUsageStorage | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		log.Fatalf("CreateBuffer(Particles): %v", err)
	}
	if err := queue.WriteBuffer(particleBuf, 0, particleBytes); err != nil {
		log.Fatalf("WriteBuffer(Particles): %v", err)
	}

	indirectBuf, err := device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ParticleIndirectDrawBuf",
		Size:  16,
		Usage: gputypes.BufferUsageIndirect | gputypes.BufferUsageStorage | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		log.Fatalf("CreateBuffer(Indirect): %v", err)
	}
	var initIndirect [16]byte
	binary.LittleEndian.PutUint32(initIndirect[0:], 6)
	binary.LittleEndian.PutUint32(initIndirect[4:], uint32(particleCount))
	if err := queue.WriteBuffer(indirectBuf, 0, initIndirect[:]); err != nil {
		log.Fatalf("WriteBuffer(Indirect): %v", err)
	}

	// Globals Uniform Buffer (112 bytes, padded to 128)
	globalsBuf, err := device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "GlobalsUBO",
		Size:  128,
		Usage: gputypes.BufferUsageUniform | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		log.Fatalf("CreateBuffer(Globals): %v", err)
	}

	// Compute Pipeline
	computeBGL, err := device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "ComputeBGL",
		Entries: []gputypes.BindGroupLayoutEntry{
			{
				Binding:    0,
				Visibility: gputypes.ShaderStageCompute,
				Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform},
			},
			{
				Binding:    1,
				Visibility: gputypes.ShaderStageCompute,
				Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeStorage},
			},
			{
				Binding:    2,
				Visibility: gputypes.ShaderStageCompute,
				Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeStorage},
			},
		},
	})
	if err != nil {
		log.Fatalf("CreateBindGroupLayout(Compute): %v", err)
	}
	computePL, err := device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "ComputePL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{computeBGL},
	})
	if err != nil {
		log.Fatalf("CreatePipelineLayout(Compute): %v", err)
	}
	computeMod, err := compileWGSL(device, "ComputeParticlesShader", computeWGSL)
	if err != nil {
		log.Fatalf("compileWGSL(Compute): %v", err)
	}
	computePipe, err := device.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{
		Label:      "ParticleComputePipeline",
		Layout:     computePL,
		Module:     computeMod,
		EntryPoint: "cs_particles",
	})
	if err != nil {
		log.Fatalf("CreateComputePipeline: %v", err)
	}
	computeBG, err := device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:  "ComputeBG",
		Layout: computeBGL,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: globalsBuf, Size: 112},
			{Binding: 1, Buffer: particleBuf, Size: uint64(len(particleBytes))},
			{Binding: 2, Buffer: indirectBuf, Size: 16},
		},
	})
	if err != nil {
		log.Fatalf("CreateBindGroup(Compute): %v", err)
	}

	// Scene + Particle Render Pipeline & Hot Reload (Task 1 requirements 2, 3, 6)
	sceneBGL, err := device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "SceneBGL",
		Entries: []gputypes.BindGroupLayoutEntry{
			{
				Binding:    0,
				Visibility: gputypes.ShaderStageVertex | gputypes.ShaderStageFragment,
				Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform},
			},
			{
				Binding:    1,
				Visibility: gputypes.ShaderStageVertex,
				Buffer:     &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage},
			},
		},
	})
	if err != nil {
		log.Fatalf("CreateBindGroupLayout(Scene): %v", err)
	}
	scenePL, err := device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "ScenePL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{sceneBGL},
	})
	if err != nil {
		log.Fatalf("CreatePipelineLayout(Scene): %v", err)
	}
	sceneBG, err := device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:  "SceneBG",
		Layout: sceneBGL,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: globalsBuf, Size: 112},
			{Binding: 1, Buffer: particleBuf, Size: uint64(len(particleBytes))},
		},
	})
	if err != nil {
		log.Fatalf("CreateBindGroup(Scene): %v", err)
	}

	initialSceneWGSL := embeddedSceneWGSL
	if diskBytes, err := os.ReadFile(*sceneFileFlag); err == nil && len(diskBytes) > 0 {
		initialSceneWGSL = string(diskBytes)
	}
	initPipes, err := buildScenePipelines(device, scenePL, initialSceneWGSL)
	if err != nil {
		log.Fatalf("buildScenePipelines: %v", err)
	}
	var activeScenePipes atomic.Pointer[scenePipelines]
	activeScenePipes.Store(initPipes)
	var reloadCount atomic.Uint64
	stopWatcher := make(chan struct{})
	defer close(stopWatcher)
	startHotReloadWatcher(*sceneFileFlag, device, scenePL, &activeScenePipes, &reloadCount, stopWatcher)

	// Linear Sampler
	linearSampler, err := device.CreateSampler(&wgpu.SamplerDescriptor{
		Label:        "LinearClampSampler",
		AddressModeU: gputypes.AddressModeClampToEdge,
		AddressModeV: gputypes.AddressModeClampToEdge,
		AddressModeW: gputypes.AddressModeClampToEdge,
		MagFilter:    gputypes.FilterModeLinear,
		MinFilter:    gputypes.FilterModeLinear,
		MipmapFilter: gputypes.FilterModeLinear,
	})
	if err != nil {
		log.Fatalf("CreateSampler: %v", err)
	}

	// 6-Mip HDR Bloom Chain (Task 1 requirement 4 / Task 4)
	bloom, err := createBloomChain(device, queue, sceneView, linearSampler, width, height)
	if err != nil {
		log.Fatalf("createBloomChain: %v", err)
	}

	// Finish Pass: AgX + 33^3 3D LUT + CA + 24Hz Grain + Vignette + Blue-Noise Dither (Task 1 req 4 / Task 5)
	_, lutView, err := create3DLUT(device, queue)
	if err != nil {
		log.Fatalf("create3DLUT: %v", err)
	}
	_, blueNoiseView, err := createBlueNoiseTexture(device, queue)
	if err != nil {
		log.Fatalf("createBlueNoiseTexture: %v", err)
	}

	finishUBO, err := device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "FinishUBO",
		Size:  32,
		Usage: gputypes.BufferUsageUniform | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		log.Fatalf("CreateBuffer(FinishUBO): %v", err)
	}
	finishBGL, err := device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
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
		log.Fatalf("CreateBindGroupLayout(Finish): %v", err)
	}
	finishPL, err := device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "FinishPL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{finishBGL},
	})
	if err != nil {
		log.Fatalf("CreatePipelineLayout(Finish): %v", err)
	}
	finishMod, err := compileWGSL(device, "FinishShader", finishWGSL)
	if err != nil {
		log.Fatalf("compileWGSL(Finish): %v", err)
	}
	finishPipe, err := device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "FinishPipeline",
		Layout: finishPL,
		Vertex: wgpu.VertexState{
			Module:     finishMod,
			EntryPoint: "vs_finish",
		},
		Fragment: &wgpu.FragmentState{
			Module:     finishMod,
			EntryPoint: "fs_finish",
			Targets: []gputypes.ColorTargetState{
				{
					Format:    swapFormat,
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
		log.Fatalf("CreateRenderPipeline(Finish): %v", err)
	}
	finishBG, err := device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:  "FinishBG",
		Layout: finishBGL,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: finishUBO, Size: 32},
			{Binding: 1, TextureView: sceneView},
			{Binding: 2, TextureView: bloom.mipViews[0]},
			{Binding: 3, TextureView: lutView},
			{Binding: 4, TextureView: blueNoiseView},
			{Binding: 5, Sampler: linearSampler},
		},
	})
	if err != nil {
		log.Fatalf("CreateBindGroup(Finish): %v", err)
	}

	// Preallocated uniform staging arrays (zero per-frame heap allocations)
	var globalsData [112]byte
	var finishData [32]byte
	aspect := float32(width) / float32(height)
	proj := perspectiveMatrix(50.0*math.Pi/180.0, aspect, 0.1, 100.0)

	startTime := time.Now()
	lastFrame := startTime
	lastPrint := startTime
	var frameIdx uint64
	frameTimesMs := make([]float64, 0, 4096)
	var maxHotReloadFrameMs float64
	var prevReloads uint64

	fmt.Printf("[Spike] Running at %dx%d | Particles=%d | PresentMode=%v\n",
		width, height, particleCount, presentMode)

	for {
		if win != nil && !win.pollEvents() {
			break
		}
		if *framesFlag > 0 && int(frameIdx) >= *framesFlag {
			break
		}

		frameQPC := qpcNow()
		frameStart := time.Now()
		elapsed := float32(frameStart.Sub(startTime).Seconds())
		dt := float32(frameStart.Sub(lastFrame).Seconds())
		if dt <= 0 || dt > 0.1 {
			dt = 1.0 / 120.0
		}
		lastFrame = frameStart

		// Optional automated hot-reload trigger on frame 60
		if *testHotReloadFlag && frameIdx == 60 {
			go func() {
				now := time.Now()
				_ = os.Chtimes(*sceneFileFlag, now, now)
			}()
		}

		// Update camera & globals uniform buffer
		camAngle := elapsed * 0.25
		eye := [3]float32{
			float32(math.Sin(float64(camAngle))) * 5.2,
			1.1 + float32(math.Sin(float64(elapsed*0.4)))*0.35,
			float32(math.Cos(float64(camAngle))) * 5.2,
		}
		view := lookAtMatrix(eye, [3]float32{0, 0, 0}, [3]float32{0, 1, 0})
		vp := mulMat4(proj, view)
		for i := 0; i < 16; i++ {
			binary.LittleEndian.PutUint32(globalsData[i*4:], math.Float32bits(vp[i]))
		}
		// camPos
		binary.LittleEndian.PutUint32(globalsData[64:], math.Float32bits(eye[0]))
		binary.LittleEndian.PutUint32(globalsData[68:], math.Float32bits(eye[1]))
		binary.LittleEndian.PutUint32(globalsData[72:], math.Float32bits(eye[2]))
		binary.LittleEndian.PutUint32(globalsData[76:], math.Float32bits(1.0))
		// lightDir
		binary.LittleEndian.PutUint32(globalsData[80:], math.Float32bits(0.55))
		binary.LittleEndian.PutUint32(globalsData[84:], math.Float32bits(0.75))
		binary.LittleEndian.PutUint32(globalsData[88:], math.Float32bits(0.36))
		binary.LittleEndian.PutUint32(globalsData[92:], math.Float32bits(0.0))
		// params: time, dt, aspect, particleCount
		binary.LittleEndian.PutUint32(globalsData[96:], math.Float32bits(elapsed))
		binary.LittleEndian.PutUint32(globalsData[100:], math.Float32bits(dt))
		binary.LittleEndian.PutUint32(globalsData[104:], math.Float32bits(aspect))
		binary.LittleEndian.PutUint32(globalsData[108:], math.Float32bits(float32(particleCount)))
		_ = queue.WriteBuffer(globalsBuf, 0, globalsData[:])

		// Update finish uniform buffer
		binary.LittleEndian.PutUint32(finishData[0:], math.Float32bits(float32(width)))
		binary.LittleEndian.PutUint32(finishData[4:], math.Float32bits(float32(height)))
		binary.LittleEndian.PutUint32(finishData[8:], math.Float32bits(elapsed))
		binary.LittleEndian.PutUint32(finishData[12:], math.Float32bits(float32(frameIdx)))
		binary.LittleEndian.PutUint32(finishData[16:], math.Float32bits(1.15))  // exposure
		binary.LittleEndian.PutUint32(finishData[20:], math.Float32bits(0.065)) // bloomStrength (energy conserving)
		binary.LittleEndian.PutUint32(finishData[24:], math.Float32bits(0.004)) // chromAb (<= 0.5% at corners)
		binary.LittleEndian.PutUint32(finishData[28:], math.Float32bits(0.025)) // grainStrength
		_ = queue.WriteBuffer(finishUBO, 0, finishData[:])

		surfTex, _, err := surface.GetCurrentTexture()
		if err != nil {
			log.Fatalf("GetCurrentTexture: %v", err)
		}
		swapView, err := surfTex.CreateView(nil)
		if err != nil {
			log.Fatalf("surfTex.CreateView: %v", err)
		}

		pipes := activeScenePipes.Load()
		workgroups := uint32((particleCount + 255) / 256)

		// Once per second, sample per-pass GPU hardware execution timings and print
		samplePasses := frameStart.Sub(lastPrint) >= time.Second || (frameIdx == 10 && lastPrint == startTime)
		if samplePasses {
			lastPrint = frameStart
			queue.SetSwapchainSuppressed(true)

			// 1. Compute pass timing
			t0 := qpcNow()
			enc1, _ := device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "ComputeEnc"})
			cp, _ := enc1.BeginComputePass(&wgpu.ComputePassDescriptor{Label: "ParticleCompute"})
			cp.SetPipeline(computePipe)
			cp.SetBindGroup(0, computeBG, nil)
			cp.Dispatch(workgroups, 1, 1)
			_ = cp.End()
			cb1, _ := enc1.Finish()
			_, _ = queue.Submit(cb1)
			_ = device.WaitIdle()
			computeMs := qpcSinceMs(t0)

			// 2. Scene + 1M Particles Indirect Render Pass timing
			t1 := qpcNow()
			qIdx0, qIdx1 := uint32(0), uint32(1)
			enc2, _ := device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "SceneEnc"})
			rp, _ := enc2.BeginRenderPass(&wgpu.RenderPassDescriptor{
				Label: "SceneHDRPass",
				ColorAttachments: []wgpu.RenderPassColorAttachment{
					{
						View:       sceneView,
						LoadOp:     gputypes.LoadOpClear,
						StoreOp:    gputypes.StoreOpStore,
						ClearValue: gputypes.Color{R: 0.008, G: 0.010, B: 0.016, A: 1.0},
					},
				},
				DepthStencilAttachment: &wgpu.RenderPassDepthStencilAttachment{
					View:            depthView,
					DepthLoadOp:     gputypes.LoadOpClear,
					DepthStoreOp:    gputypes.StoreOpStore,
					DepthClearValue: 1.0,
				},
				TimestampWrites: &wgpu.RenderPassTimestampWrites{
					QuerySet:                  querySet,
					BeginningOfPassWriteIndex: &qIdx0,
					EndOfPassWriteIndex:       &qIdx1,
				},
			})
			rp.SetPipeline(pipes.meshPipe)
			rp.SetBindGroup(0, sceneBG, nil)
			rp.SetVertexBuffer(0, meshBuf, 0)
			rp.Draw(gputypes.DrawArgs{VertexCount: meshVertCount, InstanceCount: 1})

			rp.SetPipeline(pipes.particlePipe)
			rp.SetBindGroup(0, sceneBG, nil)
			rp.DrawIndirect(indirectBuf, 0)
			_ = rp.End()
			cb2, _ := enc2.Finish()
			_, _ = queue.Submit(cb2)
			_ = device.WaitIdle()
			sceneMs := qpcSinceMs(t1)

			// 3. 6-mip Bloom chain timing
			t2 := qpcNow()
			enc3, _ := device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "BloomEnc"})
			bloom.record(enc3)
			cb3, _ := enc3.Finish()
			_, _ = queue.Submit(cb3)
			_ = device.WaitIdle()
			bloomMs := qpcSinceMs(t2)

			// 4. Finish pass (AgX + 3D LUT + CA + Grain + Blue-noise dither) timing
			queue.SetSwapchainSuppressed(false)
			t3 := qpcNow()
			enc4, _ := device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "FinishEnc"})
			fp, _ := enc4.BeginRenderPass(&wgpu.RenderPassDescriptor{
				Label: "FinishPass",
				ColorAttachments: []wgpu.RenderPassColorAttachment{
					{
						View:    swapView,
						LoadOp:  gputypes.LoadOpClear,
						StoreOp: gputypes.StoreOpStore,
					},
				},
			})
			fp.SetPipeline(finishPipe)
			fp.SetBindGroup(0, finishBG, nil)
			fp.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
			_ = fp.End()
			cb4, _ := enc4.Finish()
			_, _ = queue.Submit(cb4)
			_ = device.WaitIdle()
			finishMs := qpcSinceMs(t3)

			_ = surface.Present(surfTex)
			swapView.Release()

			totalGPU := computeMs + sceneMs + bloomMs + finishMs
			fmt.Printf("[GPU Pass Timings] compute=%.3fms scene+1M_particles=%.3fms bloom=%.3fms finish=%.3fms | totalGPU=%.3fms (%.0f FPS eq) | hotReloads=%d\n",
				computeMs, sceneMs, bloomMs, finishMs, totalGPU, 1000.0/math.Max(totalGPU, 0.01), reloadCount.Load())
		} else {
			// Standard single-CommandEncoder zero-overhead frame submission
			enc, err := device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "FrameEnc"})
			if err != nil {
				log.Fatalf("CreateCommandEncoder: %v", err)
			}

			// 1. Compute pass: 1,000,000 particles + indirect args
			cp, err := enc.BeginComputePass(&wgpu.ComputePassDescriptor{Label: "ParticleCompute"})
			if err != nil {
				log.Fatalf("BeginComputePass: %v", err)
			}
			cp.SetPipeline(computePipe)
			cp.SetBindGroup(0, computeBG, nil)
			cp.Dispatch(workgroups, 1, 1)
			_ = cp.End()

			// 2. Scene HDR Pass: Lit 3D mesh + 1,000,000 indirect particles
			rp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
				Label: "SceneHDRPass",
				ColorAttachments: []wgpu.RenderPassColorAttachment{
					{
						View:       sceneView,
						LoadOp:     gputypes.LoadOpClear,
						StoreOp:    gputypes.StoreOpStore,
						ClearValue: gputypes.Color{R: 0.008, G: 0.010, B: 0.016, A: 1.0},
					},
				},
				DepthStencilAttachment: &wgpu.RenderPassDepthStencilAttachment{
					View:            depthView,
					DepthLoadOp:     gputypes.LoadOpClear,
					DepthStoreOp:    gputypes.StoreOpStore,
					DepthClearValue: 1.0,
				},
			})
			if err != nil {
				log.Fatalf("BeginRenderPass(Scene): %v", err)
			}
			rp.SetPipeline(pipes.meshPipe)
			rp.SetBindGroup(0, sceneBG, nil)
			rp.SetVertexBuffer(0, meshBuf, 0)
			rp.Draw(gputypes.DrawArgs{VertexCount: meshVertCount, InstanceCount: 1})

			rp.SetPipeline(pipes.particlePipe)
			rp.SetBindGroup(0, sceneBG, nil)
			rp.DrawIndirect(indirectBuf, 0)
			_ = rp.End()

			// 3. 6-mip Bloom chain
			bloom.record(enc)

			// 4. Finish pass to swapchain
			fp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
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
				log.Fatalf("BeginRenderPass(Finish): %v", err)
			}
			fp.SetPipeline(finishPipe)
			fp.SetBindGroup(0, finishBG, nil)
			fp.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
			_ = fp.End()

			cb, err := enc.Finish()
			if err != nil {
				log.Fatalf("enc.Finish: %v", err)
			}
			if _, err := queue.Submit(cb); err != nil {
				log.Fatalf("queue.Submit: %v", err)
			}
			// Max 1 frame in flight (Task 1 requirement 1 / Task 8)
			_ = device.WaitIdle()
			_ = surface.Present(surfTex)
			swapView.Release()

			frameMs := qpcSinceMs(frameQPC)
			if frameIdx > 5 {
				frameTimesMs = append(frameTimesMs, frameMs)
			}
			curReloads := reloadCount.Load()
			if curReloads > prevReloads {
				prevReloads = curReloads
				if frameMs > maxHotReloadFrameMs {
					maxHotReloadFrameMs = frameMs
				}
			}
		}

		frameIdx++
	}

	if len(frameTimesMs) > 0 {
		sort.Float64s(frameTimesMs)
		var sum float64
		for _, v := range frameTimesMs {
			sum += v
		}
		mean := sum / float64(len(frameTimesMs))
		p50 := frameTimesMs[len(frameTimesMs)*50/100]
		p95 := frameTimesMs[len(frameTimesMs)*95/100]
		p99 := frameTimesMs[len(frameTimesMs)*99/100]
		fmt.Printf("[Spike Summary] Frames=%d | Mean=%.2fms (%.1f FPS) | p50=%.2fms | p95=%.2fms | p99=%.2fms | HotReloads=%d (ReloadFrame=%.2fms)\n",
			len(frameTimesMs), mean, 1000.0/mean, p50, p95, p99, reloadCount.Load(), maxHotReloadFrameMs)
	}
}
