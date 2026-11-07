// Colossus Phase 2, Task 3: froxel volumetric haze (160x90x128 view-aligned grid).
//   cs_froxel_inject    : density (global + height falloff + noise), in-scattering from truss beams, the god-ray,
//                         the key/rim spots (key is shadowed by the hero VSM), the hero seam and the lasers,
//                         Henyey-Greenstein phase (g ~ 0.6), blue-noise jittered depth, temporal reprojection.
//   cs_froxel_integrate : front-to-back integration into (accumulated in-scatter, transmittance) per slice.
// Prepended with colossus_common.wgsl at pipeline build time.

@group(0) @binding(0) var<uniform> u: ColossusUniforms;
@group(0) @binding(1) var<storage, read_write> froxelCur: array<vec4<f32>>;
@group(0) @binding(2) var<storage, read> froxelHist: array<vec4<f32>>;
@group(0) @binding(3) var<storage, read_write> froxelIntegrated: array<vec4<f32>>;
@group(0) @binding(4) var shadowMapTex: texture_2d<f32>;
@group(0) @binding(5) var linearSampler: sampler;

fn froxelIndex(x: u32, y: u32, k: u32) -> u32 {
    return (k * FROX_H + y) * FROX_W + x;
}

fn coneAtten(P: vec3<f32>, lightPos: vec3<f32>, aimDir: vec3<f32>, cosOuter: f32, cosInner: f32) -> f32 {
    let ld = normalize(P - lightPos);
    return smoothstep(cosOuter, cosInner, dot(ld, aimDir));
}

fn keyShadowVis(P: vec3<f32>) -> f32 {
    let sc = u.spot0VP * vec4<f32>(P, 1.0);
    if (sc.w <= 0.1) { return 1.0; }
    let ndc = sc.xyz / sc.w;
    let uv = vec2<f32>(ndc.x * 0.5 + 0.5, 0.5 - ndc.y * 0.5);
    if (uv.x < 0.01 || uv.x > 0.99 || uv.y < 0.01 || uv.y > 0.99 || ndc.z < 0.0 || ndc.z > 1.0) { return 1.0; }
    let moments = textureSampleLevel(shadowMapTex, linearSampler, uv, 0.0).xy;
    let receiverD = ndc.z - 0.003;
    if (receiverD <= moments.x) { return 1.0; }
    let variance = max(moments.y - moments.x * moments.x, 0.00008);
    let d = receiverD - moments.x;
    let pMax = variance / (variance + d * d);
    return clamp((pMax - 0.2) / 0.8, 0.0, 1.0);
}

// Distance from point p to segment a-b.
fn segDist(p: vec3<f32>, a: vec3<f32>, b: vec3<f32>) -> f32 {
    let ab = b - a;
    let t = clamp(dot(p - a, ab) / max(dot(ab, ab), 1e-5), 0.0, 1.0);
    return length(p - (a + ab * t));
}

@compute @workgroup_size(8, 8, 1)
fn cs_froxel_inject(@builtin(global_invocation_id) gid: vec3<u32>) {
    if (gid.x >= FROX_W || gid.y >= FROX_H || gid.z >= FROX_D) {
        return;
    }
    let idx = froxelIndex(gid.x, gid.y, gid.z);
    let time = u.timeParams.x;
    let frameIdx = u.extraParams.y;

    // Blue-noise-like per-froxel depth jitter, rotated each frame by the golden ratio
    let jitter = fract(hash31(vec3<f32>(f32(gid.x), f32(gid.y), f32(gid.z) * 0.37)) + frameIdx * 0.61803398875) - 0.5;

    let ndcX = ((f32(gid.x) + 0.5) / f32(FROX_W)) * 2.0 - 1.0;
    let ndcY = 1.0 - ((f32(gid.y) + 0.5) / f32(FROX_H)) * 2.0;
    let nearW = u.invViewProj * vec4<f32>(ndcX, ndcY, 0.0, 1.0);
    let farW = u.invViewProj * vec4<f32>(ndcX, ndcY, 1.0, 1.0);
    let nearP = nearW.xyz / nearW.w;
    let farP = farW.xyz / farW.w;
    let dir = normalize(farP - nearP);
    let camPos = u.camPosFov.xyz;
    let fwd = normalize(u.camLookFocus.xyz - camPos);
    let zView = froxelSliceDepth(f32(gid.z) + 0.5 + jitter * 0.9);
    let t = zView / max(dot(dir, fwd), 0.05);
    let P = camPos + dir * t;

    // ---- density ----
    var dens = u.hazeParams.x * exp(-u.hazeParams.z * max(P.y, 0.0));
    let n = fbm3(P * 0.17 + vec3<f32>(0.0, -time * 0.035, time * 0.02));
    dens = dens * max(0.0, 1.0 + u.hazeParams.w * (n * 2.0 - 1.0) * 2.0);
    // Boundary falloff so the haze stays around the stage and fades into true black in negative space
    dens = dens * exp(-0.0045 * dot(P.xz, P.xz));

    var scatter = vec3<f32>(0.0);
    let g = u.hazeParams.y;
    let negDir = -dir;
    // light-from-near-camera fade: beams / shafts never produce a milky veil in close-ups
    let nearFade = smoothstep(1.2, 6.5, t);

    // ---- truss moving-head beams (6 fixtures) ----
    let beamI = u.beamParams.x;
    if (beamI > 0.001) {
        let beamCount = u.laserColor.w;
        let spread = u.beamParams.y;
        let sweep = u.beamParams.z;
        for (var i: u32 = 0u; i < 6u; i = i + 1u) {
            if (!beamActive(i, beamCount)) { continue; }
            let bx = beamFixtureX(i);
            let pos = vec3<f32>(bx, 15.5, -5.5);
            let aim = normalize(beamAimPoint(bx, spread, sweep) - pos);
            let ca = coneAtten(P, pos, aim, 0.9925, 0.9985);
            if (ca > 0.0) {
                let ld = normalize(P - pos);
                let dd = length(P - pos);
                let fall = 1.0 / (1.0 + 0.012 * dd);
                let ph = hgPhase(dot(ld, negDir), g) + 0.01;
                scatter += vec3<f32>(0.80, 0.90, 1.0) * mix(vec3<f32>(1.0), u.accentColor.xyz, 0.65) * ca * fall * ph * beamI * 5.0 * nearFade;
            }
        }
    }

    // ---- god ray (top light shaft) ----
    let godI = u.beamParams.w;
    if (godI > 0.001) {
        let pos = vec3<f32>(0.0, 21.0, 3.0);
        let aim = normalize(vec3<f32>(0.0, 0.0, 0.6) - pos);
        let ca = coneAtten(P, pos, aim, 0.9650, 0.9900);
        if (ca > 0.0) {
            let ld = normalize(P - pos);
            let ph = hgPhase(dot(ld, negDir), g) + 0.01;
            // Hero shadow carves the shaft (key shadow map approximates the top light)
            scatter += vec3<f32>(0.80, 0.88, 1.0) * ca * ph * godI * 2.2 * nearFade * mix(0.35, 1.0, keyShadowVis(P));
        }
    }

    // ---- key + rim spots ----
    let keyI = u.keyLightPos.w;
    if (keyI > 0.01) {
        let aim = normalize(vec3<f32>(0.0, 4.0, 0.0) - u.keyLightPos.xyz);
        let ca = coneAtten(P, u.keyLightPos.xyz, aim, 0.88, 0.95);
        if (ca > 0.0) {
            let ld = normalize(P - u.keyLightPos.xyz);
            let dd = max(length(P - u.keyLightPos.xyz), 1.0);
            let ph = hgPhase(dot(ld, negDir), g) + 0.01;
            scatter += vec3<f32>(1.0, 0.98, 0.95) * ca * ph * (keyI / (dd * dd)) * 0.14 * nearFade * keyShadowVis(P);
        }
    }
    for (var r: u32 = 0u; r < 2u; r = r + 1u) {
        var lp = u.rimLPos;
        if (r == 1u) { lp = u.rimRPos; }
        if (lp.w > 0.01) {
            let aim = normalize(vec3<f32>(0.0, 4.5, 0.0) - lp.xyz);
            let ca = coneAtten(P, lp.xyz, aim, 0.85, 0.93);
            if (ca > 0.0) {
                let ld = normalize(P - lp.xyz);
                let dd = max(length(P - lp.xyz), 1.0);
                let ph = hgPhase(dot(ld, negDir), g) + 0.01;
                scatter += u.rimColor.xyz * ca * ph * (lp.w / (dd * dd)) * 0.16 * nearFade;
            }
        }
    }

    // ---- hero seam glow (isotropic local light) ----
    let seamE = u.heroParams.z;
    if (seamE > 0.01) {
        let sp = vec3<f32>(0.0, clamp(P.y, 0.5, 7.5), 0.55);
        let d2 = dot(P - sp, P - sp) + 0.4;
        scatter += mix(vec3<f32>(1.0), u.accentColor.xyz, 0.5) * (seamE * 0.045 / d2) * 0.24 * nearFade;
    }

    // ---- lasers (broad in-scatter glow; the crisp core ribbon is drawn in the scene pass) ----
    let laserI = u.laserParams.x;
    if (laserI > 0.01) {
        let count = max(u.laserParams.z, 2.0);
        let beat = u.timeParams.w;
        let sigma = 0.12 + 0.016 * t;
        var glow = 0.0;
        for (var j: u32 = 0u; j < u32(count); j = j + 1u) {
            let tgt = laserTarget(f32(j), count, u.laserParams.y, beat);
            let dseg = segDist(P, LASER_ORIGIN, tgt);
            glow += exp(-(dseg * dseg) / (sigma * sigma));
        }
        scatter += u.laserColor.xyz * glow * laserI * 0.65 * nearFade;
    }

    // Convert accumulated radiance to per-unit-length in-scatter (scaled by density)
    var cur = vec4<f32>(scatter * dens, dens);

    // ---- temporal reprojection ----
    let blend = clamp(u.extraParams.x, 0.02, 1.0);
    if (u.extraParams.z < 0.5) {
        let pc = u.prevViewProj * vec4<f32>(P, 1.0);
        if (pc.w > FROX_NEAR && pc.w < FROX_FAR) {
            let pndc = pc.xy / pc.w;
            let puv = vec2<f32>(pndc.x * 0.5 + 0.5, 0.5 - pndc.y * 0.5);
            if (puv.x >= 0.0 && puv.x < 1.0 && puv.y >= 0.0 && puv.y < 1.0) {
                let fx = puv.x * f32(FROX_W) - 0.5;
                let fy = puv.y * f32(FROX_H) - 0.5;
                let fz = log(pc.w / FROX_NEAR) / log(FROX_FAR / FROX_NEAR) * f32(FROX_D) - 0.5;
                let x0 = i32(floor(fx)); let y0 = i32(floor(fy)); let z0 = i32(floor(fz));
                let wx = fx - floor(fx); let wy = fy - floor(fy); let wz = fz - floor(fz);
                var acc = vec4<f32>(0.0);
                var wsum = 0.0;
                for (var dz: i32 = 0; dz <= 1; dz = dz + 1) {
                    for (var dy: i32 = 0; dy <= 1; dy = dy + 1) {
                        for (var dx: i32 = 0; dx <= 1; dx = dx + 1) {
                            let xx = x0 + dx; let yy = y0 + dy; let zz = z0 + dz;
                            if (xx < 0 || yy < 0 || zz < 0 || xx >= i32(FROX_W) || yy >= i32(FROX_H) || zz >= i32(FROX_D)) { continue; }
                            var w = select(1.0 - wx, wx, dx == 1) * select(1.0 - wy, wy, dy == 1) * select(1.0 - wz, wz, dz == 1);
                            acc += froxelHist[froxelIndex(u32(xx), u32(yy), u32(zz))] * w;
                            wsum += w;
                        }
                    }
                }
                if (wsum > 0.001) {
                    let hist = acc / wsum;
                    // Clamp history to a loose neighbourhood of the current sample to avoid ghosting on fast strobes
                    let hi = cur * 3.0 + vec4<f32>(0.02);
                    let histC = min(hist, hi);
                    cur = mix(histC, cur, blend);
                }
            }
        }
    }
    froxelCur[idx] = cur;
}

@compute @workgroup_size(8, 8, 1)
fn cs_froxel_integrate(@builtin(global_invocation_id) gid: vec3<u32>) {
    if (gid.x >= FROX_W || gid.y >= FROX_H) {
        return;
    }
    let ndcX = ((f32(gid.x) + 0.5) / f32(FROX_W)) * 2.0 - 1.0;
    let ndcY = 1.0 - ((f32(gid.y) + 0.5) / f32(FROX_H)) * 2.0;
    let nearW = u.invViewProj * vec4<f32>(ndcX, ndcY, 0.0, 1.0);
    let farW = u.invViewProj * vec4<f32>(ndcX, ndcY, 1.0, 1.0);
    let dir = normalize(farW.xyz / farW.w - nearW.xyz / nearW.w);
    let fwd = normalize(u.camLookFocus.xyz - u.camPosFov.xyz);
    let lenScale = 1.0 / max(dot(dir, fwd), 0.05);

    var accum = vec3<f32>(0.0);
    var trans = 1.0;
    for (var k: u32 = 0u; k < FROX_D; k = k + 1u) {
        let s = froxelCur[froxelIndex(gid.x, gid.y, k)];
        let dz = (froxelSliceDepth(f32(k) + 1.0) - froxelSliceDepth(f32(k))) * lenScale;
        let ext = max(s.a, 0.0);
        let segT = exp(-ext * dz);
        let sc = s.rgb * (1.0 - segT) / max(ext, 1e-5);
        accum += trans * sc;
        trans *= segT;
        froxelIntegrated[froxelIndex(gid.x, gid.y, k)] = vec4<f32>(accum, trans);
    }
}
