// Phase 7 Stage — 4K Relightable G-Buffer Compositor & Unified Optics WGSL Shader.
// Inputs: beat-warped rgbA/rgbB + half-res RGBA16F gbA/gbB (viewZ, octNormalXY, matte).
// Features:
//  - Time-elastic beat-warped frame blending (hermite curve controlled by blendAlpha & rate)
//  - Live backdrop swapping behind VoidMode plates (low-key Void / high-key cyclorama / mist horizon)
//  - Depth-occluded volumetric beams & native-4K laser fans behind foreground geometry
//  - World-Normal dynamic relighting from DirectorFrame Lights, Lasers, and Sky Bounce
//  - Unified AgX tonemap, exposure EV, safety-dimmed flash, and triangular-PDF dither

struct StageCompUniforms {
    blendAlpha: f32,
    beatPos: f32,
    kickPulse: f32,
    snareFlash: f32,

    backdropMode: f32,  // 0.0 = low-key Void, 1.0 = high-key sky, 2.0 = mist horizon
    relightGain: f32,
    dimFactor: f32,     // safety limiter plate dimming factor
    exposureEV: f32,

    fovRad: f32,
    nearPlane: f32,
    farPlane: f32,
    aspect: f32,

    laserSweep: f32,
    laserGain: f32,
    hazeDensity: f32,
    contrast: f32,

    keyColor: vec4<f32>,    // rgb + keyGain in .w
    rimColor: vec4<f32>,    // rgb + rimGain in .w
    accentColor: vec4<f32>, // rgb + grain in .w
    bgColor: vec4<f32>,     // rgb + plateOpacity in .w
};

@group(0) @binding(0) var<uniform> u: StageCompUniforms;
@group(0) @binding(1) var rgbA: texture_2d<f32>;
@group(0) @binding(2) var rgbB: texture_2d<f32>;
@group(0) @binding(3) var gbA: texture_2d<f32>;
@group(0) @binding(4) var gbB: texture_2d<f32>;
@group(0) @binding(5) var sampLin: sampler;
@group(0) @binding(6) var sampNear: sampler;

struct VSOut {
    @builtin(position) pos: vec4<f32>,
    @location(0) uv: vec2<f32>,
};

@vertex
fn vs_stage_comp(@builtin(vertex_index) vid: u32) -> VSOut {
    var p = vec2<f32>(-1.0, -1.0);
    if (vid == 1u) { p = vec2<f32>(3.0, -1.0); }
    else if (vid == 2u) { p = vec2<f32>(-1.0, 3.0); }
    var out: VSOut;
    out.pos = vec4<f32>(p, 0.0, 1.0);
    out.uv = vec2<f32>(p.x * 0.5 + 0.5, 0.5 - p.y * 0.5);
    return out;
}

fn octDecode(e: vec2<f32>) -> vec3<f32> {
    let f = e * 2.0 - 1.0;
    var n = vec3<f32>(f.x, f.y, 1.0 - abs(f.x) - abs(f.y));
    if (n.z < 0.0) {
        let signNotZero = vec2<f32>(select(-1.0, 1.0, n.x >= 0.0), select(-1.0, 1.0, n.y >= 0.0));
        let folded = (1.0 - abs(n.yx)) * signNotZero;
        n.x = folded.x;
        n.y = folded.y;
    }
    return normalize(n);
}

fn evalBackdrop(uv: vec2<f32>, rd: vec3<f32>) -> vec3<f32> {
    if (u.backdropMode < 0.5) {
        // True concert-stage void with subtle floor horizon bounce
        let horizon = exp(-abs(uv.y - 0.78) * 22.0) * 0.018;
        return vec3<f32>(0.004, 0.005, 0.008) + u.accentColor.rgb * horizon;
    }
    if (u.backdropMode > 1.5) {
        // Mist mode (paper / fog depth veil)
        let grad = mix(u.bgColor.rgb * 0.85, u.bgColor.rgb * 0.55, uv.y);
        return grad + u.accentColor.rgb * 0.04 * u.hazeDensity;
    }

    // High-key Daylight Cyclorama (Brutal Sun / Glass Botanica / Arctic / Liquid Gloss)
    let elev = clamp(rd.y * 0.8 + 0.35, 0.0, 1.0);
    let zenith = u.bgColor.rgb * vec3<f32>(0.92, 0.96, 1.04);
    let horizonCol = u.bgColor.rgb * 1.08 + u.accentColor.rgb * 0.14;
    let groundCol = u.bgColor.rgb * 0.70;
    var sky = mix(horizonCol, zenith, pow(elev, 0.75));
    if (uv.y > 0.72) {
        sky = mix(horizonCol, groundCol, clamp((uv.y - 0.72) / 0.28, 0.0, 1.0));
    }
    let sunDir = normalize(vec3<f32>(0.24, 0.18, -0.95));
    let sunDot = max(dot(rd, sunDir), 0.0);
    sky += (vec3<f32>(1.6) + u.accentColor.rgb * 0.8) * pow(sunDot, 120.0);
    return sky;
}

fn evalDepthOccludedOptics(uv: vec2<f32>, heroViewZ: f32, hasForeground: bool) -> vec3<f32> {
    // Interleave beams behind the foreground hero (~9.4-10.8m) and in front of far architecture (12-16m)
    let beamViewZ = 11.4;
    if (hasForeground && heroViewZ < beamViewZ) {
        return vec3<f32>(0.0);
    }

    var acc = vec3<f32>(0.0);
    let beamCol = u.accentColor.rgb;
    let coreCol = mix(beamCol, vec3<f32>(1.0, 0.98, 0.96), 0.72);
    for (var b = -4; b <= 4; b = b + 1) {
        let fb = f32(b);
        let origin = vec2<f32>(0.5 + fb * 0.012, 0.06);
        let angle = fb * 0.175 + sin(u.laserSweep + fb * 0.31) * 0.12;
        let dir = vec2<f32>(sin(angle), cos(angle));
        let delta = uv - origin;
        let proj = dot(delta, dir);
        if (proj > 0.0) {
            let perp = abs(delta.x * dir.y - delta.y * dir.x);
            let beamWidth = 0.0009 + proj * 0.0055;
            let core = exp(-(perp * perp) / (beamWidth * beamWidth * 0.18));
            let scatter = exp(-perp / (beamWidth * 2.4)) * 0.16;
            let falloff = exp(-proj * 1.25) * smoothstep(0.0, 0.03, proj);
            let gain = (0.35 + 1.05 * u.laserGain + 0.60 * u.snareFlash);
            acc += (coreCol * core * 1.15 + beamCol * scatter) * falloff * gain;
        }
    }
    let hazeRad = length((uv - vec2<f32>(0.5, 0.42)) * vec2<f32>(u.aspect, 1.0));
    acc += beamCol * (0.045 + 0.10 * u.hazeDensity) * exp(-hazeRad * 2.6);
    return acc;
}

fn agxTonemap(x: vec3<f32>) -> vec3<f32> {
    let m1 = mat3x3<f32>(
        vec3<f32>(0.842479062253094, 0.0423282422610123, 0.0423756549057051),
        vec3<f32>(0.0784335999999992, 0.878468636469772, 0.0784336),
        vec3<f32>(0.0792237451477643, 0.0791661274605434, 0.879142973793104)
    );
    let mInv = mat3x3<f32>(
        vec3<f32>(1.19687900512017, -0.0528968517574562, -0.0529716355144438),
        vec3<f32>(-0.0980208811401368, 1.15190312990417, -0.0980434501171241),
        vec3<f32>(-0.0990297440797205, -0.0989611768448433, 1.15107367264116)
    );
    var v = max(x, vec3<f32>(1e-6));
    v = log2(max(m1 * v, vec3<f32>(1e-6)));
    v = clamp((v + 12.47393) / (4.026069 + 12.47393), vec3<f32>(0.0), vec3<f32>(1.0));
    let v2 = v * v;
    let v4 = v2 * v2;
    v = 15.5 * v4 * v2 - 40.14 * v4 * v + 31.96 * v4 - 6.868 * v2 * v + 0.4298 * v2 + 0.1191 * v - 0.00232;
    return clamp(mInv * v, vec3<f32>(0.0), vec3<f32>(1.0));
}

fn blueHash(p: vec2<f32>) -> f32 {
    return fract(sin(dot(p, vec2<f32>(12.9898, 78.233))) * 43758.5453);
}

@fragment
fn fs_stage_comp(in: VSOut) -> @location(0) vec4<f32> {
    let uv = in.uv;
    let w = u.blendAlpha * u.blendAlpha * (3.0 - 2.0 * u.blendAlpha);
    let dims = vec2<f32>(textureDimensions(rgbA));
    let texel = 1.0 / max(dims, vec2<f32>(1.0));

    let sA = textureSampleLevel(rgbA, sampLin, uv, 0.0).rgb;
    let sB = textureSampleLevel(rgbB, sampLin, uv, 0.0).rgb;
    let colA = pow(sA, vec3<f32>(2.2));
    let colB = pow(sB, vec3<f32>(2.2));

    let gA = textureSampleLevel(gbA, sampNear, uv, 0.0);
    let gB = textureSampleLevel(gbB, sampNear, uv, 0.0);
    var g = mix(gA, gB, w);
    if (gA.a > 0.5 && gB.a <= 0.5) { g = gA; }
    else if (gB.a > 0.5 && gA.a <= 0.5) { g = gB; }

    let matte = clamp(g.a, 0.0, 1.0);
    let hasFg = matte > 0.35;
    let viewZ = u.nearPlane + clamp(g.r, 0.0, 1.0) * (u.farPlane - u.nearPlane);

    let ndc = vec2<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0);
    let tanHalf = tan(u.fovRad * 0.5);
    let rd = normalize(vec3<f32>(ndc.x * u.aspect * tanHalf, ndc.y * tanHalf, -1.0));

    let backdrop = evalBackdrop(uv, rd);
    var heroCol = mix(colA, colB, w);
    if (hasFg) {
        // Subtle 5-tap unsharp crispness for razor-sharp chrome bevels
        let n0 = pow(textureSampleLevel(rgbA, sampLin, uv + vec2<f32>(texel.x, 0.0), 0.0).rgb, vec3<f32>(2.2));
        let n1 = pow(textureSampleLevel(rgbA, sampLin, uv - vec2<f32>(texel.x, 0.0), 0.0).rgb, vec3<f32>(2.2));
        let n2 = pow(textureSampleLevel(rgbA, sampLin, uv + vec2<f32>(0.0, texel.y), 0.0).rgb, vec3<f32>(2.2));
        let n3 = pow(textureSampleLevel(rgbA, sampLin, uv - vec2<f32>(0.0, texel.y), 0.0).rgb, vec3<f32>(2.2));
        let blurA = (n0 + n1 + n2 + n3) * 0.25;
        heroCol = max(heroCol + (colA - blurA) * 0.25, vec3<f32>(0.0));
    }
    heroCol *= u.dimFactor;
    if (hasFg) {
        let n = octDecode(g.gb);
        let v = -rd;
        let fresnel = pow(1.0 - max(dot(n, v), 0.0), 3.0);
        let baseLuma = dot(heroCol, vec3<f32>(0.2126, 0.7152, 0.0722));
        // Keep deep stage blacks (obsidian pillars & wet floor) dark while relighting chrome & edges
        let floorMask = 1.0 - smoothstep(0.90, 0.99, n.y);
        let specMask = clamp(baseLuma * 2.5 + fresnel * 0.45, 0.04, 1.0) * floorMask;

        let kickDir = normalize(vec3<f32>(0.65, 0.55, 0.45));
        let kickDiff = max(dot(n, kickDir), 0.0);
        let kickSpec = pow(max(dot(n, normalize(kickDir + v)), 0.0), 40.0);
        heroCol += u.keyColor.rgb * (kickDiff * 0.14 + kickSpec * 0.90) * u.keyColor.w * u.relightGain * specMask;

        let laserDir = normalize(vec3<f32>(sin(u.laserSweep) * 0.85, 0.25, -0.65));
        let laserRim = max(dot(n, laserDir), 0.0) * (0.25 + 0.75 * fresnel);
        heroCol += u.rimColor.rgb * laserRim * u.rimColor.w * (0.35 + 0.85 * u.laserGain) * u.relightGain * floorMask;

        let bounce = (n.y * 0.5 + 0.5) * u.bgColor.rgb * 0.08 * specMask;
        heroCol += bounce * (0.5 + 0.5 * fresnel);
    }

    var hdr = mix(backdrop, heroCol, smoothstep(0.15, 0.75, matte) * u.bgColor.w);
    hdr += evalDepthOccludedOptics(uv, viewZ, hasFg);
    hdr += u.accentColor.rgb * (u.snareFlash * 0.28);

    let evScale = exp2(u.exposureEV);
    var ldr = agxTonemap(hdr * evScale);
    ldr = clamp((ldr - vec3<f32>(0.5)) * u.contrast + vec3<f32>(0.5), vec3<f32>(0.0), vec3<f32>(1.0));

    let grain = (blueHash(in.pos.xy + vec2<f32>(u.beatPos * 13.0, 7.0)) - 0.5) * u.accentColor.w * 0.04;
    let dither = (blueHash(in.pos.xy) + blueHash(in.pos.xy + vec2<f32>(17.0, 31.0)) - 1.0) / 255.0;
    ldr = clamp(ldr + vec3<f32>(dither + grain), vec3<f32>(0.0), vec3<f32>(1.0));
    return vec4<f32>(ldr, 1.0);
}
