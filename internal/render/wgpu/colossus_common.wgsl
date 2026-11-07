// Colossus Phase 2 — shared declarations prepended to the particle / cull / froxel / post modules.
// (colossus.wgsl, the mesh/laser/particle-draw module, keeps its own copy of the uniform block.)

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
    posScale: vec4<f32>,
    eulerRot: vec4<f32>,
};

struct ColossusParticle {
    pos: vec4<f32>,
    vel: vec4<f32>,
};

const PI: f32 = 3.14159265359;

// Froxel grid (view-aligned, exponential depth slices) shared by the inject / integrate / apply passes.
const FROX_W: u32 = 160u;
const FROX_H: u32 = 90u;
const FROX_D: u32 = 128u;
const FROX_NEAR: f32 = 0.5;
const FROX_FAR: f32 = 90.0;

fn froxelSliceDepth(k: f32) -> f32 {
    return FROX_NEAR * pow(FROX_FAR / FROX_NEAR, k / f32(FROX_D));
}

fn hash11(x: f32) -> f32 {
    return fract(sin(x * 127.1 + 311.7) * 43758.5453);
}

fn hash31(p: vec3<f32>) -> f32 {
    var q = fract(p * 0.3183099 + vec3<f32>(0.1, 0.2, 0.3));
    q = q * 17.0;
    return fract(q.x * q.y * q.z * (q.x + q.y + q.z));
}

fn hash33(p: vec3<f32>) -> vec3<f32> {
    return vec3<f32>(
        hash31(p + vec3<f32>(0.0, 0.0, 0.0)),
        hash31(p + vec3<f32>(17.3, 5.1, 9.7)),
        hash31(p + vec3<f32>(3.9, 23.1, 41.3))
    );
}

fn vnoise3(p: vec3<f32>) -> f32 {
    let i = floor(p);
    let f = fract(p);
    let w = f * f * (3.0 - 2.0 * f);
    let c000 = hash31(i + vec3<f32>(0.0, 0.0, 0.0));
    let c100 = hash31(i + vec3<f32>(1.0, 0.0, 0.0));
    let c010 = hash31(i + vec3<f32>(0.0, 1.0, 0.0));
    let c110 = hash31(i + vec3<f32>(1.0, 1.0, 0.0));
    let c001 = hash31(i + vec3<f32>(0.0, 0.0, 1.0));
    let c101 = hash31(i + vec3<f32>(1.0, 0.0, 1.0));
    let c011 = hash31(i + vec3<f32>(0.0, 1.0, 1.0));
    let c111 = hash31(i + vec3<f32>(1.0, 1.0, 1.0));
    return mix(
        mix(mix(c000, c100, w.x), mix(c010, c110, w.x), w.y),
        mix(mix(c001, c101, w.x), mix(c011, c111, w.x), w.y),
        w.z);
}

fn fbm3(p: vec3<f32>) -> f32 {
    return vnoise3(p) * 0.55 + vnoise3(p * 2.03 + vec3<f32>(5.2, 1.3, 7.7)) * 0.3 + vnoise3(p * 4.1 + vec3<f32>(2.1, 9.4, 3.3)) * 0.15;
}

fn noiseVec3(p: vec3<f32>) -> vec3<f32> {
    return vec3<f32>(
        vnoise3(p + vec3<f32>(0.0, 0.0, 0.0)),
        vnoise3(p + vec3<f32>(31.4, 11.7, 5.3)),
        vnoise3(p + vec3<f32>(17.9, 47.2, 23.1))
    ) * 2.0 - vec3<f32>(1.0);
}

// Divergence-free curl of a vector noise field (finite differences).
fn curlNoise(p: vec3<f32>) -> vec3<f32> {
    let e = 0.37;
    let dx = vec3<f32>(e, 0.0, 0.0);
    let dy = vec3<f32>(0.0, e, 0.0);
    let dz = vec3<f32>(0.0, 0.0, e);
    let px0 = noiseVec3(p - dx); let px1 = noiseVec3(p + dx);
    let py0 = noiseVec3(p - dy); let py1 = noiseVec3(p + dy);
    let pz0 = noiseVec3(p - dz); let pz1 = noiseVec3(p + dz);
    let x = (py1.z - py0.z) - (pz1.y - pz0.y);
    let y = (pz1.x - pz0.x) - (px1.z - px0.z);
    let z = (px1.y - px0.y) - (py1.x - py0.x);
    return vec3<f32>(x, y, z) * (1.0 / (2.0 * e));
}

// Henyey-Greenstein phase function.
fn hgPhase(cosTheta: f32, g: f32) -> f32 {
    let g2 = g * g;
    let denom = 1.0 + g2 - 2.0 * g * cosTheta;
    return (1.0 - g2) / (4.0 * PI * pow(max(denom, 1e-4), 1.5));
}

const LASER_ORIGIN: vec3<f32> = vec3<f32>(0.0, 9.35, -2.9);

fn laserTarget(j: f32, count: f32, fan: f32, beat: f32) -> vec3<f32> {
    let ang = (j / (max(count, 2.0) - 1.0) - 0.5) * 2.0 * fan;
    let oddIdx = f32(u32(j) & 1u);
    return vec3<f32>(tan(ang) * 40.0, 0.4 + oddIdx * 1.1 + sin(beat * 0.5 + j) * 0.5, 40.0);
}

// Moving-head truss fixture i (0..5) aim point from spread / sweep (ported from the browser demo).
fn beamFixtureX(i: u32) -> f32 {
    var xs = array<f32, 6>(-7.5, -4.5, -1.5, 1.5, 4.5, 7.5);
    return xs[i];
}

fn beamAimPoint(x: f32, spread: f32, sweep: f32) -> vec3<f32> {
    return vec3<f32>(
        (x * 1.7 + sweep * 4.5) * spread,
        3.8 * (1.0 - spread),
        0.4 * (1.0 - spread) + (2.5 + 3.0 * abs(x) / 7.5) * spread
    );
}

// Beams switch on in this fixture order (matches the demo's BEAM_ORDER).
fn beamActive(i: u32, beamCount: f32) -> bool {
    // BEAM_ORDER = [2,3,1,4,0,5]: fixture order[k] is the k-th to switch on.
    var order = array<u32, 6>(2u, 3u, 1u, 4u, 0u, 5u);
    var rank = 0u;
    for (var k: u32 = 0u; k < 6u; k = k + 1u) {
        if (order[k] == i) { rank = k; }
    }
    return f32(rank) < beamCount;
}
