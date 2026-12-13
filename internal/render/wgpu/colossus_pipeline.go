package wgpu

import (
	_ "embed"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"os"
	"time"

	"visualizer/internal/render"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

//go:embed colossus.wgsl
var embeddedColossusWGSL string

//go:embed colossus_common.wgsl
var embeddedColossusCommonWGSL string

//go:embed colossus_particles.wgsl
var embeddedColossusParticlesWGSL string

//go:embed colossus_cull.wgsl
var embeddedColossusCullWGSL string

//go:embed colossus_froxel.wgsl
var embeddedColossusFroxelWGSL string

//go:embed colossus_post.wgsl
var embeddedColossusPostWGSL string

const (
	colossusUBOSize   = 1344
	colossusUBOAlloc  = 1536
	shadowMapSize     = 1024
	froxelCells       = 160 * 90 * 128
	froxelBufferBytes = froxelCells * 16
)

type colossusScenePipes struct {
	mod              *wgpu.ShaderModule
	shadowPipe       *wgpu.RenderPipeline
	depthPrepassPipe *wgpu.RenderPipeline
	meshPipe         *wgpu.RenderPipeline
	crowdPipe        *wgpu.RenderPipeline
	shardPipe        *wgpu.RenderPipeline
	particlePipe     *wgpu.RenderPipeline
	laserPipe        *wgpu.RenderPipeline
}

func (p *colossusScenePipes) release() {
	if p == nil {
		return
	}
	if p.shadowPipe != nil {
		p.shadowPipe.Release()
	}
	if p.depthPrepassPipe != nil {
		p.depthPrepassPipe.Release()
	}
	if p.meshPipe != nil {
		p.meshPipe.Release()
	}
	if p.crowdPipe != nil {
		p.crowdPipe.Release()
	}
	if p.shardPipe != nil {
		p.shardPipe.Release()
	}
	if p.particlePipe != nil {
		p.particlePipe.Release()
	}
	if p.laserPipe != nil {
		p.laserPipe.Release()
	}
	if p.mod != nil {
		p.mod.Release()
	}
}

func (r *WGPURenderer) initColossusResources() error {
	worldPath := r.cfg.WorldPath
	if worldPath == "" {
		worldPath = "shows/worlds/chrome_colossus.yaml"
	}
	wcfg, err := LoadWorldConfig(worldPath)
	if err != nil {
		wcfg = DefaultChromeColossusConfig()
	}
	r.worldCfg = wcfg
	r.gpuCards = buildGPULightCards(wcfg.LightCards)
	r.lookDev = newLookDevControl()

	// 1. Precomputed IBL & LTC LUTs + VAT textures (Tasks 2 & 7)
	r.envTex, r.envView, err = createPrefilteredEnvMap(r.device, r.queue, wcfg.LightCards)
	if err != nil {
		return err
	}
	r.brdfTex, r.brdfView, err = createSplitSumBRDFLUT(r.device, r.queue)
	if err != nil {
		return err
	}
	r.ltcMatTex, r.ltcMatView, r.ltcMagTex, r.ltcMagView, err = createLTCLUTs(r.device, r.queue)
	if err != nil {
		return err
	}
	r.vatPosTex, r.vatPosView, r.vatNormTex, r.vatNormView, err = createHeroVATTextures(r.device, r.queue)
	if err != nil {
		return err
	}

	// 2. Shadow map targets (1024x1024 RGBA16F moments + Depth32Float, Task 4)
	r.shadowColorTex, err = r.device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "ColossusKeyShadowMoments1024",
		Size:          wgpu.Extent3D{Width: shadowMapSize, Height: shadowMapSize, DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        gputypes.TextureFormatRGBA16Float,
		Usage:         gputypes.TextureUsageRenderAttachment | gputypes.TextureUsageTextureBinding,
	})
	if err != nil {
		return err
	}
	r.shadowColorView, err = r.device.CreateTextureView(r.shadowColorTex, nil)
	if err != nil {
		return err
	}
	r.shadowDepthTex, err = r.device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "ColossusKeyShadowDepth1024",
		Size:          wgpu.Extent3D{Width: shadowMapSize, Height: shadowMapSize, DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        gputypes.TextureFormatDepth32Float,
		Usage:         gputypes.TextureUsageRenderAttachment,
	})
	if err != nil {
		return err
	}
	r.shadowDepthView, err = r.device.CreateTextureView(r.shadowDepthTex, nil)
	if err != nil {
		return err
	}

	// 3. Static scene mesh + instanced crowd & shard template meshes (Task 1 & Task 8)
	staticVerts, surfaceSamples := buildChromeColossusStaticScene(wcfg)
	r.staticVertCount = uint32(len(staticVerts))
	staticBytes := serializeVertices(staticVerts)
	r.staticMeshBuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ColossusStaticMeshVBO",
		Size:  uint64(len(staticBytes)),
		Usage: gputypes.BufferUsageVertex | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return err
	}
	if err := r.queue.WriteBuffer(r.staticMeshBuf, 0, staticBytes); err != nil {
		return err
	}

	crowdVerts := buildCrowdTemplateMesh()
	r.crowdVertCount = uint32(len(crowdVerts))
	crowdBytes := serializeVertices(crowdVerts)
	r.crowdMeshBuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ColossusCrowdTemplateVBO",
		Size:  uint64(len(crowdBytes)),
		Usage: gputypes.BufferUsageVertex | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return err
	}
	if err := r.queue.WriteBuffer(r.crowdMeshBuf, 0, crowdBytes); err != nil {
		return err
	}

	shardVerts := buildShardTemplateMesh()
	r.shardVertCount = uint32(len(shardVerts))
	shardBytes := serializeVertices(shardVerts)
	r.shardMeshBuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ColossusShardTemplateVBO",
		Size:  uint64(len(shardBytes)),
		Usage: gputypes.BufferUsageVertex | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return err
	}
	if err := r.queue.WriteBuffer(r.shardMeshBuf, 0, shardBytes); err != nil {
		return err
	}

	// 4. Crowd & Shard seed storage buffers + visible instance buffers + indirect draw buffers (Task 1)
	crowdSeeds, shardSeeds := buildCrowdAndShardSeeds(wcfg)
	r.crowdCount = uint32(len(crowdSeeds))
	r.shardCount = uint32(len(shardSeeds))

	crowdSeedBytes := make([]byte, len(crowdSeeds)*32)
	for i, c := range crowdSeeds {
		off := i * 32
		putF32(crowdSeedBytes, off+0, c.X)
		putF32(crowdSeedBytes, off+4, c.Z)
		putF32(crowdSeedBytes, off+8, c.Scale)
		putF32(crowdSeedBytes, off+12, c.Lag)
		putF32(crowdSeedBytes, off+16, c.RotY)
	}
	r.crowdSeedsBuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ColossusCrowdSeedsSSBO",
		Size:  uint64(len(crowdSeedBytes)),
		Usage: gputypes.BufferUsageStorage | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return err
	}
	if err := r.queue.WriteBuffer(r.crowdSeedsBuf, 0, crowdSeedBytes); err != nil {
		return err
	}

	shardSeedBytes := make([]byte, len(shardSeeds)*48)
	for i, s := range shardSeeds {
		off := i * 48
		putF32(shardSeedBytes, off+0, s.Radius)
		putF32(shardSeedBytes, off+4, s.Height)
		putF32(shardSeedBytes, off+8, s.Phase)
		putF32(shardSeedBytes, off+12, s.Speed)
		putF32(shardSeedBytes, off+16, s.HeightSeed)
		putF32(shardSeedBytes, off+20, s.Scale)
		putF32(shardSeedBytes, off+24, s.RotX)
		putF32(shardSeedBytes, off+28, s.RotY)
		putF32(shardSeedBytes, off+32, s.RotZ)
	}
	r.shardSeedsBuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ColossusShardSeedsSSBO",
		Size:  uint64(len(shardSeedBytes)),
		Usage: gputypes.BufferUsageStorage | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return err
	}
	if err := r.queue.WriteBuffer(r.shardSeedsBuf, 0, shardSeedBytes); err != nil {
		return err
	}

	r.visibleCrowdBuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ColossusVisibleCrowdSSBO",
		Size:  uint64(len(crowdSeeds) * 32),
		Usage: gputypes.BufferUsageStorage,
	})
	if err != nil {
		return err
	}
	r.visibleShardsBuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ColossusVisibleShardsSSBO",
		Size:  uint64(len(shardSeeds) * 32),
		Usage: gputypes.BufferUsageStorage,
	})
	if err != nil {
		return err
	}

	r.crowdIndirectBuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ColossusCrowdIndirectBuf",
		Size:  16,
		Usage: gputypes.BufferUsageIndirect | gputypes.BufferUsageStorage | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return err
	}
	r.shardIndirectBuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ColossusShardIndirectBuf",
		Size:  16,
		Usage: gputypes.BufferUsageIndirect | gputypes.BufferUsageStorage | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return err
	}
	binary.LittleEndian.PutUint32(r.crowdResetBytes[0:], r.crowdVertCount)
	binary.LittleEndian.PutUint32(r.shardResetBytes[0:], r.shardVertCount)

	// 5. GPU Particles + Hero Surface Disintegration Targets (Task 5)
	pCount := wcfg.Particles.Count
	if pCount <= 0 {
		pCount = 131072
	}
	r.particleCount = uint32(pCount)
	rngP := rand.New(rand.NewPCG(3, 33))
	pBytes := make([]byte, pCount*32)
	for i := 0; i < pCount; i++ {
		off := i * 32
		seed := rngP.Float32()
		var px, py, pz float32
		if math.Mod(float64(seed*7.31), 1.0) < 0.38 && len(surfaceSamples) > 0 {
			s := surfaceSamples[i%len(surfaceSamples)]
			px, py, pz = s[0], s[1], s[2]
		} else {
			px = (rngP.Float32() - 0.5) * 44.0
			py = 0.3 + rngP.Float32()*15.5
			pz = -14.0 + rngP.Float32()*34.0
		}
		putF32(pBytes, off+0, px)
		putF32(pBytes, off+4, py)
		putF32(pBytes, off+8, pz)
		putF32(pBytes, off+12, seed)
		putF32(pBytes, off+28, 0.25)
	}
	r.particlesBuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ColossusParticlesSSBO",
		Size:  uint64(len(pBytes)),
		Usage: gputypes.BufferUsageStorage | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return err
	}
	if err := r.queue.WriteBuffer(r.particlesBuf, 0, pBytes); err != nil {
		return err
	}

	surfBytes := make([]byte, len(surfaceSamples)*16)
	for i, s := range surfaceSamples {
		off := i * 16
		putF32(surfBytes, off+0, s[0])
		putF32(surfBytes, off+4, s[1])
		putF32(surfBytes, off+8, s[2])
		putF32(surfBytes, off+12, s[3])
	}
	r.surfaceTargetsBuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ColossusHeroSurfaceSamplesSSBO",
		Size:  uint64(len(surfBytes)),
		Usage: gputypes.BufferUsageStorage | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return err
	}
	if err := r.queue.WriteBuffer(r.surfaceTargetsBuf, 0, surfBytes); err != nil {
		return err
	}

	// 6. Froxel Volumetric Haze Grids (160x90x128 ping-pong + integrated, Task 3)
	for i := 0; i < 2; i++ {
		r.froxelVolBuf[i], err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
			Label: "ColossusFroxelVolumeSSBO",
			Size:  froxelBufferBytes,
			Usage: gputypes.BufferUsageStorage,
		})
		if err != nil {
			return err
		}
	}
	r.froxelIntBuf, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ColossusFroxelIntegratedSSBO",
		Size:  froxelBufferBytes,
		Usage: gputypes.BufferUsageStorage,
	})
	if err != nil {
		return err
	}

	// 7. Colossus Uniform Buffer
	r.colossusUBO, err = r.device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "ColossusUniformsUBO",
		Size:  colossusUBOAlloc,
		Usage: gputypes.BufferUsageUniform | gputypes.BufferUsageCopyDst,
	})
	if err != nil {
		return err
	}

	if r.cfg.LookDevAddr != "" {
		if err := r.startLookDevServer(r.cfg.LookDevAddr); err != nil {
			return err
		}
	}
	return nil
}

func putF32(b []byte, off int, v float32) {
	binary.LittleEndian.PutUint32(b[off:], math.Float32bits(v))
}

func putMat4(b []byte, off int, m mat4) {
	for i := 0; i < 16; i++ {
		putF32(b, off+i*4, m[i])
	}
}

func putVec4(b []byte, off int, x, y, z, w float32) {
	putF32(b, off+0, x)
	putF32(b, off+4, y)
	putF32(b, off+8, z)
	putF32(b, off+12, w)
}

func (r *WGPURenderer) buildColossusScenePipes(wgslSrc string) (*colossusScenePipes, error) {
	mod, err := compileWGSL(r.device, "ColossusSceneShader", wgslSrc)
	if err != nil {
		return nil, err
	}

	vbufLayout := []gputypes.VertexBufferLayout{
		{
			ArrayStride: colossusVertexStride,
			StepMode:    gputypes.VertexStepModeVertex,
			Attributes: []gputypes.VertexAttribute{
				{Format: gputypes.VertexFormatFloat32x3, Offset: 0, ShaderLocation: 0},
				{Format: gputypes.VertexFormatFloat32x3, Offset: 12, ShaderLocation: 1},
				{Format: gputypes.VertexFormatFloat32x2, Offset: 24, ShaderLocation: 2},
				{Format: gputypes.VertexFormatFloat32x2, Offset: 32, ShaderLocation: 3},
			},
		},
	}

	// 1. Shadow pass pipeline (1024x1024 RGBA16F VSM moments + Depth32Float)
	shadowPipe, err := r.device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "ColossusShadowPipeline",
		Layout: r.colossusScenePL,
		Vertex: wgpu.VertexState{
			Module:     mod,
			EntryPoint: "vs_shadow",
			Buffers:    vbufLayout,
		},
		Fragment: &wgpu.FragmentState{
			Module:     mod,
			EntryPoint: "fs_shadow",
			Targets: []gputypes.ColorTargetState{
				{Format: gputypes.TextureFormatRGBA16Float, WriteMask: gputypes.ColorWriteMaskAll},
			},
		},
		Primitive: gputypes.PrimitiveState{
			Topology: gputypes.PrimitiveTopologyTriangleList,
		},
		DepthStencil: &wgpu.DepthStencilState{
			Format:            gputypes.TextureFormatDepth32Float,
			DepthWriteEnabled: true,
			DepthCompare:      gputypes.CompareFunctionLessEqual,
		},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	if err != nil {
		mod.Release()
		return nil, err
	}

	// 2. Depth prepass pipeline (Depth32Float only, no color attachment)
	depthPrepassPipe, err := r.device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "ColossusDepthPrepassPipeline",
		Layout: r.colossusScenePL,
		Vertex: wgpu.VertexState{
			Module:     mod,
			EntryPoint: "vs_depth_prepass",
			Buffers:    vbufLayout,
		},
		Primitive: gputypes.PrimitiveState{
			Topology: gputypes.PrimitiveTopologyTriangleList,
		},
		DepthStencil: &wgpu.DepthStencilState{
			Format:            gputypes.TextureFormatDepth32Float,
			DepthWriteEnabled: true,
			DepthCompare:      gputypes.CompareFunctionLessEqual,
		},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	if err != nil {
		shadowPipe.Release()
		mod.Release()
		return nil, err
	}

	makeOpaquePipe := func(label, vsEntry string) (*wgpu.RenderPipeline, error) {
		return r.device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
			Label:  label,
			Layout: r.colossusScenePL,
			Vertex: wgpu.VertexState{
				Module:     mod,
				EntryPoint: vsEntry,
				Buffers:    vbufLayout,
			},
			Fragment: &wgpu.FragmentState{
				Module:     mod,
				EntryPoint: "fs_colossus_mesh",
				Targets: []gputypes.ColorTargetState{
					{Format: gputypes.TextureFormatRGBA16Float, WriteMask: gputypes.ColorWriteMaskAll},
				},
			},
			Primitive: gputypes.PrimitiveState{
				Topology: gputypes.PrimitiveTopologyTriangleList,
			},
			DepthStencil: &wgpu.DepthStencilState{
				Format:            gputypes.TextureFormatDepth32Float,
				DepthWriteEnabled: true,
				DepthCompare:      gputypes.CompareFunctionLessEqual,
			},
			Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
		})
	}

	meshPipe, err := makeOpaquePipe("ColossusStaticMeshPipeline", "vs_colossus_mesh")
	if err != nil {
		depthPrepassPipe.Release()
		shadowPipe.Release()
		mod.Release()
		return nil, err
	}
	crowdPipe, err := makeOpaquePipe("ColossusCrowdPipeline", "vs_colossus_crowd")
	if err != nil {
		meshPipe.Release()
		depthPrepassPipe.Release()
		shadowPipe.Release()
		mod.Release()
		return nil, err
	}
	shardPipe, err := makeOpaquePipe("ColossusShardPipeline", "vs_colossus_shard")
	if err != nil {
		crowdPipe.Release()
		meshPipe.Release()
		depthPrepassPipe.Release()
		shadowPipe.Release()
		mod.Release()
		return nil, err
	}

	// Additive RGB blend that preserves destination alpha (linear view depth in .a)
	addRGBKeepAlpha := gputypes.BlendState{
		Color: gputypes.BlendComponent{
			SrcFactor: gputypes.BlendFactorOne,
			DstFactor: gputypes.BlendFactorOne,
			Operation: gputypes.BlendOperationAdd,
		},
		Alpha: gputypes.BlendComponent{
			SrcFactor: gputypes.BlendFactorZero,
			DstFactor: gputypes.BlendFactorOne,
			Operation: gputypes.BlendOperationAdd,
		},
	}

	particlePipe, err := r.device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "ColossusParticlesPipeline",
		Layout: r.colossusScenePL,
		Vertex: wgpu.VertexState{
			Module:     mod,
			EntryPoint: "vs_colossus_particle",
		},
		Fragment: &wgpu.FragmentState{
			Module:     mod,
			EntryPoint: "fs_colossus_particle",
			Targets: []gputypes.ColorTargetState{
				{
					Format:    gputypes.TextureFormatRGBA16Float,
					Blend:     &addRGBKeepAlpha,
					WriteMask: gputypes.ColorWriteMaskAll,
				},
			},
		},
		Primitive: gputypes.PrimitiveState{
			Topology: gputypes.PrimitiveTopologyTriangleList,
		},
		DepthStencil: &wgpu.DepthStencilState{
			Format:            gputypes.TextureFormatDepth32Float,
			DepthWriteEnabled: false,
			DepthCompare:      gputypes.CompareFunctionLessEqual,
		},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	if err != nil {
		shardPipe.Release()
		crowdPipe.Release()
		meshPipe.Release()
		depthPrepassPipe.Release()
		shadowPipe.Release()
		mod.Release()
		return nil, err
	}

	laserPipe, err := r.device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "ColossusLaserPipeline",
		Layout: r.colossusScenePL,
		Vertex: wgpu.VertexState{
			Module:     mod,
			EntryPoint: "vs_colossus_laser",
		},
		Fragment: &wgpu.FragmentState{
			Module:     mod,
			EntryPoint: "fs_colossus_laser",
			Targets: []gputypes.ColorTargetState{
				{
					Format:    gputypes.TextureFormatRGBA16Float,
					Blend:     &addRGBKeepAlpha,
					WriteMask: gputypes.ColorWriteMaskAll,
				},
			},
		},
		Primitive: gputypes.PrimitiveState{
			Topology: gputypes.PrimitiveTopologyTriangleList,
		},
		DepthStencil: &wgpu.DepthStencilState{
			Format:            gputypes.TextureFormatDepth32Float,
			DepthWriteEnabled: false,
			DepthCompare:      gputypes.CompareFunctionLessEqual,
		},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	if err != nil {
		particlePipe.Release()
		shardPipe.Release()
		crowdPipe.Release()
		meshPipe.Release()
		depthPrepassPipe.Release()
		shadowPipe.Release()
		mod.Release()
		return nil, err
	}

	return &colossusScenePipes{
		mod:              mod,
		shadowPipe:       shadowPipe,
		depthPrepassPipe: depthPrepassPipe,
		meshPipe:         meshPipe,
		crowdPipe:        crowdPipe,
		shardPipe:        shardPipe,
		particlePipe:     particlePipe,
		laserPipe:        laserPipe,
	}, nil
}

func (r *WGPURenderer) initColossusPipelines() error {
	var err error

	// 1. Frustum Culling Compute Pipeline (Task 1)
	r.colossusCullBGL, err = r.device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "ColossusCullBGL",
		Entries: []gputypes.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}},
			{Binding: 1, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage}},
			{Binding: 2, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage}},
			{Binding: 3, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeStorage}},
			{Binding: 4, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeStorage}},
			{Binding: 5, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeStorage}},
			{Binding: 6, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeStorage}},
		},
	})
	if err != nil {
		return err
	}
	r.colossusCullPL, err = r.device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "ColossusCullPL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{r.colossusCullBGL},
	})
	if err != nil {
		return err
	}
	cullMod, err := compileWGSL(r.device, "ColossusCullShader", embeddedColossusCommonWGSL+"\n"+embeddedColossusCullWGSL)
	if err != nil {
		return err
	}
	r.colossusCullPipe, err = r.device.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{
		Label:      "ColossusCullPipeline",
		Layout:     r.colossusCullPL,
		Module:     cullMod,
		EntryPoint: "cs_cull",
	})
	if err != nil {
		return err
	}
	r.colossusCullBG, err = r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:  "ColossusCullBG",
		Layout: r.colossusCullBGL,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: r.colossusUBO, Size: colossusUBOSize},
			{Binding: 1, Buffer: r.crowdSeedsBuf, Size: uint64(r.crowdCount * 32)},
			{Binding: 2, Buffer: r.shardSeedsBuf, Size: uint64(r.shardCount * 48)},
			{Binding: 3, Buffer: r.visibleCrowdBuf, Size: uint64(r.crowdCount * 32)},
			{Binding: 4, Buffer: r.visibleShardsBuf, Size: uint64(r.shardCount * 32)},
			{Binding: 5, Buffer: r.crowdIndirectBuf, Size: 16},
			{Binding: 6, Buffer: r.shardIndirectBuf, Size: 16},
		},
	})
	if err != nil {
		return err
	}

	// 2. Particle Update Compute Pipeline (Task 5)
	r.colossusPartBGL, err = r.device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "ColossusParticlesBGL",
		Entries: []gputypes.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}},
			{Binding: 1, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeStorage}},
			{Binding: 2, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage}},
		},
	})
	if err != nil {
		return err
	}
	r.colossusPartPL, err = r.device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "ColossusParticlesPL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{r.colossusPartBGL},
	})
	if err != nil {
		return err
	}
	partMod, err := compileWGSL(r.device, "ColossusParticlesShader", embeddedColossusCommonWGSL+"\n"+embeddedColossusParticlesWGSL)
	if err != nil {
		return err
	}
	r.colossusPartPipe, err = r.device.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{
		Label:      "ColossusParticlesComputePipeline",
		Layout:     r.colossusPartPL,
		Module:     partMod,
		EntryPoint: "cs_particles",
	})
	if err != nil {
		return err
	}
	r.colossusPartBG, err = r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:  "ColossusParticlesBG",
		Layout: r.colossusPartBGL,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: r.colossusUBO, Size: colossusUBOSize},
			{Binding: 1, Buffer: r.particlesBuf, Size: uint64(r.particleCount * 32)},
			{Binding: 2, Buffer: r.surfaceTargetsBuf, Size: 4096 * 16},
		},
	})
	if err != nil {
		return err
	}

	// 3. Froxel Volumetric Haze Compute Pipelines (Task 3)
	r.colossusFroxelBGL, err = r.device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "ColossusFroxelBGL",
		Entries: []gputypes.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}},
			{Binding: 1, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeStorage}},
			{Binding: 2, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage}},
			{Binding: 3, Visibility: gputypes.ShaderStageCompute, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeStorage}},
			{Binding: 4, Visibility: gputypes.ShaderStageCompute, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 5, Visibility: gputypes.ShaderStageCompute, Sampler: &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering}},
		},
	})
	if err != nil {
		return err
	}
	r.colossusFroxelPL, err = r.device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "ColossusFroxelPL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{r.colossusFroxelBGL},
	})
	if err != nil {
		return err
	}
	froxMod, err := compileWGSL(r.device, "ColossusFroxelShader", embeddedColossusCommonWGSL+"\n"+embeddedColossusFroxelWGSL)
	if err != nil {
		return err
	}
	r.colossusFroxelInjectPipe, err = r.device.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{
		Label:      "ColossusFroxelInjectPipeline",
		Layout:     r.colossusFroxelPL,
		Module:     froxMod,
		EntryPoint: "cs_froxel_inject",
	})
	if err != nil {
		return err
	}
	r.colossusFroxelIntPipe, err = r.device.CreateComputePipeline(&wgpu.ComputePipelineDescriptor{
		Label:      "ColossusFroxelIntegratePipeline",
		Layout:     r.colossusFroxelPL,
		Module:     froxMod,
		EntryPoint: "cs_froxel_integrate",
	})
	if err != nil {
		return err
	}
	for i := 0; i < 2; i++ {
		r.colossusFroxelBG[i], err = r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
			Label:  "ColossusFroxelBG",
			Layout: r.colossusFroxelBGL,
			Entries: []wgpu.BindGroupEntry{
				{Binding: 0, Buffer: r.colossusUBO, Size: colossusUBOSize},
				{Binding: 1, Buffer: r.froxelVolBuf[i], Size: froxelBufferBytes},
				{Binding: 2, Buffer: r.froxelVolBuf[1-i], Size: froxelBufferBytes},
				{Binding: 3, Buffer: r.froxelIntBuf, Size: froxelBufferBytes},
				{Binding: 4, TextureView: r.shadowColorView},
				{Binding: 5, Sampler: r.linearClampSampler},
			},
		})
		if err != nil {
			return err
		}
	}

	// 4. Scene Forward + PBR + LTC + Particles + Lasers Render Pipelines (Tasks 1, 2, 3, 4, 5, 7, 8)
	bothVF := gputypes.ShaderStageVertex | gputypes.ShaderStageFragment
	r.colossusSceneBGL, err = r.device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "ColossusSceneBGL",
		Entries: []gputypes.BindGroupLayoutEntry{
			{Binding: 0, Visibility: bothVF, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}},
			{Binding: 1, Visibility: bothVF, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 2, Visibility: bothVF, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 3, Visibility: bothVF, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 4, Visibility: bothVF, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 5, Visibility: bothVF, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 6, Visibility: bothVF, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 7, Visibility: bothVF, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 8, Visibility: bothVF, Sampler: &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering}},
			{Binding: 9, Visibility: bothVF, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage}},
			{Binding: 10, Visibility: bothVF, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage}},
			{Binding: 11, Visibility: bothVF, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage}},
		},
	})
	if err != nil {
		return err
	}
	r.colossusScenePL, err = r.device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "ColossusScenePL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{r.colossusSceneBGL},
	})
	if err != nil {
		return err
	}

	colossusSrc := embeddedColossusWGSL
	if disk, err := os.ReadFile("shaders/colossus.wgsl"); err == nil && len(disk) > 0 {
		colossusSrc = string(disk)
	}
	scenePipes, err := r.buildColossusScenePipes(colossusSrc)
	if err != nil {
		return err
	}
	r.colossusPipes.Store(scenePipes)

	r.colossusSceneBG, err = r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:  "ColossusSceneBG",
		Layout: r.colossusSceneBGL,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: r.colossusUBO, Size: colossusUBOSize},
			{Binding: 1, TextureView: r.envView},
			{Binding: 2, TextureView: r.brdfView},
			{Binding: 3, TextureView: r.ltcMatView},
			{Binding: 4, TextureView: r.ltcMagView},
			{Binding: 5, TextureView: r.vatPosView},
			{Binding: 6, TextureView: r.vatNormView},
			{Binding: 7, TextureView: r.shadowColorView},
			{Binding: 8, Sampler: r.linearClampSampler},
			{Binding: 9, Buffer: r.visibleCrowdBuf, Size: uint64(r.crowdCount * 32)},
			{Binding: 10, Buffer: r.visibleShardsBuf, Size: uint64(r.shardCount * 32)},
			{Binding: 11, Buffer: r.particlesBuf, Size: uint64(r.particleCount * 32)},
		},
	})
	if err != nil {
		return err
	}

	// 5. Post-process Lens + Volumetric Haze Composite Pipeline (Tasks 3 & 6)
	r.colossusPostBGL, err = r.device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "ColossusPostBGL",
		Entries: []gputypes.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gputypes.ShaderStageFragment, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}},
			{Binding: 1, Visibility: gputypes.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 2, Visibility: gputypes.ShaderStageFragment, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeReadOnlyStorage}},
			{Binding: 3, Visibility: gputypes.ShaderStageFragment, Sampler: &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering}},
		},
	})
	if err != nil {
		return err
	}
	r.colossusPostPL, err = r.device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "ColossusPostPL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{r.colossusPostBGL},
	})
	if err != nil {
		return err
	}
	postMod, err := compileWGSL(r.device, "ColossusPostShader", embeddedColossusCommonWGSL+"\n"+embeddedColossusPostWGSL)
	if err != nil {
		return err
	}
	r.colossusPostPipe, err = r.device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "ColossusPostPipeline",
		Layout: r.colossusPostPL,
		Vertex: wgpu.VertexState{
			Module:     postMod,
			EntryPoint: "vs_post",
		},
		Fragment: &wgpu.FragmentState{
			Module:     postMod,
			EntryPoint: "fs_colossus_post",
			Targets: []gputypes.ColorTargetState{
				{Format: gputypes.TextureFormatRGBA16Float, WriteMask: gputypes.ColorWriteMaskAll},
			},
		},
		Primitive: gputypes.PrimitiveState{
			Topology: gputypes.PrimitiveTopologyTriangleList,
		},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	return err
}

func (r *WGPURenderer) allocateColossusTargets(sdfW, sdfH uint32) error {
	if r.sceneColorView != nil {
		r.sceneColorView.Release()
	}
	if r.sceneColorTex != nil {
		r.sceneColorTex.Release()
	}
	if r.sceneDepthView != nil {
		r.sceneDepthView.Release()
	}
	if r.sceneDepthTex != nil {
		r.sceneDepthTex.Release()
	}

	var err error
	r.sceneColorTex, err = r.device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "ColossusSceneHDR",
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
	r.sceneColorView, err = r.device.CreateTextureView(r.sceneColorTex, nil)
	if err != nil {
		return err
	}

	r.sceneDepthTex, err = r.device.CreateTexture(&wgpu.TextureDescriptor{
		Label:         "ColossusSceneDepth32F",
		Size:          wgpu.Extent3D{Width: sdfW, Height: sdfH, DepthOrArrayLayers: 1},
		MipLevelCount: 1,
		SampleCount:   1,
		Dimension:     gputypes.TextureDimension2D,
		Format:        gputypes.TextureFormatDepth32Float,
		Usage:         gputypes.TextureUsageRenderAttachment,
	})
	if err != nil {
		return err
	}
	r.sceneDepthView, err = r.device.CreateTextureView(r.sceneDepthTex, nil)
	if err != nil {
		return err
	}

	if r.colossusPostBG != nil {
		r.colossusPostBG.Release()
	}
	r.colossusPostBG, err = r.device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:  "ColossusPostBG",
		Layout: r.colossusPostBGL,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: r.colossusUBO, Size: colossusUBOSize},
			{Binding: 1, TextureView: r.sceneColorView},
			{Binding: 2, Buffer: r.froxelIntBuf, Size: froxelBufferBytes},
			{Binding: 3, Sampler: r.linearClampSampler},
		},
	})
	return err
}

func (r *WGPURenderer) startColossusHotReload(colossusPath string) {
	info, err := os.Stat(colossusPath)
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
				st, err := os.Stat(colossusPath)
				if err != nil || !st.ModTime().After(lastMod) {
					continue
				}
				lastMod = st.ModTime()
				srcBytes, err := os.ReadFile(colossusPath)
				if err != nil || len(srcBytes) == 0 {
					continue
				}
				nextPipes, err := r.buildColossusScenePipes(string(srcBytes))
				if err != nil {
					continue
				}
				r.colossusPipes.Store(nextPipes)
				r.reloadNotice.Store(true)
			}
		}
	}()
}

func (r *WGPURenderer) updateColossusUniforms(f *render.Frame) (float32, float32) {
	r.worldMu.RLock()
	wcfg := r.worldCfg
	cards := r.gpuCards
	r.worldMu.RUnlock()

	var ctlSnap *lookDevControl
	if r.lookDev != nil {
		snap := r.lookDev.snapshot()
		ctlSnap = &snap
	}

	S := r.director.update(f, &wcfg, ctlSnap, true)

	aspect := float32(r.sdfW) / float32(max(r.sdfH, 1))
	fovRad := S.fovDeg * float32(math.Pi/180.0)
	if fovRad < 0.2 {
		fovRad = 0.6
	}
	proj := mat4Perspective(fovRad, aspect, 0.35, 140.0)
	if f.OffAxisEnabled {
		proj = mat4(f.OffAxisProj)
	}
	// Subpixel Halton(2,3) camera jitter only when temporally upscaling (renderScale < 1.0)
	if r.sdfW < r.width || r.sdfH < r.height {
		jIdx := int(f.FrameIndex%8) + 1
		jx := (halton(jIdx, 2) - 0.5) / float32(max(r.sdfW, 1))
		jy := (halton(jIdx, 3) - 0.5) / float32(max(r.sdfH, 1))
		proj[8] += jx
		proj[9] += jy
	}

	view := mat4LookAt(S.camPos, S.camLook, [3]float32{0, 1, 0})
	vp := mat4Mul(proj, view)
	invVP := mat4Inverse(vp)
	prevVP := vp
	histReset := float32(1.0)
	if r.havePrevVP && f.FrameIndex > 0 {
		prevVP = r.prevViewProj
		histReset = 0.0
	}
	r.prevViewProj = vp
	r.havePrevVP = true

	// Spot light matrices (Key = spot 0, RimL = spot 1, RimR = spot 2)
	var spotVP [3]mat4
	for i := 0; i < 3; i++ {
		if i < len(wcfg.SpotLights) {
			sp := wcfg.SpotLights[i]
			sProj := mat4Perspective(sp.AngleDeg*2.0*float32(math.Pi/180.0), 1.0, 2.0, 50.0)
			sView := mat4LookAt(sp.Pos, sp.Target, [3]float32{0, 1, 0})
			spotVP[i] = mat4Mul(sProj, sView)
		} else {
			spotVP[i] = mat4Identity()
		}
	}

	b := r.colossusData[:]
	putMat4(b, 0, vp)
	putMat4(b, 64, prevVP)
	putMat4(b, 128, invVP)
	putMat4(b, 192, spotVP[0])
	putMat4(b, 256, spotVP[1])
	putMat4(b, 320, spotVP[2])

	putVec4(b, 384, S.camPos[0], S.camPos[1], S.camPos[2], fovRad)
	putVec4(b, 400, S.camLook[0], S.camLook[1], S.camLook[2], S.focusDst)
	putVec4(b, 416, wcfg.Lens.ApertureFStop, wcfg.Lens.BokehStrength, wcfg.Lens.MotionBlur, wcfg.Lens.Halation)
	putVec4(b, 432, f.Time, f.DT, f.Clock.BeatPhase, float32(S.beats))
	putVec4(b, 448, S.kick, S.snare, S.hat, S.lead)
	putVec4(b, 464, S.vatV, S.vatStrength*wcfg.Hero.VATShatterStrength, S.seam, S.heroDissolve)
	putVec4(b, 480, S.halo, S.haloSpin, S.ring, 0.25+0.85*S.env)
	putVec4(b, 496, S.accent[0], S.accent[1], S.accent[2], S.flash)
	putVec4(b, 512, S.rimColor[0], S.rimColor[1], S.rimColor[2], S.rim)

	keyPos := [3]float32{5, 19, 11}
	keyBase := float32(280.0)
	if len(wcfg.SpotLights) > 0 {
		keyPos = wcfg.SpotLights[0].Pos
		keyBase = wcfg.SpotLights[0].Intensity
	}
	rimLPos := [3]float32{-6, 9, -9}
	rimLBase := float32(220.0)
	if len(wcfg.SpotLights) > 1 {
		rimLPos = wcfg.SpotLights[1].Pos
		rimLBase = wcfg.SpotLights[1].Intensity
	}
	rimRPos := [3]float32{6, 9, -9}
	rimRBase := float32(220.0)
	if len(wcfg.SpotLights) > 2 {
		rimRPos = wcfg.SpotLights[2].Pos
		rimRBase = wcfg.SpotLights[2].Intensity
	}
	putVec4(b, 528, keyPos[0], keyPos[1], keyPos[2], S.key*keyBase)
	putVec4(b, 544, rimLPos[0], rimLPos[1], rimLPos[2], S.rim*rimLBase)
	putVec4(b, 560, rimRPos[0], rimRPos[1], rimRPos[2], S.rim*rimRBase)

	hazeDens := wcfg.Volumetrics.HazeDensity * (S.fog / 0.045)
	putVec4(b, 576, hazeDens, wcfg.Volumetrics.AnisotropyG, wcfg.Volumetrics.HeightFalloff, wcfg.Volumetrics.NoiseAmount)
	putVec4(b, 592, S.beams*wcfg.Volumetrics.TrussBeams.Intensity, S.spread, S.sweep, S.god*wcfg.Volumetrics.GodRay.Intensity)
	putVec4(b, 608, S.lasers*wcfg.Volumetrics.Lasers.Intensity, S.laserFan, float32(max(wcfg.Volumetrics.Lasers.Count, 2)), wcfg.Lens.AnamorphicStreak)
	putVec4(b, 624, S.laserColor[0], S.laserColor[1], S.laserColor[2], S.beamCount)
	putVec4(b, 640, wcfg.Hero.Metalness, wcfg.Hero.Roughness, wcfg.Hero.Clearcoat, wcfg.Stage.FloorRoughness)
	putVec4(b, 656, float32(r.particleCount), wcfg.Particles.CurlStrength, wcfg.Particles.AttractStrength, wcfg.Particles.PointSize)
	putVec4(b, 672, float32(r.crowdCount), float32(r.shardCount), S.shardRadius, S.orbit)
	putVec4(b, 688, S.shardScale, S.crowd, S.shardDissolve, S.spark)
	putVec4(b, 704, wcfg.Volumetrics.TemporalBlend, float32(f.FrameIndex), histReset, 0.0)

	putMat4(b, 720, spotVP[0])

	cardScale := float32(1.0)
	if S.blackout {
		cardScale = 0.08
	}
	for i := 0; i < 7; i++ {
		var c GPULightCard
		if i < len(cards) {
			c = cards[i]
		}
		putVec4(b, 784+i*16, c.Center[0], c.Center[1], c.Center[2], c.HalfW)
		putVec4(b, 896+i*16, c.AxisX[0], c.AxisX[1], c.AxisX[2], c.HalfH)
		putVec4(b, 1008+i*16, c.AxisY[0], c.AxisY[1], c.AxisY[2], 0)
		putVec4(b, 1120+i*16, c.Normal[0], c.Normal[1], c.Normal[2], 0)
		putVec4(b, 1232+i*16, c.Radiance[0]*cardScale, c.Radiance[1]*cardScale, c.Radiance[2]*cardScale, 0)
	}

	_ = r.queue.WriteBuffer(r.colossusUBO, 0, b)
	_ = r.queue.WriteBuffer(r.crowdIndirectBuf, 0, r.crowdResetBytes[:])
	_ = r.queue.WriteBuffer(r.shardIndirectBuf, 0, r.shardResetBytes[:])

	// Check if key shadow map needs redraw (cached when hero pose/dissolve holds still, Task 4)
	if math.Abs(float64(S.vatV-r.lastShadowVATV)) > 0.008 || math.Abs(float64(S.heroDissolve-r.lastShadowDissolve)) > 0.01 {
		r.shadowCached = false
		r.lastShadowVATV = S.vatV
		r.lastShadowDissolve = S.heroDissolve
	}

	return wcfg.Lens.Exposure * S.exposure, wcfg.Lens.BloomStrength
}

func (r *WGPURenderer) addColossusPasses() {
	pipes := r.colossusPipes.Load()
	froxCurr := r.froxelIdx
	r.froxelIdx = 1 - r.froxelIdx

	r.fg.SetResource("shadow_key", r.shadowColorView)

	// Pass 1: Compute prelude (GPU frustum culling + 131K particles update, Tasks 1 & 5)
	r.fg.AddPass(PassNode{
		Name:    "compute_prelude",
		Outputs: []string{"culled_instances", "particles_sim"},
		Record: func(enc *wgpu.CommandEncoder) error {
			cp, err := enc.BeginComputePass(&wgpu.ComputePassDescriptor{Label: "ColossusComputePrelude"})
			if err != nil {
				return err
			}
			cp.SetPipeline(r.colossusCullPipe)
			cp.SetBindGroup(0, r.colossusCullBG, nil)
			maxInst := max(r.crowdCount, r.shardCount)
			cp.Dispatch((maxInst+63)/64, 1, 1)

			cp.SetPipeline(r.colossusPartPipe)
			cp.SetBindGroup(0, r.colossusPartBG, nil)
			cp.Dispatch((r.particleCount+127)/128, 1, 1)
			return cp.End()
		},
	})

	// Pass 2: Cached Key Spot Shadow Map (Task 4)
	r.fg.AddPass(PassNode{
		Name:    "shadows",
		Inputs:  []string{"culled_instances"},
		Outputs: []string{"shadow_key"},
		Record: func(enc *wgpu.CommandEncoder) error {
			if r.shadowCached {
				return nil
			}
			rp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
				Label: "ColossusKeyShadowPass",
				ColorAttachments: []wgpu.RenderPassColorAttachment{
					{
						View:       r.shadowColorView,
						LoadOp:     gputypes.LoadOpClear,
						StoreOp:    gputypes.StoreOpStore,
						ClearValue: gputypes.Color{R: 1.0, G: 1.0, B: 0.0, A: 1.0},
					},
				},
				DepthStencilAttachment: &wgpu.RenderPassDepthStencilAttachment{
					View:            r.shadowDepthView,
					DepthLoadOp:     gputypes.LoadOpClear,
					DepthStoreOp:    gputypes.StoreOpStore,
					DepthClearValue: 1.0,
				},
			})
			if err != nil {
				return err
			}
			rp.SetPipeline(pipes.shadowPipe)
			rp.SetBindGroup(0, r.colossusSceneBG, nil)
			rp.SetVertexBuffer(0, r.staticMeshBuf, 0)
			rp.Draw(gputypes.DrawArgs{VertexCount: r.staticVertCount, InstanceCount: 1})
			if err := rp.End(); err != nil {
				return err
			}
			transitionGeneralToSampled(enc, r.shadowColorTex)
			r.shadowCached = true
			return nil
		},
	})

	// Pass 3: Depth prepass + Opaque PBR/LTC Meshes + Indirect Crowd/Shards + Motion-Stretched Particles + Lasers
	r.fg.AddPass(PassNode{
		Name:    "colossus_scene",
		Inputs:  []string{"culled_instances", "particles_sim", "shadow_key"},
		Outputs: []string{"colossus_hdr"},
		Record: func(enc *wgpu.CommandEncoder) error {
			// Depth prepass on static hero + stage geometry (Task 1)
			dp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
				Label: "ColossusDepthPrepass",
				DepthStencilAttachment: &wgpu.RenderPassDepthStencilAttachment{
					View:            r.sceneDepthView,
					DepthLoadOp:     gputypes.LoadOpClear,
					DepthStoreOp:    gputypes.StoreOpStore,
					DepthClearValue: 1.0,
				},
			})
			if err != nil {
				return err
			}
			dp.SetPipeline(pipes.depthPrepassPipe)
			dp.SetBindGroup(0, r.colossusSceneBG, nil)
			dp.SetVertexBuffer(0, r.staticMeshBuf, 0)
			dp.Draw(gputypes.DrawArgs{VertexCount: r.staticVertCount, InstanceCount: 1})
			if err := dp.End(); err != nil {
				return err
			}

			// Forward PBR + LTC + Indirect Crowd/Shards + Particles + Lasers
			rp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
				Label: "ColossusForwardHDRPass",
				ColorAttachments: []wgpu.RenderPassColorAttachment{
					{
						View:       r.sceneColorView,
						LoadOp:     gputypes.LoadOpClear,
						StoreOp:    gputypes.StoreOpStore,
						ClearValue: gputypes.Color{R: 0.0, G: 0.0, B: 0.0, A: 100.0},
					},
				},
				DepthStencilAttachment: &wgpu.RenderPassDepthStencilAttachment{
					View:            r.sceneDepthView,
					DepthLoadOp:     gputypes.LoadOpLoad,
					DepthStoreOp:    gputypes.StoreOpStore,
					DepthClearValue: 1.0,
				},
			})
			if err != nil {
				return err
			}
			// Static hero + seam + floor + halos + floor ring
			rp.SetPipeline(pipes.meshPipe)
			rp.SetBindGroup(0, r.colossusSceneBG, nil)
			rp.SetVertexBuffer(0, r.staticMeshBuf, 0)
			rp.Draw(gputypes.DrawArgs{VertexCount: r.staticVertCount, InstanceCount: 1})

			// Instanced crowd silhouettes (GPU frustum culled indirect draw)
			rp.SetPipeline(pipes.crowdPipe)
			rp.SetVertexBuffer(0, r.crowdMeshBuf, 0)
			rp.DrawIndirect(r.crowdIndirectBuf, 0)

			// Instanced orbiting chrome shards (GPU frustum culled indirect draw)
			rp.SetPipeline(pipes.shardPipe)
			rp.SetVertexBuffer(0, r.shardMeshBuf, 0)
			rp.DrawIndirect(r.shardIndirectBuf, 0)

			// Motion-stretched soft GPU particles
			rp.SetPipeline(pipes.particlePipe)
			rp.Draw(gputypes.DrawArgs{VertexCount: 6, InstanceCount: r.particleCount})

			// Anti-aliased laser fan ribbons
			rp.SetPipeline(pipes.laserPipe)
			rp.Draw(gputypes.DrawArgs{VertexCount: 6, InstanceCount: 9})

			if err := rp.End(); err != nil {
				return err
			}
			transitionGeneralToSampled(enc, r.sceneColorTex)
			return nil
		},
	})

	// Pass 4: Froxel Volumetric Haze (160x90x128 inject + temporal reprojection + front-to-back integrate, Task 3)
	r.fg.AddPass(PassNode{
		Name:    "froxel_haze",
		Inputs:  []string{"shadow_key"},
		Outputs: []string{"froxel_integrated"},
		Record: func(enc *wgpu.CommandEncoder) error {
			cp, err := enc.BeginComputePass(&wgpu.ComputePassDescriptor{Label: "ColossusFroxelHazePass"})
			if err != nil {
				return err
			}
			cp.SetPipeline(r.colossusFroxelInjectPipe)
			cp.SetBindGroup(0, r.colossusFroxelBG[froxCurr], nil)
			cp.Dispatch(160/8, 90/8+1, 128)

			cp.SetPipeline(r.colossusFroxelIntPipe)
			cp.SetBindGroup(0, r.colossusFroxelBG[froxCurr], nil)
			cp.Dispatch(160/8, 90/8+1, 1)
			return cp.End()
		},
	})

	// Pass 5: Lens Post-Process (Bokeh DOF, velocity motion blur, anamorphic streaks, halation, froxel haze apply -> sdf_half)
	r.fg.AddPass(PassNode{
		Name:    "lens_post",
		Inputs:  []string{"colossus_hdr", "froxel_integrated"},
		Outputs: []string{"sdf_half"},
		Record: func(enc *wgpu.CommandEncoder) error {
			rp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
				Label: "ColossusLensPostPass",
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
			rp.SetPipeline(r.colossusPostPipe)
			rp.SetBindGroup(0, r.colossusPostBG, nil)
			rp.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
			if err := rp.End(); err != nil {
				return err
			}
			transitionGeneralToSampled(enc, r.sdfTex)
			return nil
		},
	})
}

func (r *WGPURenderer) releaseColossusResources() {
	r.stopLookDevServer()
	if r.colossusPostBG != nil {
		r.colossusPostBG.Release()
		r.colossusPostBG = nil
	}
	if r.colossusSceneBG != nil {
		r.colossusSceneBG.Release()
		r.colossusSceneBG = nil
	}
	for i := 0; i < 2; i++ {
		if r.colossusFroxelBG[i] != nil {
			r.colossusFroxelBG[i].Release()
			r.colossusFroxelBG[i] = nil
		}
		if r.froxelVolBuf[i] != nil {
			r.froxelVolBuf[i].Release()
			r.froxelVolBuf[i] = nil
		}
	}
	if r.froxelIntBuf != nil {
		r.froxelIntBuf.Release()
		r.froxelIntBuf = nil
	}
	if r.colossusPartBG != nil {
		r.colossusPartBG.Release()
		r.colossusPartBG = nil
	}
	if r.colossusCullBG != nil {
		r.colossusCullBG.Release()
		r.colossusCullBG = nil
	}
	if r.colossusUBO != nil {
		r.colossusUBO.Release()
		r.colossusUBO = nil
	}
	if r.surfaceTargetsBuf != nil {
		r.surfaceTargetsBuf.Release()
		r.surfaceTargetsBuf = nil
	}
	if r.particlesBuf != nil {
		r.particlesBuf.Release()
		r.particlesBuf = nil
	}
	if r.shardIndirectBuf != nil {
		r.shardIndirectBuf.Release()
		r.shardIndirectBuf = nil
	}
	if r.crowdIndirectBuf != nil {
		r.crowdIndirectBuf.Release()
		r.crowdIndirectBuf = nil
	}
	if r.visibleShardsBuf != nil {
		r.visibleShardsBuf.Release()
		r.visibleShardsBuf = nil
	}
	if r.visibleCrowdBuf != nil {
		r.visibleCrowdBuf.Release()
		r.visibleCrowdBuf = nil
	}
	if r.shardSeedsBuf != nil {
		r.shardSeedsBuf.Release()
		r.shardSeedsBuf = nil
	}
	if r.crowdSeedsBuf != nil {
		r.crowdSeedsBuf.Release()
		r.crowdSeedsBuf = nil
	}
	if r.shardMeshBuf != nil {
		r.shardMeshBuf.Release()
		r.shardMeshBuf = nil
	}
	if r.crowdMeshBuf != nil {
		r.crowdMeshBuf.Release()
		r.crowdMeshBuf = nil
	}
	if r.staticMeshBuf != nil {
		r.staticMeshBuf.Release()
		r.staticMeshBuf = nil
	}
	if r.sceneDepthView != nil {
		r.sceneDepthView.Release()
		r.sceneDepthView = nil
	}
	if r.sceneDepthTex != nil {
		r.sceneDepthTex.Release()
		r.sceneDepthTex = nil
	}
	if r.sceneColorView != nil {
		r.sceneColorView.Release()
		r.sceneColorView = nil
	}
	if r.sceneColorTex != nil {
		r.sceneColorTex.Release()
		r.sceneColorTex = nil
	}
	if r.shadowDepthView != nil {
		r.shadowDepthView.Release()
		r.shadowDepthView = nil
	}
	if r.shadowDepthTex != nil {
		r.shadowDepthTex.Release()
		r.shadowDepthTex = nil
	}
	if r.shadowColorView != nil {
		r.shadowColorView.Release()
		r.shadowColorView = nil
	}
	if r.shadowColorTex != nil {
		r.shadowColorTex.Release()
		r.shadowColorTex = nil
	}
	if r.vatNormView != nil {
		r.vatNormView.Release()
		r.vatNormView = nil
	}
	if r.vatNormTex != nil {
		r.vatNormTex.Release()
		r.vatNormTex = nil
	}
	if r.vatPosView != nil {
		r.vatPosView.Release()
		r.vatPosView = nil
	}
	if r.vatPosTex != nil {
		r.vatPosTex.Release()
		r.vatPosTex = nil
	}
	if r.ltcMagView != nil {
		r.ltcMagView.Release()
		r.ltcMagView = nil
	}
	if r.ltcMagTex != nil {
		r.ltcMagTex.Release()
		r.ltcMagTex = nil
	}
	if r.ltcMatView != nil {
		r.ltcMatView.Release()
		r.ltcMatView = nil
	}
	if r.ltcMatTex != nil {
		r.ltcMatTex.Release()
		r.ltcMatTex = nil
	}
	if r.brdfView != nil {
		r.brdfView.Release()
		r.brdfView = nil
	}
	if r.brdfTex != nil {
		r.brdfTex.Release()
		r.brdfTex = nil
	}
	if r.envView != nil {
		r.envView.Release()
		r.envView = nil
	}
	if r.envTex != nil {
		r.envTex.Release()
		r.envTex = nil
	}
}
