"""Live Unreal Engine 5.8.4 StageLink Receiver (240 Hz UDP -> UE5 Viewport/PIE).

Run inside UnrealEditor.exe:
  D:\Unreal.Engine-v5.8.4-Compiled_www.P30Day.ir\UE_5.8\Engine\Binaries\Win64\UnrealEditor.exe ^
    "spikes/spike-a-ue5-mrq/SpikeA.uproject" ^
    -ExecutePythonScript="studio_ue/live_stagelink.py" -game -ResX=1920 -ResY=1080
"""

from __future__ import annotations

import json
import math
import socket
import unreal


STAGELINK_HOST = "127.0.0.1"
STAGELINK_PORT = 9750
MAP_PATH = "/Game/AnymaStage/ColossusCathedralMap"


class UE5StageLinkReceiver:
    def __init__(self, host: str = STAGELINK_HOST, port: int = STAGELINK_PORT):
        self.sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        self.sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.sock.bind((host, port))
        self.sock.setblocking(False)

        self.cam = None
        self.hero = None
        self.spot_top = None
        self.spot_rim = None
        self.card_l = None
        self.card_r = None
        self.halo_segs = []
        self._bound = False
        self._last_pkt = None
        self._handle = None
        unreal.log(f"[StageLinkUE5] Listening on udp://{host}:{port}")

    def _find_actors(self):
        if self._bound and self.cam is not None:
            return
        world = unreal.EditorLevelLibrary.get_editor_world()
        if world is None:
            return
        self.halo_segs = []
        for actor in unreal.GameplayStatics.get_all_actors_of_class(world, unreal.Actor):
            lbl = actor.get_actor_label()
            if lbl == "ColossusCam":
                self.cam = actor
            elif lbl == "ColossusHero":
                self.hero = actor
            elif lbl == "OverheadGodRaySpot":
                self.spot_top = actor
            elif lbl == "WarmRimSpot":
                self.spot_rim = actor
            elif lbl == "StudioCardLeft":
                self.card_l = actor
            elif lbl == "StudioCardRight":
                self.card_r = actor
            elif lbl.startswith("HaloSeg_"):
                self.halo_segs.append(actor)
        self._bound = self.cam is not None

    def tick(self, delta_seconds: float):
        # Drain UDP socket to latest packet so we have zero backlog latency
        latest = None
        while True:
            try:
                data, _ = self.sock.recvfrom(4096)
                latest = data
            except BlockingIOError:
                break
            except Exception:
                break

        if latest is not None:
            try:
                self._last_pkt = json.loads(latest.decode("utf-8"))
            except Exception:
                return

        if not self._last_pkt:
            return

        self._find_actors()
        pkt = self._last_pkt

        cam_pos = pkt.get("cam_pos", [0.0, 2.2, 9.5])
        cam_look = pkt.get("cam_look", [0.0, 2.0, 0.0])
        fov = float(pkt.get("fov", 45.0))
        key_gain = float(pkt.get("key", 0.8))
        rim_gain = float(pkt.get("rim", 0.6))
        acc = pkt.get("acc", [0.72, 0.84, 1.0])
        flash = float(pkt.get("flash", 0.0))
        blackout = bool(pkt.get("blk", False))
        t_sec = float(pkt.get("t_ms", 0.0)) / 1000.0

        # Map Go Stage Y-up meters (x, y, z) -> UE5 Z-up centimeters (-z*100, x*100, y*100)
        if self.cam is not None:
            ux = -float(cam_pos[2]) * 82.0
            uy = float(cam_pos[0]) * 82.0
            uz = max(85.0, float(cam_pos[1]) * 85.0)
            lx = -float(cam_look[2]) * 82.0
            ly = float(cam_look[0]) * 82.0
            lz = max(240.0, float(cam_look[1]) * 120.0)
            pos_v = unreal.Vector(ux, uy, uz)
            look_v = unreal.Vector(lx, ly, lz)
            rot = unreal.MathLibrary.find_look_at_rotation(pos_v, look_v)
            self.cam.set_actor_location_and_rotation(pos_v, rot, False, True)
            if hasattr(self.cam, "get_cine_camera_component"):
                cc = self.cam.get_cine_camera_component()
                if cc is not None and 18.0 <= fov <= 90.0:
                    fl = 18.0 / math.tan(math.radians(fov) * 0.5)
                    cc.current_focal_length = max(18.0, min(85.0, fl))

        dim = 0.04 if blackout else 1.0
        lin_acc = unreal.LinearColor(
            max(0.05, float(acc[0])),
            max(0.05, float(acc[1])),
            max(0.05, float(acc[2])),
            1.0,
        )

        if self.spot_top is not None:
            sc = self.spot_top.spot_light_component
            sc.set_intensity((220000.0 + 380000.0 * key_gain + 450000.0 * flash) * dim)
            sc.set_light_color(lin_acc)

        if self.spot_rim is not None:
            sr = self.spot_rim.spot_light_component
            sr.set_intensity((90000.0 + 260000.0 * rim_gain) * dim)
            sr.set_light_color(lin_acc)

        if self.card_l is not None:
            cl = self.card_l.light_component
            cl.set_intensity((90000.0 + 180000.0 * key_gain) * dim)
            cl.set_light_color(lin_acc)

        if self.card_r is not None:
            cr = self.card_r.light_component
            cr.set_intensity((80000.0 + 140000.0 * rim_gain) * dim)

        if self.hero is not None:
            yaw = 90.0 + math.sin(t_sec * 0.35) * 12.0
            z_off = 12.0 + math.sin(t_sec * 1.1) * 4.0
            self.hero.set_actor_location_and_rotation(
                unreal.Vector(0.0, 0.0, z_off),
                unreal.Rotator(pitch=0.0, yaw=yaw, roll=0.0),
                False,
                True,
            )


_RECEIVER = None


def start_live_stagelink():
    global _RECEIVER
    try:
        level_sub = unreal.get_editor_subsystem(unreal.LevelEditorSubsystem)
        if unreal.EditorAssetLibrary.does_asset_exist(MAP_PATH):
            level_sub.load_level(MAP_PATH)
    except Exception as exc:
        unreal.log_warning(f"[StageLinkUE5] level load note: {exc}")

    _RECEIVER = UE5StageLinkReceiver()
    _RECEIVER._handle = unreal.register_slate_post_tick_callback(_RECEIVER.tick)


if __name__ == "__main__":
    start_live_stagelink()
