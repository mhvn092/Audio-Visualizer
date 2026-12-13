package wgpu

import (
	"fmt"

	"github.com/gogpu/naga"
	"github.com/gogpu/wgpu"
)

func compileWGSL(device *wgpu.Device, label, src string) (*wgpu.ShaderModule, error) {
	spvBytes, err := naga.Compile(src)
	if err != nil {
		return nil, fmt.Errorf("naga compile %s: %w", label, err)
	}
	u32s := make([]uint32, len(spvBytes)/4)
	for i := range u32s {
		o := i * 4
		u32s[i] = uint32(spvBytes[o]) |
			uint32(spvBytes[o+1])<<8 |
			uint32(spvBytes[o+2])<<16 |
			uint32(spvBytes[o+3])<<24
	}
	return device.CreateShaderModule(&wgpu.ShaderModuleDescriptor{
		Label: label,
		SPIRV: u32s,
	})
}

// compositeWGSL performs depth-aware bilateral upscaling from the scaled SDF target,
// temporal accumulation with 3x3 neighborhood clamping (TAAU), and screen-space
// transitions (crossfade, glitch cut, flash) when switching acts (Task 3, Task 6).
const compositeWGSL = `
struct CompositeParams {
    sdfTexelSize: vec2<f32>,
    temporalAlpha: f32,
    transitionProg: f32, // 0..1 (1.0 = no active transition)
    transitionKind: f32, // 0=crossfade, 1=glitch, 2=flash
    time: f32,
    pad0: f32,
    pad1: f32,
};

@group(0) @binding(0) var<uniform> cp: CompositeParams;
@group(0) @binding(1) var sdfTex: texture_2d<f32>;
@group(0) @binding(2) var historyTex: texture_2d<f32>;
@group(0) @binding(3) var linearSamp: sampler;

struct VSOut {
    @builtin(position) pos: vec4<f32>,
    @location(0) uv: vec2<f32>,
};

@vertex
fn vs_fullscreen(@builtin(vertex_index) vid: u32) -> VSOut {
    var pos = vec2<f32>(-1.0, -1.0);
    if (vid == 1u) { pos = vec2<f32>(3.0, -1.0); }
    else if (vid == 2u) { pos = vec2<f32>(-1.0, 3.0); }
    var out: VSOut;
    out.pos = vec4<f32>(pos, 0.0, 1.0);
    out.uv = vec2<f32>(pos.x * 0.5 + 0.5, 0.5 - pos.y * 0.5);
    return out;
}

fn sanitizeHDR(v: vec3<f32>) -> vec3<f32> {
    var out = vec3<f32>(0.0);
    if (v.r >= 0.0 && v.r <= 65000.0) { out.r = v.r; }
    if (v.g >= 0.0 && v.g <= 65000.0) { out.g = v.g; }
    if (v.b >= 0.0 && v.b <= 65000.0) { out.b = v.b; }
    return out;
}

@fragment
fn fs_composite(in: VSOut) -> @location(0) vec4<f32> {
    var uv = in.uv;
    let prog = clamp(cp.transitionProg, 0.0, 1.0);
    let kind = i32(round(cp.transitionKind));

    // Screen-space glitch displacement during act cut (Task 6)
    if (prog < 1.0 && kind == 1) {
        let env = 4.0 * prog * (1.0 - prog);
        let band = floor(uv.y * 28.0 + cp.time * 19.0);
        let sliceShift = (fract(sin(band * 91.7) * 43758.5) - 0.5) * 0.06 * env;
        uv.x = clamp(uv.x + sliceShift, 0.0, 1.0);
    }

    let d = cp.sdfTexelSize;
    let centerSample = textureSampleLevel(sdfTex, linearSamp, uv, 0.0);

    // At native 1:1 resolution (temporalAlpha >= 0.999), pass through crisp center sample directly
    // without 3x3 bilateral blur or un-reprojected ghosting.
    if (cp.temporalAlpha >= 0.999) {
        var direct = sanitizeHDR(centerSample.rgb);
        if (prog < 1.0 && kind == 2) {
            let flashEnv = 4.0 * prog * (1.0 - prog);
            direct += vec3<f32>(0.35, 0.32, 0.28) * flashEnv;
        }
        return vec4<f32>(sanitizeHDR(direct), 1.0);
    }

    let centerDepth = clamp(centerSample.a, 0.0, 100.0);

    // 3x3 depth-aware bilateral upscale + neighborhood min/max box for temporal clamping
    var accumCol = vec3<f32>(0.0);
    var weightSum = 0.0;
    var boxMin = vec3<f32>(1e6);
    var boxMax = vec3<f32>(-1e6);

    for (var oy: i32 = -1; oy <= 1; oy = oy + 1) {
        for (var ox: i32 = -1; ox <= 1; ox = ox + 1) {
            let offset = vec2<f32>(f32(ox), f32(oy)) * d;
            let s = textureSampleLevel(sdfTex, linearSamp, uv + offset, 0.0);
            let col = sanitizeHDR(s.rgb);
            let sDepth = clamp(s.a, 0.0, 100.0);
            let depthDiff = abs(sDepth - centerDepth);
            let spatialW = select(0.5, 1.0, ox == 0 && oy == 0);
            let depthW = exp(-depthDiff * 6.0);
            let w = spatialW * depthW;

            accumCol += col * w;
            weightSum += w;
            boxMin = min(boxMin, col);
            boxMax = max(boxMax, col);
        }
    }

    var upscaled = accumCol / max(weightSum, 0.0001);
    var blended = upscaled;

    // Temporal accumulation with neighborhood clamp to eliminate ghosting
    if (cp.temporalAlpha < 0.999) {
        let histRaw = sanitizeHDR(textureSampleLevel(historyTex, linearSamp, in.uv, 0.0).rgb);
        let margin = (boxMax - boxMin) * 0.25 + vec3<f32>(0.02);
        let histClamped = clamp(histRaw, boxMin - margin, boxMax + margin);
        blended = mix(histClamped, upscaled, cp.temporalAlpha);

        // Screen-space crossfade or flash during act transition
        if (prog < 1.0) {
            if (kind == 0) {
                blended = mix(histRaw, upscaled, prog);
            } else if (kind == 2) {
                let flashEnv = 4.0 * prog * (1.0 - prog);
                blended += vec3<f32>(0.35, 0.32, 0.28) * flashEnv;
            }
        }
    }

    return vec4<f32>(sanitizeHDR(blended), 1.0);
}
`

const bloomWGSL = `
struct BloomParams {
    texelSize: vec2<f32>,
    threshold: f32,
    softKnee: f32,
    mipLevel: f32,
    upsampleScale: f32,
    pad0: f32,
    pad1: f32,
};

@group(0) @binding(0) var<uniform> bp: BloomParams;
@group(0) @binding(1) var srcTex: texture_2d<f32>;
@group(0) @binding(2) var samp: sampler;

struct VSOut {
    @builtin(position) pos: vec4<f32>,
    @location(0) uv: vec2<f32>,
};

@vertex
fn vs_fullscreen(@builtin(vertex_index) vid: u32) -> VSOut {
    var pos = vec2<f32>(-1.0, -1.0);
    if (vid == 1u) { pos = vec2<f32>(3.0, -1.0); }
    else if (vid == 2u) { pos = vec2<f32>(-1.0, 3.0); }
    var out: VSOut;
    out.pos = vec4<f32>(pos, 0.0, 1.0);
    out.uv = vec2<f32>(pos.x * 0.5 + 0.5, 0.5 - pos.y * 0.5);
    return out;
}

fn luma(c: vec3<f32>) -> f32 {
    return dot(c, vec3<f32>(0.2126, 0.7152, 0.0722));
}

fn karisWeight(c: vec3<f32>) -> f32 {
    return 1.0 / (1.0 + luma(c));
}

fn softThreshold(c: vec3<f32>, threshold: f32, knee: f32) -> vec3<f32> {
    let br = max(c.r, max(c.g, c.b));
    let soft = clamp(br - threshold + knee, 0.0, 2.0 * knee);
    let contrib = (soft * soft) / (4.0 * knee + 0.0001);
    let w = max(contrib, br - threshold) / max(br, 0.0001);
    return c * max(w, 0.0);
}

@fragment
fn fs_downsample(in: VSOut) -> @location(0) vec4<f32> {
    let uv = in.uv;
    let d = bp.texelSize;

    let a = textureSampleLevel(srcTex, samp, uv + vec2<f32>(-2.0, -2.0) * d, 0.0).rgb;
    let b = textureSampleLevel(srcTex, samp, uv + vec2<f32>( 0.0, -2.0) * d, 0.0).rgb;
    let c = textureSampleLevel(srcTex, samp, uv + vec2<f32>( 2.0, -2.0) * d, 0.0).rgb;
    let d0 = textureSampleLevel(srcTex, samp, uv + vec2<f32>(-1.0, -1.0) * d, 0.0).rgb;
    let e = textureSampleLevel(srcTex, samp, uv + vec2<f32>( 1.0, -1.0) * d, 0.0).rgb;
    let f = textureSampleLevel(srcTex, samp, uv + vec2<f32>(-2.0,  0.0) * d, 0.0).rgb;
    let g = textureSampleLevel(srcTex, samp, uv, 0.0).rgb;
    let h = textureSampleLevel(srcTex, samp, uv + vec2<f32>( 2.0,  0.0) * d, 0.0).rgb;
    let i = textureSampleLevel(srcTex, samp, uv + vec2<f32>(-1.0,  1.0) * d, 0.0).rgb;
    let j = textureSampleLevel(srcTex, samp, uv + vec2<f32>( 1.0,  1.0) * d, 0.0).rgb;
    let k = textureSampleLevel(srcTex, samp, uv + vec2<f32>(-2.0,  2.0) * d, 0.0).rgb;
    let l = textureSampleLevel(srcTex, samp, uv + vec2<f32>( 0.0,  2.0) * d, 0.0).rgb;
    let m = textureSampleLevel(srcTex, samp, uv + vec2<f32>( 2.0,  2.0) * d, 0.0).rgb;

    var outCol = vec3<f32>(0.0);
    if (bp.mipLevel < 0.5) {
        let g0 = (d0 + e + i + j) * 0.25;
        let g1 = (a + b + g + f) * 0.25;
        let g2 = (b + c + h + g) * 0.25;
        let g3 = (f + g + l + k) * 0.25;
        let g4 = (g + h + m + l) * 0.25;

        let w0 = karisWeight(g0);
        let w1 = karisWeight(g1);
        let w2 = karisWeight(g2);
        let w3 = karisWeight(g3);
        let w4 = karisWeight(g4);

        let kw = g0 * w0 * 0.5 + (g1 * w1 + g2 * w2 + g3 * w3 + g4 * w4) * 0.125;
        let wSum = w0 * 0.5 + (w1 + w2 + w3 + w4) * 0.125;
        outCol = softThreshold(kw / max(wSum, 0.0001), bp.threshold, bp.softKnee);
    } else {
        outCol = g * 0.125;
        outCol += (a + c + k + m) * 0.03125;
        outCol += (b + f + h + l) * 0.0625;
        outCol += (d0 + e + i + j) * 0.125;
    }
    return vec4<f32>(outCol, 1.0);
}

@fragment
fn fs_upsample(in: VSOut) -> @location(0) vec4<f32> {
    let uv = in.uv;
    let d = bp.texelSize * bp.upsampleScale;

    let s0 = textureSampleLevel(srcTex, samp, uv + vec2<f32>(-d.x, -d.y), 0.0).rgb;
    let s1 = textureSampleLevel(srcTex, samp, uv + vec2<f32>( 0.0, -d.y), 0.0).rgb * 2.0;
    let s2 = textureSampleLevel(srcTex, samp, uv + vec2<f32>( d.x, -d.y), 0.0).rgb;
    let s3 = textureSampleLevel(srcTex, samp, uv + vec2<f32>(-d.x,  0.0), 0.0).rgb * 2.0;
    let s4 = textureSampleLevel(srcTex, samp, uv, 0.0).rgb * 4.0;
    let s5 = textureSampleLevel(srcTex, samp, uv + vec2<f32>( d.x,  0.0), 0.0).rgb * 2.0;
    let s6 = textureSampleLevel(srcTex, samp, uv + vec2<f32>(-d.x,  d.y), 0.0).rgb;
    let s7 = textureSampleLevel(srcTex, samp, uv + vec2<f32>( 0.0,  d.y), 0.0).rgb * 2.0;
    let s8 = textureSampleLevel(srcTex, samp, uv + vec2<f32>( d.x,  d.y), 0.0).rgb;

    let tent = (s0 + s1 + s2 + s3 + s4 + s5 + s6 + s7 + s8) * (1.0 / 16.0);
    return vec4<f32>(tent, 1.0);
}
`

const finishWGSL = `
struct FinishParams {
    resolution: vec2<f32>,
    time: f32,
    frameIdx: f32,
    exposure: f32,
    bloomStrength: f32,
    chromAb: f32,
    grainStrength: f32,
    testMode: f32,    // 0.0 = normal, 1.0 = 0-5% gray ramp test pattern (-testpattern=ramp)
    showHUD: f32,     // 1.0 = show beat indicator bar
    beatPhase: f32,   // 0..1
    renderScale: f32, // 0.5..1.0
};

@group(0) @binding(0) var<uniform> fp: FinishParams;
@group(0) @binding(1) var sceneTex: texture_2d<f32>;
@group(0) @binding(2) var bloomTex: texture_2d<f32>;
@group(0) @binding(3) var lutTex: texture_3d<f32>;
@group(0) @binding(4) var blueNoiseTex: texture_2d<f32>;
@group(0) @binding(5) var linearSamp: sampler;

struct VSOut {
    @builtin(position) pos: vec4<f32>,
    @location(0) uv: vec2<f32>,
};

@vertex
fn vs_finish(@builtin(vertex_index) vid: u32) -> VSOut {
    var pos = vec2<f32>(-1.0, -1.0);
    if (vid == 1u) { pos = vec2<f32>(3.0, -1.0); }
    else if (vid == 2u) { pos = vec2<f32>(-1.0, 3.0); }
    var out: VSOut;
    out.pos = vec4<f32>(pos, 0.0, 1.0);
    out.uv = vec2<f32>(pos.x * 0.5 + 0.5, 0.5 - pos.y * 0.5);
    return out;
}

fn agxDefaultContrastApprox(x: vec3<f32>) -> vec3<f32> {
    let x2 = x * x;
    let x4 = x2 * x2;
    return 15.5 * x4 * x2 - 40.14 * x4 * x + 31.96 * x4 - 6.868 * x2 * x + 0.4298 * x2 + 0.1191 * x - 0.00232;
}

fn agxTonemap(val: vec3<f32>) -> vec3<f32> {
    let agxMat = mat3x3<f32>(
        vec3<f32>(0.842479062253094, 0.0423282422610123, 0.0423756549057051),
        vec3<f32>(0.0784335999999992, 0.878468636469772,  0.0784336),
        vec3<f32>(0.0792237451477643, 0.0791661274605434, 0.879142973793104)
    );
    let agxMatInv = mat3x3<f32>(
        vec3<f32>( 1.19687900512017,  -0.0528968517574562, -0.0529716355144438),
        vec3<f32>(-0.0980208811401368, 1.15190312990417,   -0.0980434501171241),
        vec3<f32>(-0.0990297440797205, -0.0989611768448433, 1.15107367264116)
    );

    let minEv = -12.47393;
    let maxEv = 4.026069;

    var v = agxMat * max(val, vec3<f32>(1e-6));
    v = clamp((log2(v) - minEv) / (maxEv - minEv), vec3<f32>(0.0), vec3<f32>(1.0));
    v = agxDefaultContrastApprox(v);
    return clamp(agxMatInv * v, vec3<f32>(0.0), vec3<f32>(1.0));
}

@fragment
fn fs_finish(in: VSOut) -> @location(0) vec4<f32> {
    let uv = in.uv;

    // Blue-noise dither sample (64x64 texture, offset per frame)
    let ditherUV = fract((in.pos.xy + vec2<f32>(fp.frameIdx * 23.0, fp.frameIdx * 41.0)) / 64.0);
    let bnSample = textureSampleLevel(blueNoiseTex, linearSamp, ditherUV, 0.0).rgb;
    // Triangular-PDF blue noise dither in [-1/255, +1/255]
    let dither = (bnSample.r + bnSample.g - 1.0) / 255.0;

    // 0-5% gray ramp test pattern (-testpattern=ramp) (Task 5 / Acceptance Criterion 4)
    if (fp.testMode > 0.5) {
        let ramp = uv.x * 0.05;
        let dithered = clamp(vec3<f32>(ramp + dither), vec3<f32>(0.0), vec3<f32>(1.0));
        return vec4<f32>(dithered, 1.0);
    }

    let centered = uv - vec2<f32>(0.5, 0.5);
    let dist2 = dot(centered, centered);

    // Subtle radial chromatic aberration (<= 0.5% at corners)
    let caOffset = centered * dist2 * fp.chromAb;
    let rScene = textureSampleLevel(sceneTex, linearSamp, clamp(uv + caOffset, vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).r;
    let gScene = textureSampleLevel(sceneTex, linearSamp, uv, 0.0).g;
    let bScene = textureSampleLevel(sceneTex, linearSamp, clamp(uv - caOffset, vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).b;
    let sceneCol = vec3<f32>(rScene, gScene, bScene);

    let bloomCol = textureSampleLevel(bloomTex, linearSamp, uv, 0.0).rgb;

    // Energy-conserving bloom mix (Task 4)
    let hdr = mix(sceneCol, bloomCol, fp.bloomStrength) * fp.exposure;

    // AgX tonemap (Task 5)
    var mapped = agxTonemap(hdr);

    // 33^3 3D LUT grading per world (Task 5)
    let lutCoord = mapped * (32.0 / 33.0) + (0.5 / 33.0);
    mapped = textureSampleLevel(lutTex, linearSamp, lutCoord, 0.0).rgb;

    // Vignette
    let vig = clamp(1.0 - dist2 * 0.95, 0.0, 1.0);
    mapped *= vig;

    // 24 Hz luma-weighted film grain
    let grainFrame = floor(fp.time * 24.0);
    let noiseUV = fract((uv * fp.resolution + vec2<f32>(grainFrame * 37.0, grainFrame * 17.0)) / 64.0);
    let bn = textureSampleLevel(blueNoiseTex, linearSamp, noiseUV, 0.0).rgb;
    let lumaVal = dot(mapped, vec3<f32>(0.2126, 0.7152, 0.0722));
    let lumaWeight = 4.0 * lumaVal * (1.0 - lumaVal);
    mapped += (bn.r - 0.5) * fp.grainStrength * lumaWeight;

    // Blue-noise dither before 8-bit swapchain write
    mapped += vec3<f32>(dither);

    // Optional F3 HUD visual indicator bar in top-left corner
    if (fp.showHUD > 0.5 && in.pos.x >= 16.0 && in.pos.x <= 240.0 && in.pos.y >= 16.0 && in.pos.y <= 36.0) {
        let barUV = (in.pos.x - 16.0) / 224.0;
        var phaseDist = abs(fp.beatPhase);
        if (phaseDist > 0.5) {
            phaseDist = 1.0 - phaseDist;
        }
        let beatPulse = clamp(1.0 - phaseDist * 6.0, 0.0, 1.0);
        if (in.pos.y <= 24.0) {
            // Top bar: RenderScale meter
            let fill = select(0.15, 0.85, barUV <= fp.renderScale);
            mapped = vec3<f32>(0.1, 0.75, 0.95) * fill;
        } else {
            // Bottom bar: Beat phase pulse
            let fill = select(0.15, 0.95, barUV <= fp.beatPhase);
            mapped = mix(vec3<f32>(0.2, 0.5, 0.9) * fill, vec3<f32>(1.0, 0.9, 0.6), beatPulse * 0.7);
        }
    }

    return vec4<f32>(clamp(mapped, vec3<f32>(0.0), vec3<f32>(1.0)), 1.0);
}
`
