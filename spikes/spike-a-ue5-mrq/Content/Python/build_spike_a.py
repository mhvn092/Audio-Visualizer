import math
import unreal


def build_hero_void_level_and_sequence():
    pkg_dir = "/Game/SpikeA"
    map_path = f"{pkg_dir}/HeroVoidMap"
    seq_path = f"{pkg_dir}/HeroVoidSeq"

    level_sub = unreal.get_editor_subsystem(unreal.LevelEditorSubsystem)
    editor_actor_sub = unreal.get_editor_subsystem(unreal.EditorActorSubsystem)

    # Ensure we start cleanly in a fresh void level (caller or prior check removes stale HeroVoidMap if recreating)
    if unreal.EditorAssetLibrary.does_asset_exist(map_path):
        level_sub.load_level(map_path)
        for actor in list(editor_actor_sub.get_all_level_actors()):
            cls_name = actor.get_class().get_name()
            if cls_name in ("StaticMeshActor", "RectLight", "DirectionalLight", "PointLight", "SpotLight", "PostProcessVolume", "CineCameraActor"):
                editor_actor_sub.destroy_actor(actor)
    else:
        if not level_sub.new_level(map_path):
            raise RuntimeError(f"Failed to create level {map_path}")

    # Load built-in ShaderBall (rich sculpted curved geo) & Cylinder for halo rings
    hero_mesh = unreal.load_asset("/Engine/EditorMeshes/EditorShaderBall.EditorShaderBall")
    ring_mesh = unreal.load_asset("/Engine/BasicShapes/Cylinder.Cylinder")
    dark_mat = unreal.load_asset("/Engine/BasicShapes/BasicShapeMaterial.BasicShapeMaterial")

    # 1. Spawn Hero Mesh centered cleanly in frame at (0, 0, 40)
    hero_actor = editor_actor_sub.spawn_actor_from_class(
        unreal.StaticMeshActor, unreal.Vector(0.0, 0.0, 40.0), unreal.Rotator(0.0, 180.0, 0.0)
    )
    hero_actor.set_actor_label("ColossusHero")
    hero_smc = hero_actor.static_mesh_component
    hero_smc.set_static_mesh(hero_mesh)
    hero_actor.set_actor_scale3d(unreal.Vector(2.5, 2.5, 2.5))

    # 2. Spawn twin orbiting vertical monolith pillars framing the hero behind (X = +165cm = deeper than hero)
    pillar_a = editor_actor_sub.spawn_actor_from_class(
        unreal.StaticMeshActor, unreal.Vector(165.0, -200.0, 110.0), unreal.Rotator(0.0, 0.0, -10.0)
    )
    pillar_a.set_actor_label("HaloPillarL")
    pillar_a.static_mesh_component.set_static_mesh(ring_mesh)
    if dark_mat:
        pillar_a.static_mesh_component.set_material(0, dark_mat)
    pillar_a.set_actor_scale3d(unreal.Vector(0.22, 0.22, 4.8))

    pillar_b = editor_actor_sub.spawn_actor_from_class(
        unreal.StaticMeshActor, unreal.Vector(165.0, 200.0, 110.0), unreal.Rotator(0.0, 0.0, 10.0)
    )
    pillar_b.set_actor_label("HaloPillarR")
    pillar_b.static_mesh_component.set_static_mesh(ring_mesh)
    if dark_mat:
        pillar_b.static_mesh_component.set_material(0, dark_mat)
    pillar_b.set_actor_scale3d(unreal.Vector(0.22, 0.22, 4.8))

    # 3. Studio Light-Card RectLights in LUMENS (restrained so Stage Live Relighting has full headroom)
    key_card = editor_actor_sub.spawn_actor_from_class(
        unreal.RectLight, unreal.Vector(-340.0, -260.0, 320.0), unreal.Rotator(-28.0, 38.0, 0.0)
    )
    key_card.set_actor_label("RestrainedKeyCard")
    key_lc = key_card.light_component
    key_lc.set_intensity_units(unreal.LightUnits.LUMENS)
    key_lc.set_intensity(65000.0)
    key_lc.set_attenuation_radius(3000.0)
    key_lc.set_source_width(180.0)
    key_lc.set_source_height(420.0)
    key_lc.set_light_color(unreal.LinearColor(0.75, 0.85, 1.0, 1.0))

    rim_card = editor_actor_sub.spawn_actor_from_class(
        unreal.RectLight, unreal.Vector(280.0, 240.0, 270.0), unreal.Rotator(-22.0, -140.0, 0.0)
    )
    rim_card.set_actor_label("RestrainedRimCard")
    rim_lc = rim_card.light_component
    rim_lc.set_intensity_units(unreal.LightUnits.LUMENS)
    rim_lc.set_intensity(45000.0)
    rim_lc.set_attenuation_radius(3000.0)
    rim_lc.set_source_width(120.0)
    rim_lc.set_source_height(360.0)
    rim_lc.set_light_color(unreal.LinearColor(0.95, 0.88, 0.78, 1.0))

    # Subtle frontal fill card so ShaderBall chrome grooves remain readable at manual EV100
    fill_card = editor_actor_sub.spawn_actor_from_class(
        unreal.RectLight, unreal.Vector(-460.0, 140.0, 90.0), unreal.Rotator(5.0, -15.0, 0.0)
    )
    fill_card.set_actor_label("RestrainedFillCard")
    fill_lc = fill_card.light_component
    fill_lc.set_intensity_units(unreal.LightUnits.LUMENS)
    fill_lc.set_intensity(22000.0)
    fill_lc.set_attenuation_radius(3000.0)
    fill_lc.set_source_width(240.0)
    fill_lc.set_source_height(240.0)
    fill_lc.set_light_color(unreal.LinearColor(0.55, 0.65, 0.82, 1.0))

    # 4. Unbound PostProcessVolume: fixed manual EV100 bias (+4.5) calibrated for studio RectLights, zero bloom
    ppv = editor_actor_sub.spawn_actor_from_class(
        unreal.PostProcessVolume, unreal.Vector(0.0, 0.0, 0.0), unreal.Rotator(0.0, 0.0, 0.0)
    )
    ppv.set_actor_label("VoidPostProcess")
    ppv.unbound = True
    settings = ppv.settings
    settings.override_bloom_intensity = True
    settings.bloom_intensity = 0.0
    settings.override_auto_exposure_method = True
    settings.auto_exposure_method = unreal.AutoExposureMethod.AEM_MANUAL
    settings.override_auto_exposure_bias = True
    settings.auto_exposure_bias = 4.5
    ppv.settings = settings

    # 5. Spawn CineCameraActor looking squarely at Hero
    cam = editor_actor_sub.spawn_actor_from_class(
        unreal.CineCameraActor, unreal.Vector(-620.0, 0.0, 110.0), unreal.Rotator(0.0, 0.0, 0.0)
    )
    cam.set_actor_label("ColossusCam")
    cam_comp = cam.get_cine_camera_component()
    cam_comp.current_focal_length = 35.0
    cam_comp.filmback.sensor_width = 36.0
    cam_comp.filmback.sensor_height = 20.25

    level_sub.save_current_level()
    unreal.log(f"[SpikeA] Saved level {map_path}")

    # 6. Build LevelSequence (120 frames = 8 beats @ 120 BPM, 30 fps)
    if unreal.EditorAssetLibrary.does_asset_exist(seq_path):
        unreal.EditorAssetLibrary.delete_asset(seq_path)

    asset_tools = unreal.AssetToolsHelpers.get_asset_tools()
    seq = asset_tools.create_asset("HeroVoidSeq", pkg_dir, unreal.LevelSequence, unreal.LevelSequenceFactoryNew())
    seq.set_display_rate(unreal.FrameRate(30, 1))
    seq.set_playback_start(0)
    seq.set_playback_end(120)

    cam_binding = seq.add_possessable(cam)
    hero_binding = seq.add_possessable(hero_actor)

    # CameraCut track pointing to cam_binding
    cam_cut_track = seq.add_track(unreal.MovieSceneCameraCutTrack)
    cam_cut_sec = cam_cut_track.add_section()
    cam_cut_sec.set_range(0, 120)
    cam_cut_sec.set_camera_binding_id(unreal.MovieSceneObjectBindingID())
    try:
        binding_id = unreal.MovieSceneObjectBindingID()
        binding_id.set_editor_property("guid", cam_binding.get_id())
        cam_cut_sec.set_camera_binding_id(binding_id)
    except Exception as exc:
        unreal.log_warning(f"[SpikeA] set_camera_binding_id fallback: {exc}")

    # Keyframe subtle slow hero yaw rotation & camera push-in across 120 frames
    hero_xform_track = hero_binding.add_track(unreal.MovieScene3DTransformTrack)
    hero_sec = hero_xform_track.add_section()
    hero_sec.set_range(0, 120)
    ch = hero_sec.get_all_channels()
    # Channel indices in MovieScene3DTransformSection: 0,1,2=LocXYZ, 3,4,5=RotXYZ
    for frame in (0, 30, 60, 90, 120):
        t = unreal.FrameNumber(frame)
        yaw = 180.0 + math.sin((frame / 120.0) * math.pi * 2.0) * 28.0
        z_bob = 40.0 + math.sin((frame / 30.0) * math.pi) * 6.0
        ch[0].add_key(t, 0.0)
        ch[1].add_key(t, 0.0)
        ch[2].add_key(t, z_bob)
        ch[3].add_key(t, 0.0)
        ch[4].add_key(t, 0.0)
        ch[5].add_key(t, yaw)

    cam_xform_track = cam_binding.add_track(unreal.MovieScene3DTransformTrack)
    cam_sec = cam_xform_track.add_section()
    cam_sec.set_range(0, 120)
    cch = cam_sec.get_all_channels()
    for frame, cam_x in ((0, -640.0), (120, -560.0)):
        t = unreal.FrameNumber(frame)
        cch[0].add_key(t, cam_x)
        cch[1].add_key(t, 0.0)
        cch[2].add_key(t, 110.0)
        cch[3].add_key(t, 0.0)
        cch[4].add_key(t, -2.0)
        cch[5].add_key(t, 0.0)

    unreal.EditorAssetLibrary.save_loaded_asset(seq)
    unreal.log(f"[SpikeA] Saved LevelSequence {seq_path} cleanly!")


if __name__ == "__main__":
    build_hero_void_level_and_sequence()
