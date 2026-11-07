// Colossus Phase 2, Tasks 3 + 6: haze application + physical-camera lens effects, written into the
// (half-res) buffer consumed by the shared composite / TAAU pass.
//   1. thin-lens depth of field (gather, golden-angle spiral, depth-aware weights)
//   2. camera motion blur (velocity reconstructed from depth + previous view-projection)
//   3. anamorphic streaks + red-shifted halation from the brightest pixels
//   4. froxel haze (trilinear lookup of the integrated in-scatter / transmittance volume)
//   5. optional global strobe flash (rate limited on the CPU)
// Prepended with colossus_common.wgsl at pipeline build time.

@group(0) @binding(0) var<uniform> u: ColossusUniforms;
@group(0) @binding(1) var sceneTex: texture_2d<f32>;
@group(0) @binding(2) var<storage, read> froxelIntegrated: array<vec4<f32>>;
@group(0) @binding(3) var samp: sampler;

struct PostVSOut {
    @builtin(position) pos: vec4<f32>,
    @location(0) uv: vec2<f32>,
};

@vertex
fn vs_post(@builtin(vertex_index) vid: u32) -> PostVSOut {
    var p = vec2<f32>(-1.0, -1.0);
    if (vid == 1u) { p = vec2<f32>(3.0, -1.0); }
    else if (vid == 2u) { p = vec2<f32>(-1.0, 3.0); }
    var out: PostVSOut;
    out.pos = vec4<f32>(p, 0.0, 1.0);
    out.uv = vec2<f32>(p.x * 0.5 + 0.5, 0.5 - p.y * 0.5);
    return out;
}

fn lumaOf(c: vec3<f32>) -> f32 {
    return dot(c, vec3<f32>(0.2126, 0.7152, 0.0722));
}

fn safeColor(c: vec3<f32>) -> vec3<f32> {
    var o = vec3<f32>(0.0);
    if (c.r >= 0.0 && c.r < 60000.0) { o.r = c.r; }
    if (c.g >= 0.0 && c.g < 60000.0) { o.g = c.g; }
    if (c.b >= 0.0 && c.b < 60000.0) { o.b = c.b; }
    return o;
}

fn effectiveDepth(a: f32) -> f32 {
    if (a <= 0.0 || a >= 90.0) { return FROX_FAR; }
    return a;
}

// Circle of confusion in pixels (thin lens; sensor height 24 mm; focal length derived from vertical FOV).
fn cocPixels(depth: f32, focus: f32, dimsY: f32) -> f32 {
    let fovRad = u.camPosFov.w;
    let fM = 0.012 / tan(fovRad * 0.5);          // focal length (m) for a 24 mm tall sensor
    let N = max(u.lensParams.x, 0.7);
    let S = max(focus, fM * 1.5);
    let d = max(depth, 0.1);
    let cocM = (fM * fM) * abs(d - S) / (N * d * max(S - fM, 0.01));
    let gain = max(u.lensParams.y, 0.0) * 3.0;
    return clamp(cocM / 0.024 * dimsY * gain, 0.0, 16.0);
}

fn loadFrox(x: i32, y: i32, k: i32) -> vec4<f32> {
    if (k < 0) {
        return vec4<f32>(0.0, 0.0, 0.0, 1.0);
    }
    let xx = clamp(x, 0, i32(FROX_W) - 1);
    let yy = clamp(y, 0, i32(FROX_H) - 1);
    let kk = clamp(k, 0, i32(FROX_D) - 1);
    return froxelIntegrated[(u32(kk) * FROX_H + u32(yy)) * FROX_W + u32(xx)];
}

// integrated[k] holds the volume up to the far edge of slice k; trilinear lookup at view depth d.
fn sampleHaze(uv: vec2<f32>, d: f32) -> vec4<f32> {
    let fx = uv.x * f32(FROX_W) - 0.5;
    let fy = uv.y * f32(FROX_H) - 0.5;
    let sliceF = clamp(log(max(d, FROX_NEAR) / FROX_NEAR) / log(FROX_FAR / FROX_NEAR), 0.0, 1.0) * f32(FROX_D);
    let fz = sliceF - 1.0;
    let x0 = i32(floor(fx)); let y0 = i32(floor(fy)); let z0 = i32(floor(fz));
    let wx = fx - floor(fx); let wy = fy - floor(fy); let wz = fz - floor(fz);
    var acc = vec4<f32>(0.0);
    for (var dz: i32 = 0; dz <= 1; dz = dz + 1) {
        for (var dy: i32 = 0; dy <= 1; dy = dy + 1) {
            for (var dx: i32 = 0; dx <= 1; dx = dx + 1) {
                let w = select(1.0 - wx, wx, dx == 1) * select(1.0 - wy, wy, dy == 1) * select(1.0 - wz, wz, dz == 1);
                acc += loadFrox(x0 + dx, y0 + dy, z0 + dz) * w;
            }
        }
    }
    return acc;
}

@fragment
fn fs_colossus_post(in: PostVSOut) -> @location(0) vec4<f32> {
    let uv = in.uv;
    let dims = vec2<f32>(textureDimensions(sceneTex));
    let texel = 1.0 / dims;
    let center = textureSampleLevel(sceneTex, samp, uv, 0.0);
    let depthC = effectiveDepth(center.a);
    let focus = u.camLookFocus.w;

    // ---- 1. depth of field ----
    var color = safeColor(center.rgb);
    let cocC = cocPixels(depthC, focus, dims.y);
    if (cocC > 0.6) {
        var acc = color;
        var wsum = 1.0;
        let taps = 20;
        for (var i: i32 = 0; i < taps; i = i + 1) {
            let fi = f32(i);
            let ang = fi * 2.39996323;
            let r = sqrt((fi + 0.5) / f32(taps)) * cocC;
            let off = vec2<f32>(cos(ang), sin(ang)) * r * texel;
            let s = textureSampleLevel(sceneTex, samp, uv + off, 0.0);
            let dS = effectiveDepth(s.a);
            let cocS = cocPixels(dS, focus, dims.y);
            // Background samples may only bleed onto this pixel through its own blur radius
            let cocUse = select(cocS, cocC, dS > depthC + 0.3);
            let w = clamp(cocUse - r + 1.0, 0.0, 1.0);
            // slight bokeh highlight bias for bright discs
            let bias = 1.0 + 0.6 * clamp(lumaOf(s.rgb) - 1.0, 0.0, 4.0);
            acc += safeColor(s.rgb) * w * bias;
            wsum += w * bias;
        }
        color = acc / wsum;
    }

    // ---- 2. camera motion blur ----
    let mbAmt = u.lensParams.z;
    if (mbAmt > 0.001) {
        let ndc = vec2<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0);
        let nearW = u.invViewProj * vec4<f32>(ndc, 0.0, 1.0);
        let farW = u.invViewProj * vec4<f32>(ndc, 1.0, 1.0);
        let dir = normalize(farW.xyz / farW.w - nearW.xyz / nearW.w);
        let fwd = normalize(u.camLookFocus.xyz - u.camPosFov.xyz);
        let worldP = u.camPosFov.xyz + dir * (min(depthC, 60.0) / max(dot(dir, fwd), 0.05));
        let pc = u.prevViewProj * vec4<f32>(worldP, 1.0);
        if (pc.w > 0.1) {
            let prevUV = vec2<f32>(pc.x / pc.w * 0.5 + 0.5, 0.5 - pc.y / pc.w * 0.5);
            var vel = (uv - prevUV) * mbAmt * 2.0;
            let magPx = length(vel * dims);
            if (magPx > 0.75) {
                let maxPx = 24.0;
                if (magPx > maxPx) { vel = vel * (maxPx / magPx); }
                var mb = vec3<f32>(0.0);
                let nTaps = 8;
                let jit = hash31(vec3<f32>(in.pos.xy, u.extraParams.y)) - 0.5;
                for (var j: i32 = 0; j < nTaps; j = j + 1) {
                    let tj = (f32(j) + 0.5 + jit) / f32(nTaps) - 0.5;
                    mb += safeColor(textureSampleLevel(sceneTex, samp, uv + vel * tj, 0.0).rgb);
                }
                mb = mb / f32(nTaps);
                color = mix(color, mb, smoothstep(0.75, 3.0, magPx));
            }
        }
    }

    // ---- 3. anamorphic streak + halation (from the brightest pixels) ----
    let streakAmt = u.laserParams.w;
    let halAmt = u.lensParams.w;
    if (streakAmt > 0.001 || halAmt > 0.001) {
        var streak = vec3<f32>(0.0);
        if (streakAmt > 0.001) {
            let stride = 1.65;
            var wS = 0.0;
            for (var j: i32 = -8; j <= 8; j = j + 1) {
                if (j == 0) { continue; }
                let w = exp(-abs(f32(j)) * 0.28);
                let s = textureSampleLevel(sceneTex, samp, uv + vec2<f32>(f32(j) * stride * texel.x, 0.0), 0.0).rgb;
                streak += max(safeColor(s) - vec3<f32>(3.2), vec3<f32>(0.0)) * w;
                wS += w;
            }
            color += streak / max(wS, 1.0) * vec3<f32>(0.55, 0.78, 1.0) * streakAmt * 0.75;
        }
        if (halAmt > 0.001) {
            var hal = vec3<f32>(0.0);
            for (var r: i32 = 0; r < 8; r = r + 1) {
                let ang = f32(r) * 0.785398;
                let o1 = vec2<f32>(cos(ang), sin(ang)) * 2.2 * texel;
                let o2 = vec2<f32>(cos(ang + 0.39), sin(ang + 0.39)) * 4.5 * texel;
                hal += max(safeColor(textureSampleLevel(sceneTex, samp, uv + o1, 0.0).rgb) - vec3<f32>(2.4), vec3<f32>(0.0));
                hal += max(safeColor(textureSampleLevel(sceneTex, samp, uv + o2, 0.0).rgb) - vec3<f32>(2.4), vec3<f32>(0.0));
            }
            color += hal * (1.0 / 16.0) * vec3<f32>(1.0, 0.30, 0.10) * halAmt * 0.55;
        }
    }

    // ---- 4. volumetric haze ----
    let hz = sampleHaze(uv, depthC);
    color = color * clamp(hz.a, 0.0, 1.0) + max(hz.rgb, vec3<f32>(0.0));

    // ---- 5. strobe flash (CPU rate limited to <= 3 flashes / s) ----
    color += vec3<f32>(0.92, 0.95, 1.0) * u.accentColor.w;

    return vec4<f32>(safeColor(color), center.a);
}

