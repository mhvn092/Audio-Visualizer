package main

import (
	"context"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
	_ "github.com/gogpu/wgpu/hal/allbackends"
)

//go:embed compositor.wgsl
var compositorWGSL string

type BenchReport struct {
	PlateGenSec      float64            `json:"plate_gen_sec"`
	GPURenderMs      float64            `json:"gpu_render_ms"`
	NVENCEncodeMs    float64            `json:"nvenc_encode_ms"`
	RGBSizeMB        float64            `json:"rgb_4k_hevc_mb"`
	GBuffSizeMB      float64            `json:"gbuff_hevc_mb"`
	RGBDecodeFPS     float64            `json:"nvdec_rgb_4k_fps"`
	GBuffDecodeFPS   float64            `json:"nvdec_gbuff_fps"`
	DepthMeanErrM    float64            `json:"depth_mean_err_m"`
	DepthP99ErrM     float64            `json:"depth_p99_err_m"`
	NormalMeanDeg    float64            `json:"normal_mean_err_deg"`
	NormalP95Deg     float64            `json:"normal_p95_err_deg"`
	MatteIoU         float64            `json:"matte_iou"`
	BeatWarpChecks   map[string]float64 `json:"beat_warp_checks_ms"`
	Comp4K_PureP50Ms float64            `json:"comp_4k_pure_gpu_p50_ms"`
	Comp4K_PureP99Ms float64            `json:"comp_4k_pure_gpu_p99_ms"`
	Comp4K_P50Ms     float64            `json:"comp_4k_with_upload_p50_ms"`
	Comp4K_P95Ms     float64            `json:"comp_4k_with_upload_p95_ms"`
	Comp4K_P99Ms     float64            `json:"comp_4k_with_upload_p99_ms"`
	Comp4K_MaxFPS    float64            `json:"comp_4k_effective_fps"`
	VRAMBaselineMB   int                `json:"vram_baseline_mb"`
	VRAMStagePeakMB  int                `json:"vram_stage_peak_mb"`
	VRAMStageDeltaMB int                `json:"vram_stage_delta_mb"`
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	inPlateDir := flag.String("plate-dir", "", "optional existing Relightable Plate directory (skips synthetic gen)")
	outPrefix := flag.String("out-prefix", "", "filename prefix for proof outputs and report")
	loopSec := flag.Int("loop-sec", 0, "optional duration (seconds) to run continuous 4K compositor loop for Spike E sharing test")
	flag.Parse()

	outDir := filepath.Join("spikes", "spike-b-compositor", "out")
	plateDir := filepath.Join(outDir, "plate")
	if *inPlateDir != "" {
		plateDir = *inPlateDir
	}
	must(os.MkdirAll(plateDir, 0o755))

	vramBaseline := queryVRAMUsedMB()

	inst, err := wgpu.CreateInstance(&wgpu.InstanceDescriptor{
		Backends: gputypes.BackendsVulkan | gputypes.BackendsDX12,
	})
	must(err)
	defer inst.Release()

	adapter, err := inst.RequestAdapter(&wgpu.RequestAdapterOptions{
		PowerPreference: gputypes.PowerPreferenceHighPerformance,
	})
	must(err)
	defer adapter.Release()

	device, err := adapter.RequestDevice(&wgpu.DeviceDescriptor{
		Label: "SpikeBDevice",
	})
	must(err)
	defer device.Release()
	queue := device.Queue()

	var manifest PlateManifest
	var genM PlateGenMetrics
	if *inPlateDir == "" {
		fmt.Println("=== Spike B: Offline G-Buffer Plate Gen (1080p->4K HEVC NVENC + G-Buffer) ===")
		manifest, genM, err = generateRelightablePlate(device, queue, plateDir)
		must(err)
		fmt.Printf("Generated 240f (16 beats @ 120 BPM): GPU=%.1f ms, NVENC+pipe=%.1f ms (total=%.2fs) | rgb=%.2f MB, gbuff=%.2f MB\n",
			genM.GPURenderMs, genM.NVENCEncodeMs, genM.TotalGenSec, genM.RGBSizeMB, genM.GBuffSizeMB)
	} else {
		fmt.Printf("=== Loading External Relightable Plate: %s ===\n", plateDir)
		manRaw, err := os.ReadFile(filepath.Join(plateDir, "plate.json"))
		must(err)
		must(json.Unmarshal(manRaw, &manifest))
		genM.RGBSizeMB = float64(manifest.RGBBytes) / (1024 * 1024)
		genM.GBuffSizeMB = float64(manifest.GBuffBytes) / (1024 * 1024)
	}

	fmt.Println("=== Spike B: Hardware NVDEC Decode & Round-Trip G-Buffer Error ===")
	const ringStart = 0
	const ringCount = 24
	ring, err := decodePlateWindow(plateDir, manifest, genM, ringStart, ringCount)
	must(err)
	fmt.Printf("NVDEC decode: 4K RGB = %.1f fps | G-Buffer = %.1f fps\n", ring.RGBDecodeFPS, ring.GBuffDecodeFPS)
	if len(genM.GroundTruthFrame0) > 0 {
		fmt.Printf("Round-trip accuracy: Depth mean=%.4f m (p99=%.4f m) | Normal mean=%.2f deg (p95=%.2f deg) | Matte IoU=%.4f\n",
			ring.DepthMeanErrM, ring.DepthP99ErrM, ring.NormalMeanDeg, ring.NormalP95Deg, ring.MatteIoU)
	}

	// Beat-warping precision verification at 105, 120, and 136 BPM
	beatChecks := map[string]float64{}
	for _, bpm := range []float64{105, 120, 136} {
		tBeat4 := 4.0 * (60.0 / bpm)
		musicBeat := tBeat4 * (bpm / 60.0)
		s := warpBeatToFrame(musicBeat, 0, plateFrames)
		expectedFrame := int(math.Round(4.0 / plateBeats * plateFrames)) // 60
		errFrames := math.Abs(float64(s.FrameA) + float64(s.BlendAlpha) - float64(expectedFrame))
		errMs := (errFrames / plateFrames) * (plateBeats * 60000.0 / bpm)
		beatChecks[fmt.Sprintf("%.0f_bpm_beat4_ms", bpm)] = errMs
		fmt.Printf("Beat-warp @ %.0f BPM (Beat 4 -> frame %.2f): error = %.3f ms\n", bpm, float64(s.FrameA)+float64(s.BlendAlpha), errMs)
	}

	// === Build Native 4K (3840x2160) WebGPU Compositor Pipeline ===
	compMod, err := compileWGSL(device, "Compositor4KShader", compositorWGSL)
	must(err)
	defer compMod.Release()

	bgl, err := device.CreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{
		Label: "CompBGL",
		Entries: []gputypes.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gputypes.ShaderStageFragment, Buffer: &gputypes.BufferBindingLayout{Type: gputypes.BufferBindingTypeUniform}},
			{Binding: 1, Visibility: gputypes.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 2, Visibility: gputypes.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 3, Visibility: gputypes.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 4, Visibility: gputypes.ShaderStageFragment, Texture: &gputypes.TextureBindingLayout{SampleType: gputypes.TextureSampleTypeFloat, ViewDimension: gputypes.TextureViewDimension2D}},
			{Binding: 5, Visibility: gputypes.ShaderStageFragment, Sampler: &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeFiltering}},
			{Binding: 6, Visibility: gputypes.ShaderStageFragment, Sampler: &gputypes.SamplerBindingLayout{Type: gputypes.SamplerBindingTypeNonFiltering}},
		},
	})
	must(err)
	defer bgl.Release()

	pl, err := device.CreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{
		Label:            "CompPL",
		BindGroupLayouts: []*wgpu.BindGroupLayout{bgl},
	})
	must(err)
	defer pl.Release()

	pipe, err := device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Label:  "Comp4KPipe",
		Layout: pl,
		Vertex: wgpu.VertexState{Module: compMod, EntryPoint: "vs_comp"},
		Fragment: &wgpu.FragmentState{
			Module:     compMod,
			EntryPoint: "fs_comp",
			Targets:    []gputypes.ColorTargetState{{Format: gputypes.TextureFormatRGBA8Unorm, WriteMask: gputypes.ColorWriteMaskAll}},
		},
		Primitive:   gputypes.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList},
		Multisample: gputypes.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
	})
	must(err)
	defer pipe.Release()

	sampLin, err := device.CreateSampler(&wgpu.SamplerDescriptor{
		AddressModeU: gputypes.AddressModeClampToEdge,
		AddressModeV: gputypes.AddressModeClampToEdge,
		MagFilter:    gputypes.FilterModeLinear,
		MinFilter:    gputypes.FilterModeLinear,
	})
	must(err)
	defer sampLin.Release()

	sampNear, err := device.CreateSampler(&wgpu.SamplerDescriptor{
		AddressModeU: gputypes.AddressModeClampToEdge,
		AddressModeV: gputypes.AddressModeClampToEdge,
		MagFilter:    gputypes.FilterModeNearest,
		MinFilter:    gputypes.FilterModeNearest,
	})
	must(err)
	defer sampNear.Release()

	makeTex := func(label string, w, h uint32, fmtT gputypes.TextureFormat, usage gputypes.TextureUsage) (*wgpu.Texture, *wgpu.TextureView) {
		t, err := device.CreateTexture(&wgpu.TextureDescriptor{
			Label:         label,
			Size:          wgpu.Extent3D{Width: w, Height: h, DepthOrArrayLayers: 1},
			MipLevelCount: 1,
			SampleCount:   1,
			Dimension:     gputypes.TextureDimension2D,
			Format:        fmtT,
			Usage:         usage,
		})
		must(err)
		v, err := device.CreateTextureView(t, nil)
		must(err)
		return t, v
	}

	rgbTexA, rgbViewA := makeTex("RGB_A_4K", stageWidth, stageHeight, gputypes.TextureFormatRGBA8Unorm, gputypes.TextureUsageTextureBinding|gputypes.TextureUsageCopyDst)
	defer rgbTexA.Release()
	defer rgbViewA.Release()
	rgbTexB, rgbViewB := makeTex("RGB_B_4K", stageWidth, stageHeight, gputypes.TextureFormatRGBA8Unorm, gputypes.TextureUsageTextureBinding|gputypes.TextureUsageCopyDst)
	defer rgbTexB.Release()
	defer rgbViewB.Release()

	gbTexA, gbViewA := makeTex("GB_A_Half", gbWidth, gbHeight, gputypes.TextureFormatRGBA16Float, gputypes.TextureUsageTextureBinding|gputypes.TextureUsageCopyDst)
	defer gbTexA.Release()
	defer gbViewA.Release()
	gbTexB, gbViewB := makeTex("GB_B_Half", gbWidth, gbHeight, gputypes.TextureFormatRGBA16Float, gputypes.TextureUsageTextureBinding|gputypes.TextureUsageCopyDst)
	defer gbTexB.Release()
	defer gbViewB.Release()

	outTex, outView := makeTex("CompOut_4K", stageWidth, stageHeight, gputypes.TextureFormatRGBA8Unorm, gputypes.TextureUsageRenderAttachment|gputypes.TextureUsageCopySrc)
	defer outTex.Release()
	defer outView.Release()

	ubo, err := device.CreateBuffer(&wgpu.BufferDescriptor{
		Label: "CompUBO",
		Size:  48,
		Usage: gputypes.BufferUsageUniform | gputypes.BufferUsageCopyDst,
	})
	must(err)
	defer ubo.Release()

	bgAB, err := device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:  "CompBG_AB",
		Layout: bgl,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: ubo, Offset: 0, Size: 48},
			{Binding: 1, TextureView: rgbViewA},
			{Binding: 2, TextureView: rgbViewB},
			{Binding: 3, TextureView: gbViewA},
			{Binding: 4, TextureView: gbViewB},
			{Binding: 5, Sampler: sampLin},
			{Binding: 6, Sampler: sampNear},
		},
	})
	must(err)
	defer bgAB.Release()

	bgBA, err := device.CreateBindGroup(&wgpu.BindGroupDescriptor{
		Label:  "CompBG_BA",
		Layout: bgl,
		Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: ubo, Offset: 0, Size: 48},
			{Binding: 1, TextureView: rgbViewB},
			{Binding: 2, TextureView: rgbViewA},
			{Binding: 3, TextureView: gbViewB},
			{Binding: 4, TextureView: gbViewA},
			{Binding: 5, Sampler: sampLin},
			{Binding: 6, Sampler: sampNear},
		},
	})
	must(err)
	defer bgBA.Release()

	uploadInitialPair := func(slotA, slotB int) {
		_ = queue.WriteTexture(&wgpu.ImageCopyTexture{Texture: rgbTexA}, ring.RGBFrames[slotA],
			&wgpu.ImageDataLayout{BytesPerRow: stageWidth * 4, RowsPerImage: stageHeight},
			&wgpu.Extent3D{Width: stageWidth, Height: stageHeight, DepthOrArrayLayers: 1})
		_ = queue.WriteTexture(&wgpu.ImageCopyTexture{Texture: rgbTexB}, ring.RGBFrames[slotB],
			&wgpu.ImageDataLayout{BytesPerRow: stageWidth * 4, RowsPerImage: stageHeight},
			&wgpu.Extent3D{Width: stageWidth, Height: stageHeight, DepthOrArrayLayers: 1})
		_ = queue.WriteTexture(&wgpu.ImageCopyTexture{Texture: gbTexA}, ring.GBuffFrames[slotA],
			&wgpu.ImageDataLayout{BytesPerRow: gbWidth * 8, RowsPerImage: gbHeight},
			&wgpu.Extent3D{Width: gbWidth, Height: gbHeight, DepthOrArrayLayers: 1})
		_ = queue.WriteTexture(&wgpu.ImageCopyTexture{Texture: gbTexB}, ring.GBuffFrames[slotB],
			&wgpu.ImageDataLayout{BytesPerRow: gbWidth * 8, RowsPerImage: gbHeight},
			&wgpu.Extent3D{Width: gbWidth, Height: gbHeight, DepthOrArrayLayers: 1})
	}

	uploadNextToB := func(slot int, toTexA bool) {
		rTex, gTex := rgbTexB, gbTexB
		if toTexA {
			rTex, gTex = rgbTexA, gbTexA
		}
		_ = queue.WriteTexture(&wgpu.ImageCopyTexture{Texture: rTex}, ring.RGBFrames[slot],
			&wgpu.ImageDataLayout{BytesPerRow: stageWidth * 4, RowsPerImage: stageHeight},
			&wgpu.Extent3D{Width: stageWidth, Height: stageHeight, DepthOrArrayLayers: 1})
		_ = queue.WriteTexture(&wgpu.ImageCopyTexture{Texture: gTex}, ring.GBuffFrames[slot],
			&wgpu.ImageDataLayout{BytesPerRow: gbWidth * 8, RowsPerImage: gbHeight},
			&wgpu.Extent3D{Width: gbWidth, Height: gbHeight, DepthOrArrayLayers: 1})
	}

	writeUniforms := func(alpha, beatPos, kick, snare, mode, sweep float32) {
		var b [48]byte
		fov := float32(manifest.FovRad)
		if fov <= 0 {
			fov = float32(camFovRad)
		}
		nearP := float32(manifest.NearPlane)
		farP := float32(manifest.FarPlane)
		if farP <= nearP {
			nearP, farP = float32(camNearPlane), float32(camFarPlane)
		}
		vals := [12]float32{
			alpha, beatPos, kick, snare, mode, 1.35,
			fov, nearP, farP,
			float32(stageWidth) / float32(stageHeight), sweep, 0,
		}
		for i, v := range vals {
			binary.LittleEndian.PutUint32(b[i*4:(i+1)*4], math.Float32bits(v))
		}
		_ = queue.WriteBuffer(ubo, 0, b[:])
	}

	renderFrame := func(activeBG *wgpu.BindGroup) {
		enc, err := device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "Comp4KEnc"})
		must(err)
		rp, err := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{
			Label: "Comp4KPass",
			ColorAttachments: []wgpu.RenderPassColorAttachment{
				{View: outView, LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpStore},
			},
		})
		must(err)
		rp.SetPipeline(pipe)
		rp.SetBindGroup(0, activeBG, nil)
		rp.Draw(gputypes.DrawArgs{VertexCount: 3, InstanceCount: 1})
		_ = rp.End()
		cb, err := enc.Finish()
		must(err)
		_, err = queue.Submit(cb)
		must(err)
		_ = device.WaitIdle()
	}

	saveOutPNG := func(name string) {
		bytesPerRow := uint32((stageWidth*4 + 255) &^ 255)
		bufSize := uint64(bytesPerRow * stageHeight)
		stBuf, err := device.CreateBuffer(&wgpu.BufferDescriptor{
			Label: "OutReadStage", Size: bufSize,
			Usage: gputypes.BufferUsageCopyDst | gputypes.BufferUsageMapRead,
		})
		must(err)
		defer stBuf.Release()

		enc, err := device.CreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: "CopyOutEnc"})
		must(err)
		enc.TransitionTextures([]wgpu.TextureBarrier{
			{Texture: outTex, Usage: wgpu.TextureUsageTransition{OldUsage: gputypes.TextureUsageRenderAttachment, NewUsage: gputypes.TextureUsageCopySrc}},
		})
		enc.CopyTextureToBuffer(outTex, stBuf, []wgpu.BufferTextureCopy{
			{
				BufferLayout: wgpu.ImageDataLayout{BytesPerRow: bytesPerRow, RowsPerImage: stageHeight},
				TextureBase:  wgpu.ImageCopyTexture{Texture: outTex},
				Size:         wgpu.Extent3D{Width: stageWidth, Height: stageHeight, DepthOrArrayLayers: 1},
			},
		})
		enc.TransitionTextures([]wgpu.TextureBarrier{
			{Texture: outTex, Usage: wgpu.TextureUsageTransition{OldUsage: gputypes.TextureUsageCopySrc, NewUsage: gputypes.TextureUsageRenderAttachment}},
		})
		cb, err := enc.Finish()
		must(err)
		_, err = queue.Submit(cb)
		must(err)
		_ = device.WaitIdle()

		must(stBuf.Map(context.Background(), wgpu.MapModeRead, 0, bufSize))
		defer stBuf.Unmap()
		rng, err := stBuf.MappedRange(0, bufSize)
		must(err)
		raw := rng.Bytes()

		// Save downsampled 1920x1080 fast-review PNG alongside full pipeline 4K execution
		img := image.NewNRGBA(image.Rect(0, 0, 1920, 1080))
		for y := 0; y < 1080; y++ {
			srcY := y * 2
			rowOff := srcY * int(bytesPerRow)
			dstRow := y * img.Stride
			for x := 0; x < 1920; x++ {
				srcX := x * 2 * 4
				copy(img.Pix[dstRow+x*4:dstRow+x*4+4], raw[rowOff+srcX:rowOff+srcX+4])
			}
		}
		f, err := os.Create(filepath.Join(outDir, name))
		must(err)
		encPNG := png.Encoder{CompressionLevel: png.BestSpeed}
		must(encPNG.Encode(f, img))
		_ = f.Close()
	}

	// Render 3 visual proof stills (using frame 10 -> beat offset inside ring)
	uploadInitialPair(10, 11)
	writeUniforms(0.35, 0.72, 0.95, 0.65, 0.0, 0.35)
	renderFrame(bgAB)
	saveOutPNG(*outPrefix + "void_relight_lasers.png")

	writeUniforms(0.35, 0.72, 0.85, 0.35, 1.0, -0.25)
	renderFrame(bgAB)
	saveOutPNG(*outPrefix + "highkey_sky_swap.png")

	// Also export decoded G-buffer debug visual (Left=Depth, Right=Normals)
	gbImg := image.NewNRGBA(image.Rect(0, 0, gbWidth*2, gbHeight))
	gf := ring.GBuffFrames[10]
	for y := 0; y < gbHeight; y++ {
		for x := 0; x < gbWidth; x++ {
			off := (y*gbWidth + x) * 8
			d := float16ToFloat32(binary.LittleEndian.Uint16(gf[off+0 : off+2]))
			nx := float16ToFloat32(binary.LittleEndian.Uint16(gf[off+2 : off+4]))
			ny := float16ToFloat32(binary.LittleEndian.Uint16(gf[off+4 : off+6]))
			mt := float16ToFloat32(binary.LittleEndian.Uint16(gf[off+6 : off+8]))
			// Left half: depth mapped cleanly + matte
			dv := uint8(clamp01(d*1.35) * 255)
			gbImg.Pix[y*gbImg.Stride+x*4+0] = dv
			gbImg.Pix[y*gbImg.Stride+x*4+1] = uint8(clamp01(mt) * 200)
			gbImg.Pix[y*gbImg.Stride+x*4+2] = dv
			gbImg.Pix[y*gbImg.Stride+x*4+3] = 255
			// Right half: decoded world normal RGB
			n3 := octDecodeCPU(nx, ny)
			rx := x + gbWidth
			if mt > 0.35 {
				gbImg.Pix[y*gbImg.Stride+rx*4+0] = uint8(clamp01(n3[0]*0.5+0.5) * 255)
				gbImg.Pix[y*gbImg.Stride+rx*4+1] = uint8(clamp01(n3[1]*0.5+0.5) * 255)
				gbImg.Pix[y*gbImg.Stride+rx*4+2] = uint8(clamp01(n3[2]*0.5+0.5) * 255)
			} else {
				gbImg.Pix[y*gbImg.Stride+rx*4+2] = 20
			}
			gbImg.Pix[y*gbImg.Stride+rx*4+3] = 255
		}
	}
	fGB, err := os.Create(filepath.Join(outDir, *outPrefix+"gbuff_debug.png"))
	must(err)
	must(png.Encode(fGB, gbImg))
	_ = fGB.Close()

	// === Benchmark 240 frames @ native 4K (3840x2160) ===
	// Measure both (1) Pure 4K compositor GPU pass (ring already resident on GPU / async zero-copy) and
	// (2) Single-slot 4K RGBA8 ping-pong upload + 4K composite every 4 display frames (30fps plate @ 120Hz).
	fmt.Println("=== Spike B: Native 4K (3840x2160) Compositor Benchmark (240 frames) ===")
	pureTimesMs := make([]float64, 240)
	for i := 0; i < 240; i++ {
		beat := float64(i) * (136.0 / 60.0 / 120.0)
		w := warpBeatToFrame(beat, 0, ringCount)
		kick := float32(math.Exp(-math.Mod(beat, 1.0) * 4.5))
		snare := float32(0.0)
		if math.Mod(beat, 2.0) >= 1.0 {
			snare = float32(math.Exp(-math.Mod(beat, 1.0) * 5.0))
		}
		writeUniforms(w.BlendAlpha, float32(beat), kick, snare, float32((i/120)%2), float32(i)*0.03)
		t0 := time.Now()
		renderFrame(bgAB)
		pureTimesMs[i] = float64(time.Since(t0).Microseconds()) / 1000.0
	}
	sort.Float64s(pureTimesMs)
	pureP50 := pureTimesMs[len(pureTimesMs)*50/100]
	pureP99 := pureTimesMs[len(pureTimesMs)*99/100]

	frameTimesMs := make([]float64, 240)
	vramPeak := vramBaseline
	flipped := false
	for i := 0; i < 240; i++ {
		t0 := time.Now()
		beat := float64(i) * (120.0 / 60.0 / 120.0)
		w := warpBeatToFrame(beat, 0, ringCount)
		if i%4 == 0 {
			flipped = !flipped
			uploadNextToB(w.FrameB, flipped)
		}
		kick := float32(math.Exp(-math.Mod(beat, 1.0) * 4.5))
		snare := float32(0.0)
		if math.Mod(beat, 2.0) >= 1.0 {
			snare = float32(math.Exp(-math.Mod(beat, 1.0) * 5.0))
		}
		writeUniforms(w.BlendAlpha, float32(beat), kick, snare, float32((i/120)%2), float32(i)*0.03)
		activeBG := bgAB
		if flipped {
			activeBG = bgBA
		}
		renderFrame(activeBG)
		frameTimesMs[i] = float64(time.Since(t0).Microseconds()) / 1000.0
		if i == 120 {
			if cur := queryVRAMUsedMB(); cur > vramPeak {
				vramPeak = cur
			}
		}
	}
	sort.Float64s(frameTimesMs)
	p50 := frameTimesMs[len(frameTimesMs)*50/100]
	p95 := frameTimesMs[len(frameTimesMs)*95/100]
	p99 := frameTimesMs[len(frameTimesMs)*99/100]

	if *loopSec > 0 {
		fmt.Printf("=== Continuous 4K Stage Loop (%ds) for Spike E GPU Sharing ===\n", *loopSec)
		tEnd := time.Now().Add(time.Duration(*loopSec) * time.Second)
		var winSamples []float64
		winStart := time.Now()
		winIdx := 0
		for time.Now().Before(tEnd) {
			t0 := time.Now()
			beat := float64(winIdx) * (128.0 / 60.0 / 120.0)
			w := warpBeatToFrame(beat, 0, ringCount)
			if winIdx%4 == 0 {
				flipped = !flipped
				uploadNextToB(w.FrameB, flipped)
			}
			kick := float32(math.Exp(-math.Mod(beat, 1.0) * 4.5))
			writeUniforms(w.BlendAlpha, float32(beat), kick, 0.25, 0.0, float32(winIdx)*0.03)
			activeBG := bgAB
			if flipped {
				activeBG = bgBA
			}
			renderFrame(activeBG)
			winSamples = append(winSamples, float64(time.Since(t0).Microseconds())/1000.0)
			winIdx++
			if time.Since(winStart) >= 2*time.Second {
				sort.Float64s(winSamples)
				n := len(winSamples)
				fmt.Printf("[STAGE_WIN] frames=%d p50=%.2f ms p95=%.2f ms p99=%.2f ms vram=%d MiB\n",
					n, winSamples[n*50/100], winSamples[n*95/100], winSamples[n*99/100], queryVRAMUsedMB())
				winSamples = winSamples[:0]
				winStart = time.Now()
			}
		}
	}

	report := BenchReport{
		PlateGenSec:      genM.TotalGenSec,
		GPURenderMs:      genM.GPURenderMs,
		NVENCEncodeMs:    genM.NVENCEncodeMs,
		RGBSizeMB:        genM.RGBSizeMB,
		GBuffSizeMB:      genM.GBuffSizeMB,
		RGBDecodeFPS:     ring.RGBDecodeFPS,
		GBuffDecodeFPS:   ring.GBuffDecodeFPS,
		DepthMeanErrM:    ring.DepthMeanErrM,
		DepthP99ErrM:     ring.DepthP99ErrM,
		NormalMeanDeg:    ring.NormalMeanDeg,
		NormalP95Deg:     ring.NormalP95Deg,
		MatteIoU:         ring.MatteIoU,
		BeatWarpChecks:   beatChecks,
		Comp4K_PureP50Ms: pureP50,
		Comp4K_PureP99Ms: pureP99,
		Comp4K_P50Ms:     p50,
		Comp4K_P95Ms:     p95,
		Comp4K_P99Ms:     p99,
		Comp4K_MaxFPS:    1000.0 / pureP50,
		VRAMBaselineMB:   vramBaseline,
		VRAMStagePeakMB:  vramPeak,
		VRAMStageDeltaMB: vramPeak - vramBaseline,
	}
	repBytes, _ := json.MarshalIndent(report, "", "  ")
	_ = os.WriteFile(filepath.Join(outDir, *outPrefix+"bench_report.json"), repBytes, 0o644)

	fmt.Printf("4K Compositor (GPU-resident ring): p50=%.2f ms (%.0f FPS) | p99=%.2f ms\n", pureP50, 1000.0/pureP50, pureP99)
	fmt.Printf("4K Compositor (with 33MB 1-slot sync upload every 4th frame): p50=%.2f ms | p95=%.2f ms | p99=%.2f ms\n", p50, p95, p99)
	fmt.Printf("VRAM: baseline=%d MiB -> peak=%d MiB (Stage delta=%d MiB)\n", vramBaseline, vramPeak, vramPeak-vramBaseline)
	fmt.Println("Saved proof stills + bench_report.json in spikes/spike-b-compositor/out/")
}
