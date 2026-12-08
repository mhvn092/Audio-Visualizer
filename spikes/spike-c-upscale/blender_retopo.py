import bpy, sys
argv = sys.argv[sys.argv.index('--') + 1:]
in_glb, out_glb = argv[0], argv[1]
bpy.ops.wm.read_factory_settings(use_empty=True)
bpy.ops.import_scene.gltf(filepath=in_glb)
for obj in bpy.context.scene.objects:
    if obj.type == 'MESH':
        mod = obj.modifiers.new(name='Dec', type='DECIMATE')
        mod.ratio = 0.25
        bpy.context.view_layer.objects.active = obj
        bpy.ops.object.modifier_apply(modifier='Dec')
bpy.ops.export_scene.gltf(filepath=out_glb, export_format='GLB')
