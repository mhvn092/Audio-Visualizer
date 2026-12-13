import time
import unreal


@unreal.uclass()
class ColossusSpikeAExecutor(unreal.MoviePipelinePythonHostExecutor):
    activeMoviePipeline = unreal.uproperty(unreal.MoviePipeline)
    spikeQueue = unreal.uproperty(unreal.MoviePipelineQueue)
    renderStartTime = unreal.uproperty(float)

    def _post_init(self):
        self.activeMoviePipeline = None
        self.spikeQueue = None
        self.renderStartTime = 0.0

    @unreal.ufunction(override=True)
    def execute_delayed(self, inPipelineQueue):
        (_, _, cmd_params) = unreal.SystemLibrary.parse_command_line(
            unreal.SystemLibrary.get_command_line()
        )
        seq_path = cmd_params.get("LevelSequence", "/Game/AnymaStage/ColossusCathedralSeq.ColossusCathedralSeq")
        map_path = cmd_params.get("Map", "/Game/AnymaStage/ColossusCathedralMap.ColossusCathedralMap")
        res_x = int(cmd_params.get("ResX", "2560"))
        res_y = int(cmd_params.get("ResY", "1440"))
        frames = int(cmd_params.get("Frames", "120"))
        spatial = int(cmd_params.get("Spatial", "1"))
        temporal = int(cmd_params.get("Temporal", "4"))
        variant = cmd_params.get("Variant", "exr_anyma_1440p")
        proj_dir = unreal.Paths.convert_relative_path_to_full(unreal.Paths.project_dir()).rstrip("/")
        out_dir = cmd_params.get("OutDir", f"{proj_dir}/out/{variant}")

        unreal.log(f"[SpikeA] Configuring MRQ job: map={map_path} seq={seq_path} {res_x}x{res_y}, {frames}f @30fps, SS={spatial}, TS={temporal}, Out={out_dir}")

        self.spikeQueue = unreal.new_object(unreal.MoviePipelineQueue, outer=self)
        job = self.spikeQueue.allocate_new_job(unreal.MoviePipelineExecutorJob)
        job.sequence = unreal.SoftObjectPath(seq_path)
        job.map = unreal.SoftObjectPath(map_path)

        cfg = job.get_configuration()

        out_set = cfg.find_or_add_setting_by_class(unreal.MoviePipelineOutputSetting)
        out_set.output_directory = unreal.DirectoryPath(out_dir)
        out_set.output_resolution = unreal.IntPoint(res_x, res_y)
        out_set.file_name_format = "{render_pass}.{frame_number}"
        out_set.output_frame_rate = unreal.FrameRate(30, 1)
        out_set.use_custom_frame_rate = True
        out_set.use_custom_playback_range = True
        out_set.custom_start_frame = 0
        out_set.custom_end_frame = frames
        out_set.override_existing_output = True

        aa = cfg.find_or_add_setting_by_class(unreal.MoviePipelineAntiAliasingSetting)
        aa.spatial_sample_count = spatial
        aa.temporal_sample_count = temporal
        aa.override_anti_aliasing = True

        deferred = cfg.find_or_add_setting_by_class(unreal.MoviePipelineDeferredPassBase)
        deferred.disable_multisample_effects = False

        depth_mat = unreal.load_asset(
            "/MovieRenderPipeline/Materials/MovieRenderQueue_WorldDepth.MovieRenderQueue_WorldDepth"
        )
        norm_mat = unreal.load_asset(
            "/MovieRenderPipeline/Materials/MovieRenderQueue_WorldNormal.MovieRenderQueue_WorldNormal"
        )
        if not depth_mat or not norm_mat:
            unreal.log_error("[SpikeA] Failed to load built-in MRQ WorldDepth / WorldNormal materials!")
            self.on_executor_errored()
            return

        passes = unreal.Array(unreal.MoviePipelinePostProcessPass)
        p_depth = unreal.MoviePipelinePostProcessPass()
        p_depth.enabled = True
        p_depth.material = depth_mat
        passes.append(p_depth)

        p_norm = unreal.MoviePipelinePostProcessPass()
        p_norm.enabled = True
        p_norm.material = norm_mat
        passes.append(p_norm)
        deferred.additional_post_process_materials = passes

        exr = cfg.find_or_add_setting_by_class(unreal.MoviePipelineImageSequenceOutput_EXR)
        exr.compression = unreal.EXRCompressionFormat.PIZ
        exr.multilayer = False

        cfg.initialize_transient_settings()

        self.activeMoviePipeline = unreal.new_object(
            self.target_pipeline_class,
            outer=self.get_last_loaded_world(),
            base_type=unreal.MoviePipeline,
        )
        self.activeMoviePipeline.on_movie_pipeline_work_finished_delegate.add_function_unique(
            self, "on_movie_pipeline_finished"
        )
        self.renderStartTime = time.perf_counter()
        self.activeMoviePipeline.initialize(job)

    @unreal.ufunction(override=True)
    def is_rendering(self):
        return self.activeMoviePipeline is not None

    @unreal.ufunction(ret=None, params=[unreal.MoviePipelineOutputData])
    def on_movie_pipeline_finished(self, results):
        elapsed = time.perf_counter() - self.renderStartTime
        unreal.log(f"[SpikeA] MRQ finished! success={results.success} elapsed={elapsed:.2f}s")
        self.activeMoviePipeline = None
        self.on_executor_finished_impl()
