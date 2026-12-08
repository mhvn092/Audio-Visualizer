import time
import torch
from diffusers import UNet2DConditionModel

def main():
    device = "cuda"
    # Cap process VRAM to simulate ComfyUI --lowvram / Studio lease ceiling (~45% of 12GB = 5.4GB max)
    torch.cuda.set_per_process_memory_fraction(0.45, 0)
    unet = UNet2DConditionModel(
        sample_size=128,
        in_channels=4,
        out_channels=4,
        layers_per_block=2,
        block_out_channels=(320, 640, 1280, 1280),
        down_block_types=("CrossAttnDownBlock2D", "CrossAttnDownBlock2D", "CrossAttnDownBlock2D", "DownBlock2D"),
        up_block_types=("UpBlock2D", "CrossAttnUpBlock2D", "CrossAttnUpBlock2D", "CrossAttnUpBlock2D"),
        cross_attention_dim=768,
    ).to(device, dtype=torch.float16).eval()

    x = torch.randn(1, 4, 128, 128, device=device, dtype=torch.float16) # 1024x1024 latent equivalent
    enc = torch.randn(1, 77, 768, device=device, dtype=torch.float16)
    torch.cuda.reset_peak_memory_stats()

    t0 = time.perf_counter()
    step = 0
    with torch.no_grad():
        while time.perf_counter() - t0 < 12.0:
            _ = unet(x, torch.tensor([500], device=device), encoder_hidden_states=enc).sample
            torch.cuda.synchronize()
            step += 1
    peak_mb = torch.cuda.max_memory_allocated() / (1024 ** 2)
    print(f"DIFFUSION_1024_SIM: steps={step} elapsed={time.perf_counter()-t0:.2f}s peak_cuda_mb={peak_mb:.1f}")

if __name__ == "__main__":
    main()
