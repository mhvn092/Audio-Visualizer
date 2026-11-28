// Spike B Native 4K Relightable Stage Compositor + Beat-Warping WGSL shader.
// Inputs: two decoded 4K RGB frames (rgbA, rgbB) + two unpacked 960x540 RGBA16F G-Buffers (gbA, gbB).
// Features verified:
//  - Beat-warped temporal blending with silhouette-safe G-Buffer interpolation
//  - Crisp foreground matte extraction for live backdrop swapping (Low-Key Void vs High-Key Brutal Sun)
//  - Depth-occluded native-4K volumetric laser fan & haze beams behind foreground torso, in front of halo
//  - Dynamic World-Normal beat-synced relighting (kick rim + laser sweep + backdrop bounce) + AgX tonemap

struct CompUniforms {
    blendAlpha: f32,
    beatPos: f32,
    kickPulse: f32,
    snareFlash: f32,
    backdropMode: f32,   // 0.0 = Low-Key Void, 1.0 = High-Key Brutal Sun sky swap
    relightGain: f32,
    fovRad: f32,
    nearPlane: f32,
    farPlane: f32,
    aspect: f32,
    laserSweep: f32,
    pad0: f32,
};

@group(0) @binding(0) var<uniform> u: CompUniforms;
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
fn vs_comp(@builtin(vertex_index) vid: u32) -> VSOut {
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

// Reconstruct world position on ray through UV at view-space depth viewZ
fn worldPosFromDepth(uv: vec2<f32>, viewZ: f32) -> vec3<f32> {
    let ndc = vec2<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0);
    let tanHalf = tan(u.fovRad * 0.5);
    let ro = vec3<f32>(0.0, 0.35, 5.4);
    let rayDir = vec3<f32>(ndc.x * u.aspect * tanHalf, ndc.y * tanHalf, -1.0);
    return ro + rayDir * viewZ;
}

// Smooth volumetric backdrop (0 = Void, 1 = High-Key Brutal Sun desert cyclorama)
fn evalBackdrop(uv: vec2<f32>, rd: vec3<f32>) -> vec3<f32> {
    if (u.backdropMode < 0.5) {
        // Low-key Void with subtle grounded horizon sheen
        let horizon = exp(-abs(uv.y - 0.72) * 14.0) * 0.022;
        return vec3<f32>(horizon * 0.7, horizon * 0.85, horizon * 1.15);
    }

    // High-key Brutal Sun: clean warm sunlit sky + radiant solar disc
    let elev = clamp(rd.y * 0.8 + 0.35, 0.0, 1.0);
    let zenith = vec3<f32>(0.68, 0.80, 0.94);
    let horizonCol = vec3<f32>(1.15, 0.90, 0.62);
    let groundCol = vec3<f32>(0.76, 0.56, 0.38);
    var sky = mix(horizonCol, zenith, pow(elev, 0.75));
    if (uv.y > 0.72) {
        sky = mix(horizonCol, groundCol, clamp((uv.y - 0.72) / 0.28, 0.0, 1.0));
    }
    let sunDir = normalize(vec3<f32>(0.24, 0.16, -0.95));
    let sunDot = max(dot(rd, sunDir), 0.0);
    sky += vec3<f32>(2.4, 1.85, 1.15) * pow(sunDot, 140.0);
    sky += vec3<f32>(0.9, 0.62, 0.35) * pow(sunDot, 10.0) * 0.45;
    return sky;
}

// Native-4K volumetric laser fan + truss beams positioned at Z = -0.9m (viewZ = 6.3m),
// cleanly occluded wherever hero foreground geometry sits closer than beamZ!
fn evalDepthOccludedOptics(uv: vec2<f32>, heroViewZ: f32, hasForeground: bool) -> vec3<f32> {
    let beamViewZ = 6.25; // sits BEHIND hero torso (~4.8..5.5m) and IN FRONT OF outer halo (~7.15m)
    if (hasForeground && heroViewZ < beamViewZ) {
        return vec3<f32>(0.0);
    }

    var acc = vec3<f32>(0.0);
    let beamAccent = select(vec3<f32>(0.22, 0.68, 1.35), vec3<f32>(1.45, 0.72, 0.28), u.backdropMode > 0.5);

    // Dual truss emitter fans behind the hero's shoulders
    for (var b = -3; b <= 3; b = b + 1) {
        let fb = f32(b);
        let origin = vec2<f32>(0.5 + fb * 0.018, 0.16);
        let angle = fb * 0.21 + sin(u.laserSweep + fb * 0.35) * 0.16;
        let dir = vec2<f32>(sin(angle), cos(angle));
        let delta = uv - origin;
        let proj = dot(delta, dir);
        if (proj > 0.0) {
            let perp = abs(delta.x * dir.y - delta.y * dir.x);
            let beamWidth = 0.0018 + proj * 0.012;
            let core = exp(-(perp * perp) / (beamWidth * beamWidth * 0.22));
            let scatter = exp(-perp / (beamWidth * 2.8)) * 0.26;
            let falloff = exp(-proj * 1.45);
            let beamGain = (0.35 + 1.15 * u.kickPulse + 0.8 * u.snareFlash);
            acc += beamAccent * (core * 0.95 + scatter) * falloff * beamGain;
        }
    }

    // Subtle atmospheric haze glow around center
    let hazeRad = length((uv - vec2<f32>(0.5, 0.45)) * vec2<f32>(u.aspect, 1.0));
    acc += beamAccent * 0.12 * exp(-hazeRad * 2.2) * (0.4 + 0.6 * u.kickPulse);
    return acc;
}

// ACES / AgX-inspired smooth highlight roll-off so 4K lasers + rim highlights never clip harshly
fn agxTonemap(x: vec3<f32>) -> vec3<f32> {
    let m1 = mat3x3<f32>(
        vec3<f32>(0.842479062253094, 0.0423282422610123, 0.0423756549057051),
        vec3<f32>(0.0784335999999992, 0.878468636469772, 0.0784336),
        vec3<f32>(0.0792237451477643, 0.0791661274605434, 0.879142973793104)
    );
    var v = max(x, vec3<f32>(0.0));
    v = log2(max(m1 * v, vec3<f32>(1e-5)));
    v = clamp((v + 12.47393) / (4.026069 + 12.47393), vec3<f32>(0.0), vec3<f32>(1.0));
    // Smooth 6th-order S-curve inset
    let v2 = v * v;
    let v4 = v2 * v2;
    v = 15.5 * v4 * v2 - 40.14 * v4 * v + 31.96 * v4 - 6.868 * v2 * v + 0.4298 * v2 + 0.1191 * v - 0.00232;
    return clamp(pow(max(v, vec3<f32>(0.0)), vec3<f32>(2.2)), vec3<f32>(0.0), vec3<f32>(1.0));
}

fn blueHash(p: vec2<f32>) -> f32 {
    return fract(sin(dot(p, vec2<f32>(12.9898, 78.233))) * 43758.5453);
}

@fragment
fn fs_comp(in: VSOut) -> @location(0) vec4<f32> {
    let uv = in.uv;
    let colA = pow(textureSampleLevel(rgbA, sampLin, uv, 0.0).rgb, vec3<f32>(2.2));
    let colB = pow(textureSampleLevel(rgbB, sampLin, uv, 0.0).rgb, vec3<f32>(2.2));

    // Bilinear-like nearest-protected read from G-buffers so void zeros don't corrupt edge normals
    let gA = textureSampleLevel(gbA, sampNear, uv, 0.0);
    let gB = textureSampleLevel(gbB, sampNear, uv, 0.0);

    // Select valid G-buffer when transitioning near silhouettes
    var g = mix(gA, gB, u.blendAlpha);
    if (gA.a > 0.5 && gB.a <= 0.5) { g = gA; }
    else if (gB.a > 0.5 && gA.a <= 0.5) { g = gB; }

    let matte = clamp(g.a, 0.0, 1.0);
    let hasFg = matte > 0.35;
    let viewZ = u.nearPlane + clamp(g.r, 0.0, 1.0) * (u.farPlane - u.nearPlane);

    let ndc = vec2<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0);
    let tanHalf = tan(u.fovRad * 0.5);
    let rd = normalize(vec3<f32>(ndc.x * u.aspect * tanHalf, ndc.y * tanHalf, -1.0));

    // 1. Live Swapped Backdrop (Void vs Brutal Sun high-key sky)
    let backdrop = evalBackdrop(uv, rd);

    // 2. Plate Hero Shading + Dynamic World-Normal Relighting
    var heroCol = mix(colA, colB, u.blendAlpha);
    if (hasFg) {
        let n = octDecode(g.gb);
        let v = -rd;
        let fresnel = pow(1.0 - max(dot(n, v), 0.0), 3.0);

        // Live Light 1: Beat-synced Kick Rim / Over-shoulder Key
        let kickDir = normalize(vec3<f32>(0.65, 0.55, 0.45));
        let kickDiff = max(dot(n, kickDir), 0.0);
        let kickSpec = pow(max(dot(n, normalize(kickDir + v)), 0.0), 32.0);
        let kickCol = select(vec3<f32>(0.45, 0.85, 1.6), vec3<f32>(1.9, 1.35, 0.68), u.backdropMode > 0.5);

        // Live Light 2: Sweeping Laser Rim Bounce from behind Hero
        let laserDir = normalize(vec3<f32>(sin(u.laserSweep) * 0.85, 0.25, -0.65));
        let laserRim = max(dot(n, laserDir), 0.0) * (0.35 + 0.65 * fresnel);
        let laserCol = select(vec3<f32>(0.25, 0.95, 1.75), vec3<f32>(1.6, 0.65, 0.25), u.backdropMode > 0.5);

        // Live Light 3: Environment Bounce from Swapped Backdrop (grounds Hero into High-Key sky!)
        let skyBounce = select(vec3<f32>(0.02, 0.03, 0.06), vec3<f32>(0.36, 0.29, 0.21), u.backdropMode > 0.5);
        let bounceTerm = (n.y * 0.5 + 0.5) * skyBounce;

        heroCol += kickCol * (kickDiff * 0.32 + kickSpec * 0.78) * u.kickPulse * u.relightGain;
        heroCol += laserCol * laserRim * (0.28 + 0.9 * u.snareFlash) * u.relightGain;
        heroCol += bounceTerm * (0.75 + 0.35 * fresnel);
    }

    // Combine backdrop and hero using silhouette matte
    var hdr = mix(backdrop, heroCol, smoothstep(0.15, 0.75, matte));

    // 3. Composite Native-4K Depth-Occluded Lasers & Haze
    hdr += evalDepthOccludedOptics(uv, viewZ, hasFg);

    // 4. Unified Tone-mapping + sRGB OETF + Triangular-PDF Dither
    var ldr = pow(agxTonemap(hdr * 1.15), vec3<f32>(1.0 / 2.2));
    let dither = (blueHash(in.pos.xy) + blueHash(in.pos.xy + vec2<f32>(17.0, 31.0)) - 1.0) / 255.0;
    ldr = clamp(ldr + vec3<f32>(dither), vec3<f32>(0.0), vec3<f32>(1.0));
    return vec4<f32>(ldr, 1.0);
}
