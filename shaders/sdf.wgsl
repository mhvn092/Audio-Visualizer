// Colossus Phase 1 — WGSL SDF Raymarcher (Task 6)
// Fixes D6 & D7:
// 1. Evaluates ONLY the active act (branches on u.actParams.x).
// 2. Replaces sin-hash vnoise with a precomputed tiling 3D noise texture (noiseTex3D).
// 3. Adds bounding-sphere early exit per ray (R = 2.6) + [tNear, tFar] interval culling.
// 4. Uses relaxed sphere tracing (step factor 1.2 with overshoot fallback).
// 5. Removes album-art heightfield relief from mapScene(); applies artwork via triplanar projection on hit.

struct SDFUniforms {
    resolution: vec4<f32>,   // x=width, y=height, z=time, w=evolution
    audio: vec4<f32>,        // x=bass, y=mid, z=treble, w=onset
    smoothAudio: vec4<f32>,  // x=smoothBass, y=smoothMid, z=smoothTreble, w=beatPhase
    actParams: vec4<f32>,    // x=activeAct (0,1,2), y=barCount, z=hueOffset, w=geoMode
    artColor1: vec4<f32>,    // rgb = vibrant accent, w = artBrightness
    artColor2: vec4<f32>,    // rgb = midtone body, w = artWarmth
    artColor3: vec4<f32>,    // rgb = atmosphere base, w = artComplexity
};

@group(0) @binding(0) var<uniform> u: SDFUniforms;
@group(0) @binding(1) var noiseTex3D: texture_3d<f32>;
@group(0) @binding(2) var repeatSampler: sampler;
@group(0) @binding(3) var artTex2D: texture_2d<f32>;
@group(0) @binding(4) var clampSampler: sampler;

struct VSOut {
    @builtin(position) pos: vec4<f32>,
    @location(0) uv: vec2<f32>,
};

@vertex
fn vs_sdf(@builtin(vertex_index) vid: u32) -> VSOut {
    var pos = vec2<f32>(-1.0, -1.0);
    if (vid == 1u) { pos = vec2<f32>(3.0, -1.0); }
    else if (vid == 2u) { pos = vec2<f32>(-1.0, 3.0); }
    var out: VSOut;
    out.pos = vec4<f32>(pos, 0.0, 1.0);
    out.uv = vec2<f32>(pos.x * 0.5 + 0.5, 0.5 - pos.y * 0.5);
    return out;
}

// Fast hardware-filtered 3D value noise from precomputed 32^3 tiling texture
fn vnoise3D(p: vec3<f32>) -> f32 {
    return textureSampleLevel(noiseTex3D, repeatSampler, p * (1.0 / 16.0), 0.0).r;
}

fn smin(a: f32, b: f32, k: f32) -> f32 {
    let h = clamp(0.5 + 0.5 * (b - a) / k, 0.0, 1.0);
    return mix(b, a, h) - k * h * (1.0 - h);
}

fn smax(a: f32, b: f32, k: f32) -> f32 {
    return -smin(-a, -b, k);
}

fn sdBox(p: vec3<f32>, b: vec3<f32>) -> f32 {
    let q = abs(p) - b;
    return length(max(q, vec3<f32>(0.0))) + min(max(q.x, max(q.y, q.z)), 0.0);
}

// ═══════════════════════════════════════════════════════
// ACT I — MONOLITH (bass-dominant)
// ═══════════════════════════════════════════════════════
fn actMonolith(pIn: vec3<f32>) -> f32 {
    let st = u.resolution.z * 0.15;
    let evo = u.resolution.w * 3.0;
    let sBass = u.smoothAudio.x;
    let sMid = u.smoothAudio.y;
    let sTreble = u.smoothAudio.z;

    let sa = sin(st * 0.3 + evo * 0.1);
    let ca = cos(st * 0.3 + evo * 0.1);
    let p = vec3<f32>(pIn.x * ca - pIn.z * sa, pIn.y, pIn.x * sa + pIn.z * ca);

    let wx = 0.4 + 0.15 * sin(evo * 0.7);
    let wy = 1.4 + 0.4 * sin(evo * 0.3) + sBass * 0.3;
    let wz = 0.4 + 0.15 * cos(evo * 0.5);
    var pillar = sdBox(p, vec3<f32>(wx, wy, wz));

    let twist = (evo * 0.15 + sMid * 0.2) * p.y * 0.25;
    let ct = cos(twist);
    let stw = sin(twist);
    let tp = vec3<f32>(p.x * ct - p.z * stw, p.y, p.x * stw + p.z * ct);
    let twistedPillar = sdBox(tp, vec3<f32>(wx, wy, wz));
    pillar = mix(pillar, twistedPillar, clamp(sin(evo * 0.4) * 0.5 + 0.5, 0.0, 1.0));

    let fDepth = 0.015 + 0.015 * sin(evo * 0.6) + sTreble * 0.015;
    let fFreq = 3.0 + 2.0 * sin(evo * 0.2);
    let fracture = abs(p.y - sin(p.x * fFreq + st + evo) * 0.15) - fDepth;
    pillar = smax(pillar, -fracture, 0.03);

    let shardOrbit = 1.3 + 0.4 * sin(evo * 0.35);
    for (var i: i32 = 0; i < 4; i = i + 1) {
        let fi = f32(i);
        let ang = fi * 1.5708 + st * 0.4 + evo * 0.15;
        let h = sin(st * 0.3 + fi * 1.1 + evo * 0.2) * (0.6 + 0.3 * sin(evo * 0.5));
        let shardPos = vec3<f32>(sin(ang) * shardOrbit, h, cos(ang) * shardOrbit);
        let shard = sdBox(p - shardPos, vec3<f32>(0.07 + 0.03 * sin(evo + fi), 0.18 + sBass * 0.05, 0.05));
        pillar = min(pillar, shard);
    }

    if (pillar < 0.25) {
        pillar += vnoise3D(p * 4.0 + vec3<f32>(st * 0.2)) * 0.02;
    }
    return pillar;
}

// ═══════════════════════════════════════════════════════
// ACT II — ORGANISM (mid-dominant)
// ═══════════════════════════════════════════════════════
fn actOrganism(pIn: vec3<f32>) -> f32 {
    let st = u.resolution.z * 0.2;
    let evo = u.resolution.w * 3.0;
    let sBass = u.smoothAudio.x;
    let sMid = u.smoothAudio.y;
    let sTreble = u.smoothAudio.z;

    let sa = sin(st * 0.3 + evo * 0.08);
    let ca = cos(st * 0.3 + evo * 0.08);
    var p = vec3<f32>(pIn.x * ca - pIn.z * sa, pIn.y, pIn.x * sa + pIn.z * ca);
    let sb = sin(st * 0.15 + evo * 0.05);
    let cb = cos(st * 0.15 + evo * 0.05);
    p = vec3<f32>(p.x, p.y * cb - p.z * sb, p.y * sb + p.z * cb);

    let bellScale = 1.2 + 0.3 * sin(evo * 0.4);
    let bellSquash = 1.3 + 0.5 * sin(evo * 0.3);
    let bellP = vec3<f32>(p.x, (p.y - 0.15) * bellSquash, p.z);
    var bell = length(bellP) - (0.8 * bellScale / bellSquash + sBass * 0.15);

    let cutAngle = -0.1 - 0.2 * sin(evo * 0.25);
    bell = smax(bell, -p.y + cutAngle, 0.12);

    let breathFreq = 4.0 + 2.0 * sin(evo * 0.35);
    bell += sin(p.x * breathFreq + st * 1.5) * cos(p.z * breathFreq + st * 1.2) * (0.02 + sMid * 0.02);
    if (bell < 0.25) {
        bell += vnoise3D(p * 3.0 + vec3<f32>(st * 0.3, evo * 0.1, st * 0.2)) * (0.03 + sBass * 0.04);
    }

    let innerBell = length(vec3<f32>(p.x, (p.y - 0.1) * bellSquash * 1.1, p.z)) - (0.65 * bellScale / bellSquash + sBass * 0.08);
    bell = smax(bell, -innerBell, 0.06);

    let tendrilCount = 3.0 + 2.0 * sin(evo * 0.2);
    var tendrils = 1000.0;
    for (var i: i32 = 0; i < 5; i = i + 1) {
        let fi = f32(i);
        if (fi >= tendrilCount) {
            break;
        }
        let ang = fi * (6.2832 / tendrilCount) + st * 0.15 + evo * 0.1;
        let radius = 0.35 + 0.15 * sin(evo * 0.3 + fi) + sin(st * 0.5 + fi) * 0.08;
        let tx = sin(ang) * radius;
        let tz = cos(ang) * radius;
        let waveFreq = 5.0 + 2.0 * sin(evo * 0.4 + fi);
        let wave = sin(p.y * waveFreq - st * 2.5 + fi * 2.0 + evo * 0.2) * (0.05 + sTreble * 0.03);
        let tendrilXZ = length(vec2<f32>(p.x - tx - wave, p.z - tz - wave * 0.6));
        var tendrilD = tendrilXZ - (0.025 + sMid * 0.008);
        tendrilD = smax(tendrilD, p.y + 0.05, 0.05);
        tendrilD += max(-(p.y + 1.2), 0.0) * 0.25;
        tendrils = smin(tendrils, tendrilD, 0.06);
    }

    return smin(bell, tendrils, 0.12 + sBass * 0.08);
}

// ═══════════════════════════════════════════════════════
// ACT III — CONSTELLATION (treble-dominant)
// ═══════════════════════════════════════════════════════
fn actConstellation(pIn: vec3<f32>) -> f32 {
    let st = u.resolution.z * 0.25;
    let evo = u.resolution.w * 3.0;
    let sBass = u.smoothAudio.x;
    let sMid = u.smoothAudio.y;
    let sTreble = u.smoothAudio.z;

    let sa = sin(st * 0.2 + evo * 0.06);
    let ca = cos(st * 0.2 + evo * 0.06);
    let p = vec3<f32>(pIn.x * ca - pIn.z * sa, pIn.y, pIn.x * sa + pIn.z * ca);

    let coreR = 0.25 + 0.1 * sin(evo * 0.3) + sBass * 0.1;
    var d = length(p) - coreR;
    if (d < 0.25) {
        d += vnoise3D(p * 6.0 + vec3<f32>(st, evo * 0.1, st * 0.5)) * 0.02;
    }

    let bodyCount = 4.0 + 2.0 * sin(evo * 0.25);
    for (var i: i32 = 0; i < 6; i = i + 1) {
        let fi = f32(i);
        if (fi >= bodyCount) {
            break;
        }
        let orbAng = st * (0.25 + fi * 0.07) + fi * 1.047 + evo * 0.05;
        let orbR = 0.8 + fi * 0.1 + 0.2 * sin(evo * 0.3 + fi) + sin(st * 0.15 + fi) * 0.1;
        let inclination = fi * 0.25 + sin(evo * 0.2 + fi) * 0.3;
        let si = sin(inclination);
        let ci = cos(inclination);
        let bx = sin(orbAng) * orbR;
        let by = cos(orbAng) * orbR * si;
        let bz = cos(orbAng) * orbR * ci;
        let bodyR = 0.07 + 0.03 * sin(evo * 0.4 + fi) + sTreble * 0.02;
        let body = length(p - vec3<f32>(bx, by, bz)) - bodyR;
        let blendR = 0.15 + 0.1 * sin(evo * 0.35 + fi) + sMid * 0.08;
        d = smin(d, body, blendR);
    }

    return d;
}

// Evaluate ONLY the active act (Task 6: fixes D6, never blend SDFs)
fn mapScene(p: vec3<f32>) -> f32 {
    let act = i32(round(u.actParams.x));
    if (act == 1) {
        return actOrganism(p);
    } else if (act == 2) {
        return actConstellation(p);
    }
    return actMonolith(p);
}

fn calcNormal(p: vec3<f32>) -> vec3<f32> {
    let eps = 0.0012;
    let dx = mapScene(vec3<f32>(p.x + eps, p.y, p.z)) - mapScene(vec3<f32>(p.x - eps, p.y, p.z));
    let dy = mapScene(vec3<f32>(p.x, p.y + eps, p.z)) - mapScene(vec3<f32>(p.x, p.y - eps, p.z));
    let dz = mapScene(vec3<f32>(p.x, p.y, p.z + eps)) - mapScene(vec3<f32>(p.x, p.y, p.z - eps));
    let g = vec3<f32>(dx, dy, dz);
    return g / max(length(g), 1e-6);
}

fn calcAO(p: vec3<f32>, n: vec3<f32>) -> f32 {
    var occ = 0.0;
    var sca = 1.0;
    for (var i: i32 = 0; i < 5; i = i + 1) {
        let hr = 0.02 + 0.1 * f32(i);
        let d = mapScene(p + n * hr);
        occ += (hr - d) * sca;
        sca *= 0.9;
    }
    return clamp(1.0 - 2.5 * occ, 0.0, 1.0);
}

fn softShadow(ro: vec3<f32>, rd: vec3<f32>) -> f32 {
    var res = 1.0;
    var t = 0.03;
    for (var i: i32 = 0; i < 12; i = i + 1) {
        let h = mapScene(ro + rd * t);
        res = min(res, 6.0 * h / t);
        t += clamp(h, 0.03, 0.2);
        if (h < 0.001 || t > 3.0) {
            break;
        }
    }
    return clamp(res, 0.0, 1.0);
}

// Triplanar projection of album artwork onto 3D surface (Task 6)
fn sampleTriplanarArtwork(p: vec3<f32>, n: vec3<f32>) -> vec3<f32> {
    let n2 = n * n;
    var w = n2 * n2;
    w = w / max(w.x + w.y + w.z, 0.0001);

    let scale = 0.35;
    let uvX = clamp(p.yz * scale + vec2<f32>(0.5), vec2<f32>(0.01), vec2<f32>(0.99));
    let uvY = clamp(p.xz * scale + vec2<f32>(0.5), vec2<f32>(0.01), vec2<f32>(0.99));
    let uvZ = clamp(p.xy * scale + vec2<f32>(0.5), vec2<f32>(0.01), vec2<f32>(0.99));

    let colX = textureSampleLevel(artTex2D, clampSampler, uvX, 0.0).rgb;
    let colY = textureSampleLevel(artTex2D, clampSampler, uvY, 0.0).rgb;
    let colZ = textureSampleLevel(artTex2D, clampSampler, uvZ, 0.0).rgb;
    return colX * w.x + colY * w.y + colZ * w.z;
}

@fragment
fn fs_sdf(in: VSOut) -> @location(0) vec4<f32> {
    let res = u.resolution.xy;
    let time = u.resolution.z;
    let sBass = u.smoothAudio.x;
    let sMid = u.smoothAudio.y;
    let sTreble = u.smoothAudio.z;
    let onset = u.audio.w;
    let act = u.actParams.x;
    let barCount = u.actParams.y;
    let artWarmth = u.artColor2.w;

    let uv = (in.uv * res - 0.5 * res) / res.y;

    // Camera setup matching act
    let barOffset = (barCount - floor(barCount / 6.0) * 6.0) * 1.0472;
    let camAngle = time * 0.06 + barOffset;
    var camRadius = 3.5 - sBass * 0.25;
    var camHeight = sin(time * 0.04) * 0.3;

    camHeight += mix(-0.3, 0.0, min(act, 1.0));
    camHeight += mix(0.0, 0.5, max(act - 1.0, 0.0));
    camRadius += mix(0.0, 0.6, max(act - 1.0, 0.0));

    let ro = vec3<f32>(sin(camAngle) * camRadius, camHeight, cos(camAngle) * camRadius);
    let ta = vec3<f32>(0.0, sin(time * 0.03) * 0.08, 0.0);
    let fwd = normalize(ta - ro);
    let rht = normalize(cross(fwd, vec3<f32>(0.0, 1.0, 0.0)));
    let upp = cross(rht, fwd);
    let rd = normalize(fwd * 2.0 + rht * uv.x + upp * uv.y);

    // Palette
    let warmShift = vec3<f32>(artWarmth * 0.12, artWarmth * 0.04, -artWarmth * 0.12);
    let palAccent = max(max(u.artColor1.rgb, vec3<f32>(0.2)) * (1.35 + sMid * 0.9) + warmShift, vec3<f32>(0.1));
    let palBody = max(max(u.artColor2.rgb, vec3<f32>(0.15, 0.15, 0.2)) * (0.95 + sBass * 0.5) + warmShift, vec3<f32>(0.05));
    let palBase = max(u.artColor3.rgb, vec3<f32>(0.04, 0.06, 0.10));

    // Background HDR void + subtle artwork atmosphere
    let artBg = textureSampleLevel(artTex2D, clampSampler, in.uv, 0.0).rgb;
    let artLuma = dot(artBg, vec3<f32>(0.299, 0.587, 0.114));
    var bgCol = mix(palBase * 0.22, artBg * (0.14 + artLuma * 0.1), 0.35);
    bgCol += palAccent * 0.04 * max(1.0 - length(uv) * 0.7, 0.0);
    var col = bgCol;

    // Bounding-sphere early exit per ray (R = 2.55)
    let boundR = 2.55;
    let b = dot(ro, rd);
    let c = dot(ro, ro) - boundR * boundR;
    let disc = b * b - c;

    var minDist = 100.0;
    var hit = false;
    var hitPos = vec3<f32>(0.0);
    var hitT = 10.0;

    if (disc > 0.0) {
        let sqrtDisc = sqrt(disc);
        var t = max(0.0, -b - sqrtDisc);
        let tMax = min(10.0, -b + sqrtDisc);

        // Relaxed sphere tracing (step factor 1.2 with overshoot fallback)
        var prevD = 100.0;
        var prevStep = 0.0;

        for (var i: i32 = 0; i < 64; i = i + 1) {
            let p = ro + rd * t;
            let d = mapScene(p);

            // Detect relaxed step overshoot
            if (prevStep > 0.0 && (prevD + abs(d)) < prevStep) {
                t = t - prevStep + prevD * 0.85;
                prevStep = 0.0;
                continue;
            }

            if (d < minDist) {
                minDist = d;
            }
            if (d < 0.001) {
                hitPos = p;
                hitT = t;
                hit = true;
                break;
            }
            if (t > tMax) {
                break;
            }

            let step = d * 1.2;
            t += step;
            prevD = d;
            prevStep = step;
        }
    } else {
        // Ray missed bounding sphere; analytical closest approach for stage glow aura
        minDist = max(sqrt(max(-disc, 0.0)) - 0.85, 0.08);
    }

    // HDR Stage Glow Aura
    let glowFall = 0.006 / (minDist * minDist + 0.002);
    col += palAccent * glowFall * (0.45 + sBass * 0.85);

    if (hit) {
        let n = calcNormal(hitPos);
        let lightDir = normalize(vec3<f32>(0.4 + sin(time * 0.08) * 0.2, 0.7 + artWarmth * 0.1, -0.5));
        let fillDir = normalize(vec3<f32>(-0.5, -0.3, 0.6));

        let diff = max(dot(n, lightDir), 0.0) * softShadow(hitPos + n * 0.008, lightDir);
        let fill = max(dot(n, fillDir), 0.0) * 0.35;

        let halfV = normalize(lightDir - rd);
        let spec = pow(clamp(dot(n, halfV), 0.0001, 1.0), 64.0);
        let fBase = clamp(1.0 - abs(dot(rd, n)), 0.0, 1.0);
        let fresnel = fBase * fBase * fBase;
        let ao = calcAO(hitPos, n);

        // Triplanar-projected album artwork material (Task 6)
        let surfArtTex = sampleTriplanarArtwork(hitPos, n);

        var matCol = palBody * (diff * 0.75 + 0.15) * ao;
        matCol += palAccent * fill * ao;
        matCol += palAccent * spec * 2.2; // HDR specular highlight for bloom chain
        matCol += mix(palAccent, vec3<f32>(1.4), 0.4) * fresnel * 0.75 * (1.0 + sTreble * 1.5);

        let frontFacing = clamp(dot(n, -rd), 0.0, 1.0);
        let artBlendRatio = 0.38 * frontFacing * (0.8 + sMid * 0.4);
        matCol = mix(matCol, surfArtTex * (diff * 0.85 + 0.3) * (palAccent * 0.8 + vec3<f32>(0.4)), artBlendRatio);

        let depthFade = exp(-hitT * 0.12);
        col = mix(bgCol, matCol, depthFade);
    }

    // Beat pulse
    col += palAccent * onset * 0.05;

    // Output linear HDR RGB + hitDepth in alpha for depth-aware bilateral upscale
    return vec4<f32>(clamp(col, vec3<f32>(0.0), vec3<f32>(65000.0)), hitT);
}
