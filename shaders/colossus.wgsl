// Colossus Phase 2 — "Chrome Colossus" Stage World Pipeline (Tasks 1–8)
// Hot-reloadable WGSL shader module.

struct ColossusUniforms {
    viewProj: mat4x4<f32>,
    prevViewProj: mat4x4<f32>,
    invViewProj: mat4x4<f32>,
    spot0VP: mat4x4<f32>,
    spot1VP: mat4x4<f32>,
    spot2VP: mat4x4<f32>,

    camPosFov: vec4<f32>,      // xyz = camPos, w = fovRad
    camLookFocus: vec4<f32>,   // xyz = lookAt, w = focusDistance
    lensParams: vec4<f32>,     // x = apertureFStop, y = bokehStrength, z = motionBlur, w = halation
    timeParams: vec4<f32>,     // x = time, y = dt, z = beatPhase, w = continuous beat position
    audioParams: vec4<f32>,    // x = kick, y = snareStrobe, z = hat, w = melodyMid
    heroParams: vec4<f32>,     // x = vatTimeV, y = vatStrength, z = seamEmission, w = dissolve
    stageParams: vec4<f32>,    // x = haloIntensity, y = haloSpin, z = ringIntensity, w = envIntensity
    accentColor: vec4<f32>,    // xyz = active accent RGB, w = strobeFlash
    rimColor: vec4<f32>,       // xyz = active rim RGB, w = rimIntensity
    keyLightPos: vec4<f32>,    // xyz = key spot pos, w = keyIntensity
    rimLPos: vec4<f32>,        // xyz = rimL pos, w = rimLIntensity
    rimRPos: vec4<f32>,        // xyz = rimR pos, w = rimRIntensity
    hazeParams: vec4<f32>,     // x = hazeDensity, y = anisotropyG, z = heightFalloff, w = noiseAmount
    beamParams: vec4<f32>,     // x = beamIntensity, y = beamSpread, z = beamSweep, w = godRayIntensity
    laserParams: vec4<f32>,    // x = laserIntensity, y = laserFan, z = laserCount, w = anamorphicStreak
    laserColor: vec4<f32>,     // xyz = laser RGB, w = beamCount
    pbrParams: vec4<f32>,      // x = heroMetalness, y = heroRoughness, z = heroClearcoat, w = floorRoughness
    particleParams: vec4<f32>, // x = particleCount, y = curlStrength, z = attractStrength, w = pointSize
    instanceParams: vec4<f32>, // x = crowdCount, y = shardCount, z = shardRadiusScale, w = shardOrbitPhase
    instanceParams2: vec4<f32>, // x = shardScale, y = crowdBob, z = shardDissolve, w = spark
    extraParams: vec4<f32>,     // x = froxelTemporalBlend, y = frameIndex, z = historyReset, w = strobeLimit

    shadowPassVP: mat4x4<f32>,

    cardCenterHalfW: array<vec4<f32>, 7>,
    cardAxisXHalfH: array<vec4<f32>, 7>,
    cardAxisY: array<vec4<f32>, 7>,
    cardNormal: array<vec4<f32>, 7>,
    cardRadiance: array<vec4<f32>, 7>,
};

struct InstanceTransform {
    posScale: vec4<f32>, // xyz = worldPos, w = uniformScale
    eulerRot: vec4<f32>, // xyz = eulerAngles, w = 0
};

struct ColossusParticle {
    pos: vec4<f32>, // xyz = worldPos, w = seed/scale
    vel: vec4<f32>, // xyz = worldVel, w = speed/spark
};

const PI: f32 = 3.14159265359;

// Scene Bindings (@group(0))
@group(0) @binding(0) var<uniform> u: ColossusUniforms;
@group(0) @binding(1) var envMapTex: texture_2d<f32>;
@group(0) @binding(2) var brdfLUTTex: texture_2d<f32>;
@group(0) @binding(3) var ltcMatTex: texture_2d<f32>;
@group(0) @binding(4) var ltcMagTex: texture_2d<f32>;
@group(0) @binding(5) var vatPosTex: texture_2d<f32>;
@group(0) @binding(6) var vatNormTex: texture_2d<f32>;
@group(0) @binding(7) var shadowMapTex: texture_2d<f32>;
@group(0) @binding(8) var linearSampler: sampler;
@group(0) @binding(9) var<storage, read> visibleCrowdBuf: array<InstanceTransform>;
@group(0) @binding(10) var<storage, read> visibleShardsBuf: array<InstanceTransform>;
@group(0) @binding(11) var<storage, read> renderParticlesBuf: array<ColossusParticle>;

struct MeshVertexIn {
    @location(0) pos: vec3<f32>,
    @location(1) normal: vec3<f32>,
    @location(2) uv: vec2<f32>,
    @location(3) matAndVat: vec2<f32>, // x = matID, y = vatU
};

struct MeshVertexOut {
    @builtin(position) clipPos: vec4<f32>,
    @location(0) worldPos: vec3<f32>,
    @location(1) worldNormal: vec3<f32>,
    @location(2) uv: vec2<f32>,
    @location(3) matAndDepth: vec2<f32>, // x = matID, y = linearViewDepth
};

fn rotateEulerXYZ(v: vec3<f32>, rot: vec3<f32>) -> vec3<f32> {
    let cx = cos(rot.x); let sx = sin(rot.x);
    let cy = cos(rot.y); let sy = sin(rot.y);
    let cz = cos(rot.z); let sz = sin(rot.z);

    let y1 = v.y * cx - v.z * sx;
    let z1 = v.y * sx + v.z * cx;
    let x1 = v.x;

    let x2 = x1 * cy + z1 * sy;
    let z2 = -x1 * sy + z1 * cy;
    let y2 = y1;

    let x3 = x2 * cz - y2 * sz;
    let y3 = x2 * sz + y2 * cz;
    return vec3<f32>(x3, y3, z2);
}

fn transformStaticVertex(in: MeshVertexIn) -> MeshVertexOut {
    let matID = in.matAndVat.x;
    let vatU = in.matAndVat.y;
    var wp = in.pos;
    var wn = in.normal;

    // Apply Vertex Animation Texture (VAT, Task 7) to Hero Chrome (0) and Hero Seam (1)
    if (matID < 1.5 && u.heroParams.y > 0.001) {
        let vatUV = vec2<f32>(clamp(vatU, 0.0, 1.0), clamp(u.heroParams.x, 0.0, 1.0));
        let dPos = textureSampleLevel(vatPosTex, linearSampler, vatUV, 0.0).xyz;
        let dNorm = textureSampleLevel(vatNormTex, linearSampler, vatUV, 0.0).xyz;
        wp = wp + dPos * u.heroParams.y;
        wn = normalize(wn + dNorm * u.heroParams.y);
    }

    // Rotate Halo Arcs 1 (3) and 2 (4) around Z axis centered at (0, 5.2, -2.4)
    if (abs(matID - 3.0) < 0.4 || abs(matID - 4.0) < 0.4) {
        let pivot = vec3<f32>(0.0, 5.2, -2.4);
        var ang = u.stageParams.y;
        if (abs(matID - 4.0) < 0.4) {
            ang = -u.stageParams.y * 1.4 + 1.1;
        }
        let c = cos(ang);
        let s = sin(ang);
        let rel = wp - pivot;
        wp = pivot + vec3<f32>(rel.x * c - rel.y * s, rel.x * s + rel.y * c, rel.z);
        wn = vec3<f32>(wn.x * c - wn.y * s, wn.x * s + wn.y * c, wn.z);
    }

    let clip = u.viewProj * vec4<f32>(wp, 1.0);
    var out: MeshVertexOut;
    out.clipPos = clip;
    out.worldPos = wp;
    out.worldNormal = normalize(wn);
    out.uv = in.uv;
    out.matAndDepth = vec2<f32>(matID, max(clip.w, 0.1));
    return out;
}

@vertex
fn vs_shadow(in: MeshVertexIn) -> MeshVertexOut {
    var wp = in.pos;
    let matID = in.matAndVat.x;
    if (matID < 1.5 && u.heroParams.y > 0.001) {
        let vatUV = vec2<f32>(clamp(in.matAndVat.y, 0.0, 1.0), clamp(u.heroParams.x, 0.0, 1.0));
        wp = wp + textureSampleLevel(vatPosTex, linearSampler, vatUV, 0.0).xyz * u.heroParams.y;
    }
    let clip = u.shadowPassVP * vec4<f32>(wp, 1.0);
    var out: MeshVertexOut;
    out.clipPos = clip;
    out.worldPos = wp;
    out.worldNormal = in.normal;
    out.uv = in.uv;
    out.matAndDepth = vec2<f32>(matID, clip.z / max(clip.w, 0.0001));
    return out;
}

@fragment
fn fs_shadow(in: MeshVertexOut) -> @location(0) vec4<f32> {
    let d = clamp(in.clipPos.z, 0.0, 1.0);
    return vec4<f32>(d, d * d, 0.0, 1.0);
}

@vertex
fn vs_depth_prepass(in: MeshVertexIn) -> @builtin(position) vec4<f32> {
    return transformStaticVertex(in).clipPos;
}

@vertex
fn vs_colossus_mesh(in: MeshVertexIn) -> MeshVertexOut {
    return transformStaticVertex(in);
}

@vertex
fn vs_colossus_crowd(in: MeshVertexIn, @builtin(instance_index) iid: u32) -> MeshVertexOut {
    let inst = visibleCrowdBuf[iid];
    let rotY = inst.eulerRot.y;
    let cy = cos(rotY);
    let sy = sin(rotY);
    let lp = in.pos * inst.posScale.w;
    let wp = vec3<f32>(lp.x * cy + lp.z * sy, lp.y, -lp.x * sy + lp.z * cy) + inst.posScale.xyz;
    let wn = normalize(vec3<f32>(in.normal.x * cy + in.normal.z * sy, in.normal.y, -in.normal.x * sy + in.normal.z * cy));
    let clip = u.viewProj * vec4<f32>(wp, 1.0);

    var out: MeshVertexOut;
    out.clipPos = clip;
    out.worldPos = wp;
    out.worldNormal = wn;
    out.uv = in.uv;
    out.matAndDepth = vec2<f32>(6.0, max(clip.w, 0.1));
    return out;
}

@vertex
fn vs_colossus_shard(in: MeshVertexIn, @builtin(instance_index) iid: u32) -> MeshVertexOut {
    let inst = visibleShardsBuf[iid];
    let wp = rotateEulerXYZ(in.pos * inst.posScale.w, inst.eulerRot.xyz) + inst.posScale.xyz;
    let wn = normalize(rotateEulerXYZ(in.normal, inst.eulerRot.xyz));
    let clip = u.viewProj * vec4<f32>(wp, 1.0);

    var out: MeshVertexOut;
    out.clipPos = clip;
    out.worldPos = wp;
    out.worldNormal = wn;
    out.uv = in.uv;
    out.matAndDepth = vec2<f32>(7.0, max(clip.w, 0.1));
    return out;
}
// ═══════════════════════════════════════════════════════════════════════════
// PBR + IBL + Heitz 2016 LTC Rectangular Light Cards + PCF/PCSS Shadows
// ═══════════════════════════════════════════════════════════════════════════

fn dirToEquirectUV(d: vec3<f32>) -> vec2<f32> {
    let n = normalize(d);
    let phi = atan2(n.x, n.z); // -pi .. +pi
    let theta = acos(clamp(n.y, -1.0, 1.0)); // 0 .. pi
    return vec2<f32>(phi / (2.0 * PI) + 0.5, theta / PI);
}

fn integrateLTCEdge(v1: vec3<f32>, v2: vec3<f32>) -> vec3<f32> {
    let x = dot(v1, v2);
    let y = abs(x);
    let a = 0.8543985 + (0.4965155 + 0.0145206 * y) * y;
    let b = 3.4175940 + (4.1616724 + y) * y;
    let v = a / b;
    var theta_sintheta = v;
    if (x <= 0.0) {
        theta_sintheta = 0.5 * inverseSqrt(max(1.0 - x * x, 1e-7)) - v;
    }
    return cross(v1, v2) * theta_sintheta;
}

fn evaluateLTCRectCard(
    N: vec3<f32>,
    V: vec3<f32>,
    P: vec3<f32>,
    minv: mat3x3<f32>,
    cardIdx: i32
) -> f32 {
    let centerHalfW = u.cardCenterHalfW[cardIdx];
    let axisXHalfH = u.cardAxisXHalfH[cardIdx];
    let axisY = u.cardAxisY[cardIdx].xyz;
    let cardN = u.cardNormal[cardIdx].xyz;

    let toLight = centerHalfW.xyz - P;
    // Two-sided stage softboxes, slightly attenuated on back side
    let T1 = normalize(V - N * dot(V, N) + vec3<f32>(1e-5, 0.0, 0.0));
    let T2 = cross(N, T1);
    let worldToTangent = transpose(mat3x3<f32>(T1, T2, N));
    let M = minv * worldToTangent;

    let ex = axisXHalfH.xyz * centerHalfW.w;
    let ey = axisY * axisXHalfH.w;

    var L0 = M * (toLight - ex - ey);
    var L1 = M * (toLight + ex - ey);
    var L2 = M * (toLight + ex + ey);
    var L3 = M * (toLight - ex + ey);

    // Horizon clipping approximation: lift vertices slightly above horizon if any vertex is above
    let maxZ = max(max(L0.z, L1.z), max(L2.z, L3.z));
    if (maxZ <= 0.0) {
        return 0.0;
    }
    L0.z = max(L0.z, 0.001);
    L1.z = max(L1.z, 0.001);
    L2.z = max(L2.z, 0.001);
    L3.z = max(L3.z, 0.001);

    L0 = normalize(L0);
    L1 = normalize(L1);
    L2 = normalize(L2);
    L3 = normalize(L3);

    var vsum = vec3<f32>(0.0);
    vsum += integrateLTCEdge(L0, L1);
    vsum += integrateLTCEdge(L1, L2);
    vsum += integrateLTCEdge(L2, L3);
    vsum += integrateLTCEdge(L3, L0);

    let formFactor = abs(vsum.z) * (0.15915494);
    let distAtten = 1.0 / (1.0 + 0.006 * dot(toLight, toLight));
    let facing = 0.35 + 0.65 * abs(dot(normalize(toLight), cardN));
    return clamp(formFactor * distAtten * facing, 0.0, 4.0);
}

fn sampleKeyShadowPCF(worldPos: vec3<f32>) -> f32 {
    let sc = u.spot0VP * vec4<f32>(worldPos, 1.0);
    if (sc.w <= 0.1) {
        return 1.0;
    }
    let ndc = sc.xyz / sc.w;
    let uv = vec2<f32>(ndc.x * 0.5 + 0.5, 0.5 - ndc.y * 0.5);
    if (uv.x < 0.01 || uv.x > 0.99 || uv.y < 0.01 || uv.y > 0.99 || ndc.z < 0.0 || ndc.z > 1.0) {
        return 1.0;
    }

    // 9-tap PCF + Variance Shadow Map (Chebyshev soft penumbra)
    let texel = vec2<f32>(1.0 / 1024.0);
    var visSum = 0.0;
    let receiverD = ndc.z - 0.0025;
    for (var oy: i32 = -1; oy <= 1; oy = oy + 1) {
        for (var ox: i32 = -1; ox <= 1; ox = ox + 1) {
            let moments = textureSampleLevel(shadowMapTex, linearSampler, uv + vec2<f32>(f32(ox), f32(oy)) * texel * 1.5, 0.0).xy;
            let mean = moments.x;
            if (receiverD <= mean) {
                visSum += 1.0;
            } else {
                let variance = max(moments.y - mean * mean, 0.00008);
                let d = receiverD - mean;
                let pMax = variance / (variance + d * d);
                visSum += clamp((pMax - 0.2) / 0.8, 0.0, 1.0);
            }
        }
    }
    return visSum * (1.0 / 9.0);
}

fn evaluateSpotLightGGX(
    P: vec3<f32>,
    N: vec3<f32>,
    V: vec3<f32>,
    lightPos: vec3<f32>,
    lightTarget: vec3<f32>,
    lightColor: vec3<f32>,
    intensity: f32,
    cosOuter: f32,
    cosInner: f32,
    albedo: vec3<f32>,
    metalness: f32,
    roughness: f32,
    f0: vec3<f32>
) -> vec3<f32> {
    if (intensity <= 0.01) {
        return vec3<f32>(0.0);
    }
    let toL = lightPos - P;
    let dist2 = max(dot(toL, toL), 1.0);
    let L = toL * inverseSqrt(dist2);
    let spotDir = normalize(lightTarget - lightPos);
    let cosTheta = dot(-L, spotDir);
    let coneAtten = smoothstep(cosOuter, cosInner, cosTheta);
    if (coneAtten <= 0.001) {
        return vec3<f32>(0.0);
    }

    let ndotl = max(dot(N, L), 0.0);
    if (ndotl <= 0.0) {
        return vec3<f32>(0.0);
    }

    let H = normalize(V + L);
    let ndotv = max(dot(N, V), 0.001);
    let ndoth = max(dot(N, H), 0.0);
    let vdoth = max(dot(V, H), 0.0);

    let a = max(roughness * roughness, 0.002);
    let a2 = a * a;
    let denom = ndoth * ndoth * (a2 - 1.0) + 1.0;
    let D = a2 / max(PI * denom * denom, 1e-6);

    let k = (roughness + 1.0) * (roughness + 1.0) * 0.125;
    let gv = ndotv / (ndotv * (1.0 - k) + k);
    let gl = ndotl / (ndotl * (1.0 - k) + k);
    let G = gv * gl;

    let F = f0 + (vec3<f32>(1.0) - f0) * pow(1.0 - vdoth, 5.0);
    let spec = (D * G * F) / max(4.0 * ndotv * ndotl, 0.001);
    let kD = (vec3<f32>(1.0) - F) * (1.0 - metalness);
    let diff = kD * albedo * (1.0 / PI);

    let radiance = lightColor * (intensity / dist2) * coneAtten;
    return (diff + spec) * radiance * ndotl;
}

@fragment
fn fs_colossus_mesh(in: MeshVertexOut) -> @location(0) vec4<f32> {
    let matID = i32(round(in.matAndDepth.x));
    let viewDepth = in.matAndDepth.y;
    let P = in.worldPos;
    var N = normalize(in.worldNormal);
    let V = normalize(u.camPosFov.xyz - P);
    let ndotv = max(dot(N, V), 0.001);

    // Disintegration: the hero mesh dissolves into the particle field (Task 5)
    if (matID <= 1 && u.heroParams.w > 0.001) {
        let nz = fract(sin(dot(floor(P * 26.0), vec3<f32>(12.9898, 78.233, 37.719))) * 43758.5453);
        let band = clamp(P.y * 0.06, 0.0, 0.5) + nz * 0.5;
        if (band < u.heroParams.w * 0.98) {
            discard;
        }
    }

    // Emissive Materials: Hero Seam (1), Halo 1 (3), Halo 2 (4), Floor Ring (5)
    if (matID == 1) {
        let seamCol = mix(vec3<f32>(1.0, 0.97, 0.95), u.accentColor.xyz, 0.38) * u.heroParams.z;
        return vec4<f32>(seamCol, viewDepth);
    }
    if (matID == 3) {
        let hCol = u.accentColor.xyz * u.stageParams.x * 1.15;
        return vec4<f32>(hCol, viewDepth);
    }
    if (matID == 4) {
        let hCol = u.accentColor.xyz * u.stageParams.x * 0.65;
        return vec4<f32>(hCol, viewDepth);
    }
    if (matID == 5) {
        let rCol = u.accentColor.xyz * u.stageParams.z * 1.25;
        return vec4<f32>(rCol, viewDepth);
    }

    // Material properties for Hero Chrome (0), Stage Floor (2), Crowd Silhouette (6), Chrome Shard (7)
    var albedo = vec3<f32>(0.788, 0.820, 0.855);
    var metalness = u.pbrParams.x;
    var roughness = u.pbrParams.y;
    var clearcoat = u.pbrParams.z;
    var envBoost = u.stageParams.w;

    if (matID == 2) {
        // Dark Glossy Stage Floor with subtle radial distance attenuation
        let rFloor = length(P.xz);
        let floorFade = exp(-rFloor * 0.085);
        let gridLine = smoothstep(0.985, 1.0, cos(rFloor * PI * 0.5)) * 0.008 * floorFade;
        albedo = vec3<f32>(0.010, 0.012, 0.016) * floorFade + u.accentColor.xyz * gridLine;
        metalness = 0.45;
        roughness = u.pbrParams.w;
        clearcoat = 0.15 * floorFade;
        envBoost = u.stageParams.w * 0.16 * floorFade;
    } else if (matID == 6) {
        // Crowd Human Silhouette — dark matte figure with strong stage rim silhouette
        albedo = vec3<f32>(0.035, 0.039, 0.050);
        metalness = 0.05;
        roughness = 0.82;
        clearcoat = 0.0;
        envBoost = u.stageParams.w * 0.08;
    } else if (matID == 7) {
        // Orbiting Faceted Chrome Shards
        albedo = vec3<f32>(0.75, 0.78, 0.82);
        metalness = 1.0;
        roughness = 0.18;
        clearcoat = 0.20;
        envBoost = u.stageParams.w * 0.75;
    }

    let f0 = mix(vec3<f32>(0.04), albedo, metalness);

    // 1. Split-Sum IBL (Prefiltered Light-Card GGX Environment + BRDF LUT, Task 2)
    let R = reflect(-V, N);
    let envUV = dirToEquirectUV(R);
    let mipLevel = clamp(roughness * 4.0, 0.0, 4.0);
    let prefilteredEnv = textureSampleLevel(envMapTex, linearSampler, envUV, mipLevel).rgb;
    let brdf = textureSampleLevel(brdfLUTTex, linearSampler, vec2<f32>(ndotv, roughness), 0.0).rg;
    var color = prefilteredEnv * (f0 * brdf.x + brdf.y) * envBoost;

    // Clearcoat IBL layer
    if (clearcoat > 0.01) {
        let ccEnv = textureSampleLevel(envMapTex, linearSampler, envUV, 0.2).rgb;
        let ccFresnel = 0.04 + 0.96 * pow(1.0 - ndotv, 5.0);
        color += ccEnv * ccFresnel * clearcoat * envBoost * 0.65;
    }

    // 2. Analytic Rectangular Light Cards via Heitz 2016 LTC (Task 2)
    if (matID == 0 || matID == 2 || matID == 7) {
        let ltcUV = vec2<f32>(clamp(roughness, 0.02, 0.98), clamp(sqrt(1.0 - ndotv), 0.02, 0.98));
        let ltcM = textureSampleLevel(ltcMatTex, linearSampler, ltcUV, 0.0);
        let ltcMag = textureSampleLevel(ltcMagTex, linearSampler, ltcUV, 0.0);
        let minv = mat3x3<f32>(
            vec3<f32>(ltcM.x, 0.0, ltcM.z),
            vec3<f32>(0.0,    1.0, 0.0),
            vec3<f32>(ltcM.y, 0.0, ltcM.w)
        );
        let ltcFresnel = f0 * ltcMag.x + (vec3<f32>(1.0) - f0) * ltcMag.y;

        var ltcAccum = vec3<f32>(0.0);
        for (var ci: i32 = 0; ci < 7; ci = ci + 1) {
            let specI = evaluateLTCRectCard(N, V, P, minv, ci);
            ltcAccum += u.cardRadiance[ci].xyz * specI;
        }
        color += ltcAccum * ltcFresnel * envBoost * 0.42;
    }

    // 3. Direct Spot Lights (Key with PCF/PCSS Shadow + Rim Left + Rim Right, Task 4)
    let shadowVis = sampleKeyShadowPCF(P);
    color += evaluateSpotLightGGX(
        P, N, V,
        u.keyLightPos.xyz, vec3<f32>(0.0, 4.0, 0.0),
        vec3<f32>(1.0, 0.98, 0.95), u.keyLightPos.w,
        0.86, 0.94,
        albedo, metalness, roughness, f0
    ) * shadowVis;

    color += evaluateSpotLightGGX(
        P, N, V,
        u.rimLPos.xyz, vec3<f32>(0.0, 4.5, 0.0),
        u.rimColor.xyz, u.rimLPos.w,
        0.82, 0.92,
        albedo, metalness, roughness, f0
    );

    color += evaluateSpotLightGGX(
        P, N, V,
        u.rimRPos.xyz, vec3<f32>(0.0, 4.5, 0.0),
        u.rimColor.xyz, u.rimRPos.w,
        0.82, 0.92,
        albedo, metalness, roughness, f0
    );

    // 4. Hero Seam Local Bounce on adjacent chrome bevels & floor
    let seamPos = vec3<f32>(0.0, clamp(P.y, 0.5, 7.5), 0.48);
    let toSeam = seamPos - P;
    let seamDist2 = dot(toSeam, toSeam) + 0.15;
    let seamL = toSeam * inverseSqrt(seamDist2);
    let seamBounce = max(dot(N, seamL), 0.0) * (u.heroParams.z * 0.08 / seamDist2);
    color += mix(vec3<f32>(1.0), u.accentColor.xyz, 0.5) * albedo * seamBounce;

    // 5. Silhouette Rim Separation (Art Direction §3.4: in a blackout, rim light separates hero & crowd from void)
    if (matID != 2) {
        let rimFresnel = pow(1.0 - ndotv, 4.0);
        color += u.rimColor.xyz * rimFresnel * u.rimColor.w * 0.22;
    }

    // Distance fade on far stage floor so horizon merges seamlessly into true black (#000000)
    if (matID == 2) {
        let floorFade = exp(-0.015 * dot(P.xz, P.xz));
        color *= floorFade;
    }

    return vec4<f32>(color, viewDepth);
}
// ═══════════════════════════════════════════════════════════════════════════
// Motion-Stretched Soft GPU Particles (Task 5) & Anti-Aliased Lasers (Task 3)
// ═══════════════════════════════════════════════════════════════════════════

struct ParticleVSOut {
    @builtin(position) clipPos: vec4<f32>,
    @location(0) color: vec3<f32>,
    @location(1) uv: vec2<f32>,
};

@vertex
fn vs_colossus_particle(
    @builtin(vertex_index) vid: u32,
    @builtin(instance_index) iid: u32
) -> ParticleVSOut {
    let p = renderParticlesBuf[iid];

    var corner = vec2<f32>(0.0, 0.0);
    if (vid == 0u) { corner = vec2<f32>(-1.0, -1.0); }
    else if (vid == 1u) { corner = vec2<f32>( 1.0, -1.0); }
    else if (vid == 2u) { corner = vec2<f32>(-1.0,  1.0); }
    else if (vid == 3u) { corner = vec2<f32>(-1.0,  1.0); }
    else if (vid == 4u) { corner = vec2<f32>( 1.0, -1.0); }
    else { corner = vec2<f32>( 1.0,  1.0); }

    let centerClip = u.viewProj * vec4<f32>(p.pos.xyz, 1.0);
    let nextClip = u.viewProj * vec4<f32>(p.pos.xyz + p.vel.xyz * 0.045, 1.0);

    var screenDir = vec2<f32>(0.0, 1.0);
    var stretch = 1.0;
    if (centerClip.w > 0.1 && nextClip.w > 0.1) {
        let dScreen = (nextClip.xy / nextClip.w) - (centerClip.xy / centerClip.w);
        let dLen = length(dScreen);
        if (dLen > 0.0005) {
            screenDir = dScreen / dLen;
            stretch = clamp(1.0 + dLen * 32.0, 1.0, 4.5);
        }
    }
    let perpDir = vec2<f32>(-screenDir.y, screenDir.x);

    let isSurface = fract(p.pos.w * 7.31) < 0.38;
    let worldRadius = u.particleParams.w * (0.45 + 0.55 * fract(p.pos.w * 13.7)) * select(0.85, 1.15, isSurface);
    let offset = (perpDir * corner.x + screenDir * corner.y * stretch) * worldRadius;

    let stageAtten = select(exp(-0.022 * dot(p.pos.xz, p.pos.xz)), 0.35 + 0.65 * clamp(u.heroParams.w * 2.5 + u.instanceParams2.w * 0.5, 0.0, 1.0), isSurface);
    let energy = clamp(p.vel.w, 0.05, 2.5);
    let col = mix(vec3<f32>(0.82, 0.90, 1.0), u.accentColor.xyz, 0.55) * (0.04 + 0.12 * energy) * stageAtten;

    var out: ParticleVSOut;
    out.clipPos = vec4<f32>(centerClip.xy + offset, centerClip.z, centerClip.w);
    out.color = col;
    out.uv = corner;
    return out;
}

@fragment
fn fs_colossus_particle(in: ParticleVSOut) -> @location(0) vec4<f32> {
    let r2 = dot(in.uv, in.uv);
    if (r2 >= 1.0) {
        discard;
    }
    let w = (1.0 - r2) * (1.0 - r2);
    return vec4<f32>(in.color * w, 0.0);
}

struct LaserVSOut {
    @builtin(position) clipPos: vec4<f32>,
    @location(0) uv: vec2<f32>,     // x = across [-1..1], y = along [0..1]
    @location(1) color: vec3<f32>,
};

@vertex
fn vs_colossus_laser(
    @builtin(vertex_index) vid: u32,
    @builtin(instance_index) iid: u32
) -> LaserVSOut {
    let laserI = u.laserParams.x;
    let fan = u.laserParams.y;
    let count = max(u.laserParams.z, 2.0);
    let beat = u.timeParams.w;

    var out: LaserVSOut;
    if (laserI <= 0.01) {
        out.clipPos = vec4<f32>(0.0, 0.0, -2.0, 1.0);
        out.uv = vec2<f32>(0.0);
        out.color = vec3<f32>(0.0);
        return out;
    }

    let j = f32(iid);
    let ang = (j / (count - 1.0) - 0.5) * 2.0 * fan;
    let origin = vec3<f32>(0.0, 9.35, -2.9);
    let target = vec3<f32>(
        tan(ang) * 40.0,
        0.4 + f32(iid & 1u) * 1.1 + sin(beat * 0.5 + j) * 0.5,
        40.0
    );

    var corner = vec2<f32>(0.0, 0.0);
    if (vid == 0u) { corner = vec2<f32>(-1.0, 0.0); }
    else if (vid == 1u) { corner = vec2<f32>( 1.0, 0.0); }
    else if (vid == 2u) { corner = vec2<f32>(-1.0, 1.0); }
    else if (vid == 3u) { corner = vec2<f32>(-1.0, 1.0); }
    else if (vid == 4u) { corner = vec2<f32>( 1.0, 0.0); }
    else { corner = vec2<f32>( 1.0, 1.0); }

    let wp = mix(origin, target, corner.y);
    let beamDir = normalize(target - origin);
    let toCam = normalize(u.camPosFov.xyz - wp);
    let side = normalize(cross(beamDir, toCam) + vec3<f32>(1e-5, 0.0, 0.0));

    // Expand ribbon slightly with distance so screen-space footprint stays >= 3 pixels (anti-aliased, zero shimmer!)
    let camDist = length(u.camPosFov.xyz - wp);
    let halfWidth = 0.035 + 0.0028 * camDist;
    let expandedPos = wp + side * corner.x * halfWidth;

    // Fade laser near the camera so close-ups never get a harsh streak (Pitfall #3)
    let nearCamFade = smoothstep(1.5, 5.5, camDist);

    out.clipPos = u.viewProj * vec4<f32>(expandedPos, 1.0);
    out.uv = corner;
    out.color = u.laserColor.xyz * laserI * 2.8 * nearCamFade;
    return out;
}

@fragment
fn fs_colossus_laser(in: LaserVSOut) -> @location(0) vec4<f32> {
    let d = abs(in.uv.x);
    // Smooth Gaussian core + soft halo prevents aliasing shimmer on thin lines
    let core = exp(-d * d * 14.0);
    let glow = exp(-d * d * 3.2) * 0.35;
    let alongFade = (1.0 - in.uv.y * 0.65) * smoothstep(0.0, 0.02, in.uv.y);
    let col = in.color * (core + glow) * alongFade;
    return vec4<f32>(col, 0.0);
}
