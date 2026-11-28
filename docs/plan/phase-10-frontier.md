# Phase 10: Frontier (optional, ongoing)

Each experiment ships behind a switch with a non-ML fallback and must not hurt the live frame.

## Experiments

1. **Optional Live UE5 StageLink Backend (`ColossusStage.exe`).** For multi-GPU or 16–24 GB+ rigs (RTX 4090/5090),
   pair `colossus.exe`'s 240 Hz `DIRECTOR` over a local WebSocket/UDP StageLink bridge with a packaged live UE5
   renderer (live Lumen + Nanite + Niagara without offline plates) while keeping Go WebGPU Stage as the universal
   baseline.
2. **Real-time diffusion restyle.** Feed Stage's depth/normal/color to a streaming diffusion model with control inputs
   and blend it in breakdowns. Saturates a GPU: second GPU, second PC over NDI, or cloud only.
3. **Live ML stems for streamed audio.** Real-time source separation on NPU/CPU so first plays get true drum/bass/vocal
   envelopes instead of band onsets.
4. **ML beat/downbeat tracking live.** Causal trackers as an alternative to the Phase 0 tracker; keep whichever scores
   better on the test set.
5. **Gaussian-splat worlds** in Stage (splat plugins) from generated or captured scenes; audio-reactive dissolve.
6. **Learned taste.** Train a small preference model on the owner's feedback (Phase 5 Task 6) and the quality-gate
   history to rank families, worlds and shots.
7. **New style families from data.** Cluster tracks with low fit scores; propose new families (with concept frames)
   for the owner to approve and for kits to be built.
8. **Music-video mode.** Full-length L4 renders exported as a 4K video for a track or album (personal use).

## Acceptance

Each experiment: a switch, a fallback, a measured cost, and an A/B against the non-ML path recorded in Results.

## Results

(Fill in.)
