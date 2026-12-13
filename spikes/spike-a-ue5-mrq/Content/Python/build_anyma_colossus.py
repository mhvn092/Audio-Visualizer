"""Build an Anyma-grade Chrome Colossus cathedral stage in UE 5.8.4.

Creates:
  - /Game/AnymaStage/M_LiquidChrome
  - /Game/AnymaStage/M_DarkObsidian
  - /Game/AnymaStage/M_EmissiveHalo
  - /Game/AnymaStage/M_WetBlackFloor
  - /Game/AnymaStage/ColossusCathedralMap
  - /Game/AnymaStage/ColossusCathedralSeq (120 frames @ 30fps = 8 beats @ 120 BPM)
"""

import math
import unreal


PKG_DIR = "/Game/AnymaStage"
MAP_PATH = f"{PKG_DIR}/ColossusCathedralMap"
SEQ_PATH = f"{PKG_DIR}/ColossusCathedralSeq"


def _make_constant3(mat, r, g, b, x=-350, y=0):
    node = unreal.MaterialEditingLibrary.create_material_expression(
        mat, unreal.MaterialExpressionConstant3Vector, x, y
    )
    node.set_editor_property("constant", unreal.LinearColor(r, g, b, 1.0))
    return node


def _make_scalar(mat, val, x=-350, y=0):
    node = unreal.MaterialEditingLibrary.create_material_expression(
        mat, unreal.MaterialExpressionConstant, x, y
    )
    node.set_editor_property("r", float(val))
    return node


def create_pbr_material(name: str, base_rgb, metallic: float, roughness: float, emissive_rgb=None, used_with_skel: bool = False):
    asset_path = f"{PKG_DIR}/{name}"
    if unreal.EditorAssetLibrary.does_asset_exist(asset_path):
        unreal.EditorAssetLibrary.delete_asset(asset_path)

    asset_tools = unreal.AssetToolsHelpers.get_asset_tools()
    mat = asset_tools.create_asset(name, PKG_DIR, unreal.Material, unreal.MaterialFactoryNew())
    if used_with_skel:
        mat.set_editor_property("used_with_skeletal_mesh", True)

    c_base = _make_constant3(mat, *base_rgb, x=-380, y=-180)
    unreal.MaterialEditingLibrary.connect_material_property(
        c_base, "", unreal.MaterialProperty.MP_BASE_COLOR
    )

    s_met = _make_scalar(mat, metallic, x=-380, y=0)
    unreal.MaterialEditingLibrary.connect_material_property(
        s_met, "", unreal.MaterialProperty.MP_METALLIC
    )

    s_rough = _make_scalar(mat, roughness, x=-380, y=140)
    unreal.MaterialEditingLibrary.connect_material_property(
        s_rough, "", unreal.MaterialProperty.MP_ROUGHNESS
    )

    if emissive_rgb is not None:
        c_em = _make_constant3(mat, *emissive_rgb, x=-380, y=280)
        unreal.MaterialEditingLibrary.connect_material_property(
            c_em, "", unreal.MaterialProperty.MP_EMISSIVE_COLOR
        )

    unreal.MaterialEditingLibrary.recompile_material(mat)
    unreal.EditorAssetLibrary.save_loaded_asset(mat)
    return mat


def _spawn_static(editor_actor_sub, mesh, mat, label, loc, rot, scale):
    actor = editor_actor_sub.spawn_actor_from_class(unreal.StaticMeshActor, loc, rot)
    actor.set_actor_label(label)
    smc = actor.static_mesh_component
    smc.set_static_mesh(mesh)
    if mat is not None:
        num_mats = smc.get_num_materials()
        for idx in range(max(1, num_mats)):
            smc.set_material(idx, mat)
    actor.set_actor_scale3d(scale)
    return actor


def build_anyma_colossus_stage():
    if not unreal.EditorAssetLibrary.does_directory_exist(PKG_DIR):
        unreal.EditorAssetLibrary.make_directory(PKG_DIR)

    # 1. Create crisp physically-based stage materials
    m_chrome = create_pbr_material("M_LiquidChrome", (0.88, 0.91, 0.96), 1.0, 0.05, used_with_skel=True)
    m_obsidian = create_pbr_material("M_DarkObsidian", (0.022, 0.025, 0.032), 0.90, 0.14, used_with_skel=True)
    m_halo = create_pbr_material("M_EmissiveHalo", (0.85, 0.92, 1.0), 0.0, 0.2, emissive_rgb=(18.0, 22.0, 32.0))
    m_seam = create_pbr_material("M_EmissiveAmber", (1.0, 0.72, 0.45), 0.0, 0.2, emissive_rgb=(12.0, 6.5, 3.0))
    m_floor = create_pbr_material("M_WetBlackFloor", (0.005, 0.006, 0.008), 0.30, 0.12)

    # 2. Load or create fresh level
    level_sub = unreal.get_editor_subsystem(unreal.LevelEditorSubsystem)
    editor_actor_sub = unreal.get_editor_subsystem(unreal.EditorActorSubsystem)

    if unreal.EditorAssetLibrary.does_asset_exist(MAP_PATH):
        level_sub.load_level(MAP_PATH)
        for actor in list(editor_actor_sub.get_all_level_actors()):
            cls_name = actor.get_class().get_name()
            if cls_name in (
                "StaticMeshActor",
                "SkeletalMeshActor",
                "RectLight",
                "DirectionalLight",
                "PointLight",
                "SpotLight",
                "SkyLight",
                "ExponentialHeightFog",
                "PostProcessVolume",
                "CineCameraActor",
                "PlayerStart",
            ):
                editor_actor_sub.destroy_actor(actor)
    else:
        if not level_sub.new_level(MAP_PATH):
            raise RuntimeError(f"Failed to create level {MAP_PATH}")

    cube_mesh = unreal.load_asset("/Engine/BasicShapes/Cube.Cube")
    cyl_mesh = unreal.load_asset("/Engine/BasicShapes/Cylinder.Cylinder")
    plane_mesh = unreal.load_asset("/Engine/BasicShapes/Plane.Plane")

    # 3. Hero: Sculpted Cybernetic Android (SKM_Quinn_Simple or SKM_Manny_Simple) scaled 3.2x (~5.8m tall)
    hero_skel = unreal.load_asset("/Game/Characters/Mannequins/Meshes/SKM_Quinn_Simple.SKM_Quinn_Simple")
    if hero_skel is None:
        hero_skel = unreal.load_asset("/Game/Characters/Mannequins/Meshes/SKM_Manny_Simple.SKM_Manny_Simple")
    if hero_skel is None:
        raise RuntimeError("Failed to load Mannequin skeletal mesh from /Game/Characters/Mannequins/Meshes/")

    idle_anim = unreal.load_asset("/Game/Characters/Mannequins/Anims/Unarmed/MM_Idle.MM_Idle")

    # Skeletal meshes face +Y in UE5; Yaw=+90 faces -X (directly toward camera at X=-760)
    hero_actor = editor_actor_sub.spawn_actor_from_class(
        unreal.SkeletalMeshActor,
        unreal.Vector(0.0, 0.0, 12.0),
        unreal.Rotator(pitch=0.0, yaw=90.0, roll=0.0),
    )
    hero_actor.set_actor_label("ColossusHero")
    hero_actor.set_actor_scale3d(unreal.Vector(3.2, 3.2, 3.2))
    sk_comp = hero_actor.skeletal_mesh_component
    sk_comp.set_skeletal_mesh_asset(hero_skel)
    num_hero_mats = sk_comp.get_num_materials()
    for idx in range(max(1, num_hero_mats)):
        # Primary sculpted armor plates in mirror liquid chrome, secondary joints in dark obsidian
        sk_comp.set_material(idx, m_chrome if idx == 0 else m_obsidian)

    # Wide dark mirror plinth under the colossus
    _spawn_static(
        editor_actor_sub,
        cyl_mesh,
        m_floor,
        "HeroPlinth",
        unreal.Vector(0.0, 0.0, 4.0),
        unreal.Rotator(0.0, 0.0, 0.0),
        unreal.Vector(4.4, 4.4, 0.08),
    )

    # 4. Wet reflective black stage floor (mirror reflections via Lumen)
    _spawn_static(
        editor_actor_sub,
        plane_mesh,
        m_floor,
        "WetStageFloor",
        unreal.Vector(200.0, 0.0, 0.0),
        unreal.Rotator(0.0, 0.0, 0.0),
        unreal.Vector(45.0, 45.0, 1.0),
    )

    # 5. Segmented Glowing Architectural Halo Ring behind hero (X=+165cm, centered at Z=355cm)
    halo_center = unreal.Vector(165.0, 0.0, 355.0)
    halo_radius = 245.0
    segments = 72
    seg_chord = (2.0 * math.pi * halo_radius) / segments
    for i in range(segments):
        ang = (i / segments) * 2.0 * math.pi
        y_pos = math.sin(ang) * halo_radius
        z_pos = halo_center.z + math.cos(ang) * halo_radius
        # Rotate cylinder (Z-aligned) to lie tangent in the YZ plane
        _spawn_static(
            editor_actor_sub,
            cyl_mesh,
            m_halo,
            f"HaloSeg_{i:02d}",
            unreal.Vector(halo_center.x, y_pos, z_pos),
            unreal.Rotator(pitch=0.0, yaw=0.0, roll=math.degrees(ang) + 90.0),
            unreal.Vector(0.042, 0.042, (seg_chord / 100.0) * 1.06),
        )

    # 6. Brutalist Obsidian Cathedral Monolith Columns flanking the background (X = +340..+520cm)
    monoliths = [
        ("CathedralPillar_L1", unreal.Vector(340.0, -420.0, 520.0), unreal.Vector(0.95, 1.45, 10.6), -400.0),
        ("CathedralPillar_R1", unreal.Vector(340.0, 420.0, 520.0), unreal.Vector(0.95, 1.45, 10.6), 400.0),
        ("CathedralPillar_L2", unreal.Vector(520.0, -720.0, 580.0), unreal.Vector(1.3, 1.9, 12.0), -690.0),
        ("CathedralPillar_R2", unreal.Vector(520.0, 720.0, 580.0), unreal.Vector(1.3, 1.9, 12.0), 690.0),
    ]
    for label, pos, sc, strip_y in monoliths:
        _spawn_static(
            editor_actor_sub,
            cube_mesh,
            m_obsidian,
            label,
            pos,
            unreal.Rotator(0.0, 0.0, 0.0),
            sc,
        )
        # Thin architectural light strip on inner face
        _spawn_static(
            editor_actor_sub,
            cube_mesh,
            m_halo if "1" in label else m_seam,
            f"{label}_Strip",
            unreal.Vector(pos.x - sc.x * 50.5, strip_y, pos.z),
            unreal.Rotator(0.0, 0.0, 0.0),
            unreal.Vector(0.025, 0.035, sc.z * 0.92),
        )

    # 7. Concert Volumetric Fog (subtle & deep black, carries overhead spotlight beam)
    fog = editor_actor_sub.spawn_actor_from_class(
        unreal.ExponentialHeightFog, unreal.Vector(0.0, 0.0, 0.0), unreal.Rotator(0.0, 0.0, 0.0)
    )
    fog.set_actor_label("StageVolumetricFog")
    fc = fog.component
    fc.set_editor_property("fog_density", 0.0025)
    fc.set_editor_property("fog_height_falloff", 0.15)
    fc.set_editor_property("start_distance", 180.0)
    for prop, val in (
        ("enable_volumetric_fog", True),
        ("volumetric_fog_scattering_distribution", 0.72),
        ("volumetric_fog_albedo", unreal.Color(r=42, g=56, b=82, a=255)),
        ("volumetric_fog_extinction_scale", 0.65),
        ("volumetric_fog_distance", 2200.0),
    ):
        try:
            fc.set_editor_property(prop, val)
        except Exception as exc:
            unreal.log_warning(f"[AnymaStage] fog property {prop} note: {exc}")

    # 8. Studio Light-Cards & Concert Spotlights
    # Left ice-blue vertical studio strip (makes razor specular chrome reflections across the face & chest)
    card_l = editor_actor_sub.spawn_actor_from_class(
        unreal.RectLight, unreal.Vector(-260.0, -340.0, 360.0), unreal.Rotator(pitch=-10.0, yaw=42.0, roll=0.0)
    )
    card_l.set_actor_label("StudioCardLeft")
    lc_l = card_l.light_component
    lc_l.set_intensity_units(unreal.LightUnits.LUMENS)
    lc_l.set_intensity(220000.0)
    lc_l.set_attenuation_radius(3000.0)
    lc_l.set_source_width(36.0)
    lc_l.set_source_height(680.0)
    lc_l.set_light_color(unreal.LinearColor(0.68, 0.85, 1.0, 1.0))

    # Right silver-white vertical studio strip
    card_r = editor_actor_sub.spawn_actor_from_class(
        unreal.RectLight, unreal.Vector(-220.0, 340.0, 340.0), unreal.Rotator(pitch=-8.0, yaw=-138.0, roll=0.0)
    )
    card_r.set_actor_label("StudioCardRight")
    lc_r = card_r.light_component
    lc_r.set_intensity_units(unreal.LightUnits.LUMENS)
    lc_r.set_intensity(180000.0)
    lc_r.set_attenuation_radius(3000.0)
    lc_r.set_source_width(28.0)
    lc_r.set_source_height(640.0)
    lc_r.set_light_color(unreal.LinearColor(0.96, 0.98, 1.0, 1.0))

    # Frontal subtle key fill so facial chrome planes stay sculptural
    card_fill = editor_actor_sub.spawn_actor_from_class(
        unreal.RectLight, unreal.Vector(-520.0, 0.0, 560.0), unreal.Rotator(pitch=-18.0, yaw=0.0, roll=0.0)
    )
    card_fill.set_actor_label("StudioCardCrown")
    lc_f = card_fill.light_component
    lc_f.set_intensity_units(unreal.LightUnits.LUMENS)
    lc_f.set_intensity(95000.0)
    lc_f.set_attenuation_radius(2800.0)
    lc_f.set_source_width(360.0)
    lc_f.set_source_height(70.0)
    lc_f.set_light_color(unreal.LinearColor(0.80, 0.90, 1.0, 1.0))

    # Overhead Concert SpotLight cutting volumetric beam down onto the chrome android
    spot_top = editor_actor_sub.spawn_actor_from_class(
        unreal.SpotLight, unreal.Vector(30.0, 0.0, 1020.0), unreal.Rotator(pitch=-86.0, yaw=0.0, roll=0.0)
    )
    spot_top.set_actor_label("OverheadGodRaySpot")
    sc_top = spot_top.spot_light_component
    sc_top.set_intensity_units(unreal.LightUnits.LUMENS)
    sc_top.set_intensity(550000.0)
    sc_top.set_attenuation_radius(3500.0)
    sc_top.set_inner_cone_angle(16.0)
    sc_top.set_outer_cone_angle(28.0)
    sc_top.set_volumetric_scattering_intensity(7.0)
    sc_top.set_light_color(unreal.LinearColor(0.82, 0.92, 1.0, 1.0))

    # Warm-amber rear-right rim SpotLight for dramatic edge separation
    spot_rim = editor_actor_sub.spawn_actor_from_class(
        unreal.SpotLight, unreal.Vector(340.0, 260.0, 560.0), unreal.Rotator(pitch=-25.0, yaw=-142.0, roll=0.0)
    )
    spot_rim.set_actor_label("WarmRimSpot")
    sc_rim = spot_rim.spot_light_component
    sc_rim.set_intensity_units(unreal.LightUnits.LUMENS)
    sc_rim.set_intensity(220000.0)
    sc_rim.set_attenuation_radius(2800.0)
    sc_rim.set_inner_cone_angle(18.0)
    sc_rim.set_outer_cone_angle(34.0)
    sc_rim.set_volumetric_scattering_intensity(3.0)
    sc_rim.set_light_color(unreal.LinearColor(1.0, 0.62, 0.34, 1.0))

    # 9. PostProcessVolume: manual EV100 exposure, crisp restrained bloom, tack-sharp f/11 DOF
    ppv = editor_actor_sub.spawn_actor_from_class(
        unreal.PostProcessVolume, unreal.Vector(0.0, 0.0, 0.0), unreal.Rotator(pitch=0.0, yaw=0.0, roll=0.0)
    )
    ppv.set_actor_label("AnymaPostProcess")
    ppv.unbound = True
    settings = ppv.settings
    settings.override_bloom_intensity = True
    settings.bloom_intensity = 0.10
    settings.override_auto_exposure_method = True
    settings.auto_exposure_method = unreal.AutoExposureMethod.AEM_MANUAL
    settings.override_auto_exposure_bias = True
    settings.auto_exposure_bias = 4.8
    settings.override_depth_of_field_fstop = True
    settings.depth_of_field_fstop = 11.0
    ppv.settings = settings

    # 10. Cinema Camera: 35mm wide-cinema lens, heroic framing capturing full 5.5m Chrome Android + Halo + Monoliths
    cam = editor_actor_sub.spawn_actor_from_class(
        unreal.CineCameraActor, unreal.Vector(-1080.0, -45.0, 210.0), unreal.Rotator(pitch=5.0, yaw=2.4, roll=0.0)
    )
    cam.set_actor_label("ColossusCam")
    cam_comp = cam.get_cine_camera_component()
    cam_comp.current_focal_length = 35.0
    cam_comp.current_aperture = 8.0
    cam_comp.filmback.sensor_width = 36.0
    cam_comp.filmback.sensor_height = 20.25
    focus_set = cam_comp.focus_settings
    focus_set.focus_method = unreal.CameraFocusMethod.MANUAL
    focus_set.manual_focus_distance = 1040.0
    cam_comp.focus_settings = focus_set

    # Move PlayerStart far behind camera so -game mode DefaultPawn sphere never appears at (0,0,0)
    ps = editor_actor_sub.spawn_actor_from_class(
        unreal.PlayerStart, unreal.Vector(-3000.0, 0.0, 200.0), unreal.Rotator(pitch=0.0, yaw=0.0, roll=0.0)
    )
    ps.set_actor_label("StagePlayerStart")

    level_sub.save_current_level()
    unreal.log(f"[AnymaStage] Saved level {MAP_PATH}")

    # 11. Build 120-frame LevelSequence (30 fps = 4s / 8 beats @ 120 BPM)
    if unreal.EditorAssetLibrary.does_asset_exist(SEQ_PATH):
        unreal.EditorAssetLibrary.delete_asset(SEQ_PATH)

    asset_tools = unreal.AssetToolsHelpers.get_asset_tools()
    seq = asset_tools.create_asset("ColossusCathedralSeq", PKG_DIR, unreal.LevelSequence, unreal.LevelSequenceFactoryNew())
    seq.set_display_rate(unreal.FrameRate(30, 1))
    seq.set_playback_start(0)
    seq.set_playback_end(120)

    cam_binding = seq.add_possessable(cam)
    hero_binding = seq.add_possessable(hero_actor)

    cam_cut_track = seq.add_track(unreal.MovieSceneCameraCutTrack)
    cam_cut_sec = cam_cut_track.add_section()
    cam_cut_sec.set_range(0, 120)
    binding_id = unreal.MovieSceneObjectBindingID()
    binding_id.set_editor_property("guid", cam_binding.get_id())
    cam_cut_sec.set_camera_binding_id(binding_id)

    # Skeletal animation track on hero (extend range before 0 so pose is locked on frame 0)
    if idle_anim is not None:
        try:
            skel_track = hero_binding.add_track(unreal.MovieSceneSkeletalAnimationTrack)
            skel_sec = skel_track.add_section()
            skel_sec.set_range(-30, 150)
            skel_sec.params.animation = idle_anim
        except Exception as exc:
            unreal.log_warning(f"[AnymaStage] skeletal anim track fallback: {exc}")

    # Subtle colossal breathing / yaw sweep on Hero (must explicitly keyframe ScaleXYZ=3.2!)
    hero_xform_track = hero_binding.add_track(unreal.MovieScene3DTransformTrack)
    hero_sec = hero_xform_track.add_section()
    hero_sec.set_range(-30, 150)
    hch = hero_sec.get_all_channels()
    for frame in (-30, 0, 30, 60, 90, 120, 150):
        t = unreal.FrameNumber(frame)
        yaw = 90.0 + math.sin((frame / 120.0) * math.pi * 2.0) * 14.0
        z_bob = 12.0 + math.sin((frame / 60.0) * math.pi) * 4.0
        hch[0].add_key(t, 0.0)
        hch[1].add_key(t, 0.0)
        hch[2].add_key(t, z_bob)
        hch[3].add_key(t, 0.0)
        hch[4].add_key(t, 0.0)
        hch[5].add_key(t, yaw)
        hch[6].add_key(t, 3.2)
        hch[7].add_key(t, 3.2)
        hch[8].add_key(t, 3.2)

    # Smooth monumental dolly push-in + subtle arc on Camera
    cam_xform_track = cam_binding.add_track(unreal.MovieScene3DTransformTrack)
    cam_sec = cam_xform_track.add_section()
    cam_sec.set_range(0, 120)
    cch = cam_sec.get_all_channels()
    for frame in (0, 60, 120):
        u = frame / 120.0
        t = unreal.FrameNumber(frame)
        cx = -1080.0 + u * 140.0
        cy = -45.0 + u * 90.0
        cz = 210.0 + u * 40.0
        pitch = 5.0 - u * 1.5
        yaw = 2.4 - u * 4.8
        cch[0].add_key(t, cx)
        cch[1].add_key(t, cy)
        cch[2].add_key(t, cz)
        cch[3].add_key(t, 0.0)
        cch[4].add_key(t, pitch)
        cch[5].add_key(t, yaw)
        cch[6].add_key(t, 1.0)
        cch[7].add_key(t, 1.0)
        cch[8].add_key(t, 1.0)

    unreal.EditorAssetLibrary.save_loaded_asset(seq)
    unreal.log(f"[AnymaStage] Saved LevelSequence {SEQ_PATH} cleanly!")


if __name__ == "__main__":
    build_anyma_colossus_stage()
