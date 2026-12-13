// Colossus Phase 2, Task 1: GPU frustum culling of instanced crowd figures and orbiting chrome shards.
// Writes the visible instance lists and the indirect draw arguments consumed by DrawIndirect.
// Prepended with colossus_common.wgsl at pipeline build time.

struct DrawArgs {
    vertexCount: u32,
    instanceCount: atomic<u32>,
    firstVertex: u32,
    firstInstance: u32,
};

@group(0) @binding(0) var<uniform> u: ColossusUniforms;
@group(0) @binding(1) var<storage, read> crowdSeeds: array<vec4<f32>>;   // 2 x vec4 per figure
@group(0) @binding(2) var<storage, read> shardSeeds: array<vec4<f32>>;   // 3 x vec4 per shard
@group(0) @binding(3) var<storage, read_write> visibleCrowd: array<InstanceTransform>;
@group(0) @binding(4) var<storage, read_write> visibleShards: array<InstanceTransform>;
@group(0) @binding(5) var<storage, read_write> crowdArgs: DrawArgs;
@group(0) @binding(6) var<storage, read_write> shardArgs: DrawArgs;

fn viewProjRow(i: u32) -> vec4<f32> {
    return vec4<f32>(u.viewProj[0][i], u.viewProj[1][i], u.viewProj[2][i], u.viewProj[3][i]);
}

fn insideFrustum(p: vec3<f32>, radius: f32) -> bool {
    let r0 = viewProjRow(0u);
    let r1 = viewProjRow(1u);
    let r2 = viewProjRow(2u);
    let r3 = viewProjRow(3u);
    var planes = array<vec4<f32>, 6>(r3 + r0, r3 - r0, r3 + r1, r3 - r1, r2, r3 - r2);
    for (var k: u32 = 0u; k < 6u; k = k + 1u) {
        let pl = planes[k];
        let d = (dot(pl.xyz, p) + pl.w) / max(length(pl.xyz), 1e-5);
        if (d < -radius) {
            return false;
        }
    }
    return true;
}

@compute @workgroup_size(64)
fn cs_cull(@builtin(global_invocation_id) gid: vec3<u32>) {
    let i = gid.x;
    let beats = u.timeParams.w;

    // --- crowd figures ---
    if (i < u32(u.instanceParams.x)) {
        let s0 = crowdSeeds[i * 2u];
        let s1 = crowdSeeds[i * 2u + 1u];
        let kick = u.audioParams.x;
        let bob = u.instanceParams2.y * 0.06 * max(0.0, kick - 0.15 * s0.w);
        let pos = vec3<f32>(s0.x, bob, s0.y);
        let scale = s0.z;
        if (insideFrustum(pos + vec3<f32>(0.0, 0.3 * scale, 0.0), 0.45 * scale)) {
            let slot = atomicAdd(&crowdArgs.instanceCount, 1u);
            var t: InstanceTransform;
            t.posScale = vec4<f32>(pos, scale);
            t.eulerRot = vec4<f32>(0.0, s1.x, 0.0, 0.0);
            visibleCrowd[slot] = t;
        }
    }

    // --- orbiting chrome shards ---
    if (i < u32(u.instanceParams.y) && u.instanceParams2.x > 0.01) {
        let a0 = shardSeeds[i * 3u];       // radius, height, phase, speed
        let a1 = shardSeeds[i * 3u + 1u];  // heightSeed, scale, rotX, rotY
        let a2 = shardSeeds[i * 3u + 2u];  // rotZ
        let ang = a0.z + u.instanceParams.w * a0.w * 2.0;
        let r = a0.x * u.instanceParams.z;
        let d = u.instanceParams2.z;
        var px = cos(ang) * r;
        var pz = sin(ang) * r;
        var py = a0.y + sin(ang * 2.0 + a0.z) * 0.25;
        if (d > 0.0) {
            px += px * 1.4 * d + sin(a0.z * 3.0 + beats * 0.05) * 1.2 * d;
            pz += pz * 1.4 * d + cos(a0.z * 5.0 + beats * 0.04) * 1.2 * d;
            py += d * (1.5 + 3.5 * a1.x) + sin(beats * 0.1 + a0.z) * 0.5 * d;
        }
        let scale = u.instanceParams2.x * a1.y;
        let pos = vec3<f32>(px, py, pz);
        if (insideFrustum(pos, 0.5 * scale + 0.1)) {
            let slot = atomicAdd(&shardArgs.instanceCount, 1u);
            var t: InstanceTransform;
            t.posScale = vec4<f32>(pos, scale);
            t.eulerRot = vec4<f32>(a1.z + beats * 0.05 * a0.w, a1.w + beats * 0.07, a2.x, 0.0);
            visibleShards[slot] = t;
        }
    }
}

