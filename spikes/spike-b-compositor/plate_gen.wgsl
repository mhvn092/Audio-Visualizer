// Spike B synthetic Hero-in-the-Void plate generator (1920x1080 RGB + 960x540 RGBA16F G-Buffer).
// Outputs restrained, un-bloomed base shading + exact view-space Depth, Octahedral World Normals, and Matte.

struct GenUniforms {
    timeSec: f32,
    beatPos: f32,      // 0..16 beats across canonical 4-bar plate
    fovRad: f32,
    nearPlane: f32,
    farPlane: f32,
    aspect: f32,
    pad0: f32,
    pad1: f32,
};

@group(0) @binding(0) var<uniform> u: GenUniforms;

struct VSOut {
    @builtin(position) pos: vec4<f32>,
    @location(0) uv: vec2<f32>,
};

@vertex
fn vs_full(@builtin(vertex_index) vid: u32) -> VSOut {
    var p = vec2<f32>(-1.0, -1.0);
    if (vid == 1u) { p = vec2<f32>(3.0, -1.0); }
    else if (vid == 2u) { p = vec2<f32>(-1.0, 3.0); }
    var out: VSOut;
    out.pos = vec4<f32>(p, 0.0, 1.0);
    out.uv = vec2<f32>(p.x * 0.5 + 0.5, 0.5 - p.y * 0.5);
    return out;
}

fn rotY(p: vec3<f32>, a: f32) -> vec3<f32> {
    let c = cos(a);
    let s = sin(a);
    return vec3<f32>(c * p.x + s * p.z, p.y, -s * p.x + c * p.z);
}

fn rotX(p: vec3<f32>, a: f32) -> vec3<f32> {
    let c = cos(a);
    let s = sin(a);
    return vec3<f32>(p.x, c * p.y - s * p.z, s * p.y + c * p.z);
}

fn sdRoundBox(p: vec3<f32>, b: vec3<f32>, r: f32) -> f32 {
    let q = abs(p) - b;
    return length(max(q, vec3<f32>(0.0))) + min(max(q.x, max(q.y, q.z)), 0.0) - r;
}

fn sdTorus(p: vec3<f32>, t: vec2<f32>) -> f32 {
    let q = vec2<f32>(length(p.xy) - t.x, p.z);
    return length(q) - t.y;
}

fn smin(a: f32, b: f32, k: f32) -> f32 {
    let h = clamp(0.5 + 0.5 * (b - a) / k, 0.0, 1.0);
    return mix(b, a, h) - k * h * (1.0 - h);
}

// Returns vec2(signedDistance, materialId: 0=chrome monolith, 1=halo ring, 2=core prism)
fn mapScene(p: vec3<f32>) -> vec2<f32> {
    let phase = u.beatPos * (3.14159265 / 8.0); // 1 full calm cycle per 16 beats
    let breathe = sin(u.beatPos * 1.5707963) * 0.06;

    // 1. Sculpted Hero Monolith / Bust silhouette at origin (Z around 5.4m from camera)
    var q = rotY(p - vec3<f32>(0.0, -0.05 + breathe * 0.5, 0.0), sin(phase) * 0.42);
    let torso = sdRoundBox(q, vec3<f32>(0.52, 1.15, 0.36), 0.14);
    let shoulders = sdRoundBox(q - vec3<f32>(0.0, 0.58, 0.0), vec3<f32>(0.88, 0.24, 0.28), 0.12);
    let head = length((q - vec3<f32>(0.0, 1.38, 0.04)) * vec3<f32>(1.15, 0.92, 1.0)) - 0.36;
    var hero = smin(torso, shoulders, 0.22);
    hero = smin(hero, head, 0.14);

    // Carved visor / seam channel
    let seamCut = sdRoundBox(q - vec3<f32>(0.0, 1.36, 0.32), vec3<f32>(0.24, 0.035, 0.15), 0.01);
    hero = max(hero, -seamCut);

    // 2. Swept Halo Arc slightly behind the hero (Z = +1.7m deeper than torso, so beams sit between torso & halo!)
    var h1p = p - vec3<f32>(0.0, 0.45, -1.75);
    h1p = rotX(rotY(h1p, phase * 0.5), 0.22 + sin(phase * 2.0) * 0.08);
    let halo = sdTorus(h1p, vec2<f32>(2.15, 0.085));

    // 3. Secondary floating ring
    var h2p = p - vec3<f32>(0.0, 0.45, -0.85);
    h2p = rotY(rotX(h2p, -0.35), -phase * 0.75);
    let innerRing = sdTorus(h2p, vec2<f32>(1.42, 0.045));

    var d = hero;
    var mat = 0.0;
    if (halo < d) {
        d = halo;
        mat = 1.0;
    }
    if (innerRing < d) {
        d = innerRing;
        mat = 2.0;
    }
    return vec2<f32>(d, mat);
}

fn calcNormal(p: vec3<f32>) -> vec3<f32> {
    let e = vec2<f32>(0.0025, 0.0);
    return normalize(vec3<f32>(
        mapScene(p + e.xyy).x - mapScene(p - e.xyy).x,
        mapScene(p + e.yxy).x - mapScene(p - e.yxy).x,
        mapScene(p + e.yyx).x - mapScene(p - e.yyx).x
    ));
}

// Octahedral unit-vector encoding mapped to [0, 1]
fn octEncode(n: vec3<f32>) -> vec2<f32> {
    var p = n.xy / (abs(n.x) + abs(n.y) + abs(n.z));
    if (n.z <= 0.0) {
        let signNotZero = vec2<f32>(select(-1.0, 1.0, p.x >= 0.0), select(-1.0, 1.0, p.y >= 0.0));
        p = (1.0 - abs(p.yx)) * signNotZero;
    }
    return p * 0.5 + 0.5;
}

struct FragOut {
    @location(0) colorOut: vec4<f32>,
    @location(1) gbOut: vec4<f32>,
};

@fragment
fn fs_plate_gen(in: VSOut) -> FragOut {
    let ndc = vec2<f32>(in.uv.x * 2.0 - 1.0, 1.0 - in.uv.y * 2.0);
    let tanHalf = tan(u.fovRad * 0.5);
    let ro = vec3<f32>(0.0, 0.35, 5.4);
    let rd = normalize(vec3<f32>(ndc.x * u.aspect * tanHalf, ndc.y * tanHalf, -1.0));

    var t = 0.1;
    var mat = 0.0;
    var hit = false;
    for (var i = 0; i < 84; i = i + 1) {
        let res = mapScene(ro + rd * t);
        if (res.x < 0.0025) {
            hit = true;
            mat = res.y;
            break;
        }
        t += res.x;
        if (t > u.farPlane) {
            break;
        }
    }

    var out: FragOut;
    if (!hit) {
        // Pure Void background: RGB = pitch black, G-buffer = zeros (depth=0 means infinite void)
        out.colorOut = vec4<f32>(0.0, 0.0, 0.0, 1.0);
        out.gbOut = vec4<f32>(0.0, 0.5, 0.5, 0.0);
        return out;
    }

    let pos = ro + rd * t;
    let n = calcNormal(pos);
    let v = -rd;

    // Restrained studio base shading (no bloom, preserves highlight headroom for live Stage relighting)
    let keyDir = normalize(vec3<f32>(-0.45, 0.72, 0.52));
    let rimDir = normalize(vec3<f32>(0.55, 0.35, -0.75));
    let ndl = max(dot(n, keyDir), 0.0);
    let h = normalize(keyDir + v);
    let spec = pow(max(dot(n, h), 0.0), 48.0);
    let fresnel = pow(1.0 - max(dot(n, v), 0.0), 4.0);
    let rim = max(dot(n, rimDir), 0.0) * fresnel;

    var baseAlbedo = vec3<f32>(0.18, 0.19, 0.22); // dark chrome monolith
    if (mat > 0.5 && mat < 1.5) {
        baseAlbedo = vec3<f32>(0.24, 0.25, 0.28); // brushed alloy halo
    } else if (mat >= 1.5) {
        baseAlbedo = vec3<f32>(0.14, 0.16, 0.21);
    }

    // Subtle emissive visor groove on Beat 1 pulse
    let beatFrac = fract(u.beatPos);
    let visorGlow = select(0.0, 0.45 * exp(-beatFrac * 3.5), pos.y > 1.24 && pos.y < 1.40 && pos.z > 0.12 && mat < 0.5);

    var linearCol = baseAlbedo * (0.09 + 0.55 * ndl)
                  + vec3<f32>(0.42, 0.44, 0.48) * spec * 0.55
                  + vec3<f32>(0.22, 0.26, 0.32) * rim * 0.45
                  + vec3<f32>(0.85, 0.92, 1.0) * visorGlow;

    // Subtle sRGB OETF encode so NVENC RGB plate preserves dark gradient fidelity
    let srgbCol = pow(clamp(linearCol, vec3<f32>(0.0), vec3<f32>(1.0)), vec3<f32>(1.0 / 2.2));
    let viewZ = -dot(pos - ro, vec3<f32>(0.0, 0.0, 1.0)); // forward distance along camera Z
    let depthNorm = clamp((viewZ - u.nearPlane) / (u.farPlane - u.nearPlane), 0.002, 1.0);
    let octN = octEncode(n);

    out.colorOut = vec4<f32>(srgbCol, 1.0);
    out.gbOut = vec4<f32>(depthNorm, octN.x, octN.y, 1.0);
    return out;
}
