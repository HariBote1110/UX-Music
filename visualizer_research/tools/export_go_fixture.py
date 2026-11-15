#!/usr/bin/env python3
"""Export the Go waveform-analyser fixture (pkg/audio/testdata).

Writes two files, byte-identical across runs:
  * waveform_fixture.wav  mono 48 kHz 16-bit PCM: one excerpt per segment of the
    tone_sweep, level_steps and band_noise groups, concatenated without gaps.
  * waveform_fixture.json the excerpt table: measured steady medians (px), the
    Python reference model's heights (px) at every 10 ms snapshot, and the
    model parameters.

The reference model is evaluated on the full decimated signal, exactly as
fit_spectral.py does, so the snapshot positions refer to absolute time.

Run:  python3 export_go_fixture.py
"""
import json
import math
import sys
import wave
from pathlib import Path

import numpy as np

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import measured as m  # noqa: E402
import wave_model as wm  # noqa: E402
from wave_model import ModelParams  # noqa: E402

REPO = HERE.parents[1]
OUT_DIR = REPO / "pkg" / "audio" / "testdata"
WAV_PATH = OUT_DIR / "waveform_fixture.wav"
JSON_PATH = OUT_DIR / "waveform_fixture.json"
FIT_PATH = HERE.parent / "out" / "fit" / "spectral_results.json"

SRC_FS = 48000
ANALYSIS_FS = 22050
GROUPS = ("tone_sweep", "level_steps", "band_noise")
EXCERPT_START_S = 0.40
EXCERPT_LEN_S = {"tone_sweep": 0.12, "level_steps": 0.45, "band_noise": 0.45}
SNAP_FIRST = 3360   # 70 ms at 48 kHz
SNAP_STEP = 480     # 10 ms at 48 kHz

# Fallback: the best-fit values recorded in out/fit/spectral_results.json.
FALLBACK = {
    "edges_hz": [0.0, 107.666015625, 193.798828125, 581.396484375,
                 1528.857421875, 4844.970703125, 10012.939453125],
    "edge_bins": [0, 3, 5, 14, 36, 113, 233],
    "db_lo": -45.559638766602134,
    "db_hi": 1.6903978869509175,
    "gamma": 2.9135057124127286,
}


def load_params():
    """Best-fit (smallest rms_px) combo of the spectral fit, or the fallback."""
    cfg = dict(FALLBACK)
    if FIT_PATH.exists():
        combos = json.loads(FIT_PATH.read_text(encoding="utf-8"))["combos"]
        best = min(combos, key=lambda c: c["rms_px"])
        assert best["fs_a"] == ANALYSIS_FS and best["n_fft"] == 512
        assert best["window"] == "hann" and best["combine"] == "sum_mag"
        cfg = {k: best[k] for k in ("edges_hz", "edge_bins", "db_lo", "db_hi", "gamma")}
    else:
        print("spectral_results.json missing: using hard-coded best-fit values", file=sys.stderr)
    params = ModelParams(
        fs_a=ANALYSIS_FS,
        n_fft=512,
        window="hann",
        combine="sum_mag",
        edges_hz=tuple(float(v) for v in cfg["edges_hz"]),
        db_lo=float(cfg["db_lo"]),
        db_hi=float(cfg["db_hi"]),
        gamma=float(cfg["gamma"]),
        band_gain_db=(0.0,) * 6,
        h_min=4.0,
        h_max=64.0,
    )
    return params, cfg


def quantise(x):
    """Round to 16-bit (scale 32768) so the model sees exactly what the WAV holds."""
    q = np.clip(np.rint(x * 32768.0), -32768, 32767).astype(np.int16)
    return q, q.astype(np.float64) / 32768.0


def main():
    params, cfg = load_params()
    left = m.signal_48k_stereo()[:, 0]
    q, xq = quantise(left)
    decimated = wm.decimate_left(xq, ANALYSIS_FS)

    excerpts = []
    pcm_parts = []
    offset = 0
    for group in GROUPS:
        for seg in m.segments_in_group(group):
            start48 = int(round(seg["start_s"] * SRC_FS))
            s0 = start48 + int(round(EXCERPT_START_S * SRC_FS))
            length = int(round(EXCERPT_LEN_S[group] * SRC_FS))
            pcm_parts.append(q[s0:s0 + length])

            snapshots = []
            for end in range(SNAP_FIRST, length + 1, SNAP_STEP):
                absolute22 = int(round((s0 + end) * ANALYSIS_FS / SRC_FS))
                heights = wm.snapshot_heights(decimated, absolute22, params)
                snapshots.append({
                    "end_sample": end,
                    "model_px": [float(v) for v in heights],
                })

            measured = m.steady_median(seg["name"])
            excerpts.append({
                "name": seg["name"],
                "group": group,
                "offset_samples": offset,
                "length_samples": length,
                "measured_px": [float(v) for v in measured],
                "snapshots": snapshots,
            })
            offset += length

    pcm = np.concatenate(pcm_parts).astype("<i2")
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    with wave.open(str(WAV_PATH), "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(SRC_FS)
        w.writeframes(pcm.tobytes())

    doc = {
        "sample_rate": SRC_FS,
        "params": {
            "analysis_rate": ANALYSIS_FS,
            "fft_size": 512,
            "window": "hann_periodic",
            "combine": "sum_mag",
            "edge_bins": cfg["edge_bins"],
            "edges_hz": [float(v) for v in cfg["edges_hz"]],
            "db_lo": float(cfg["db_lo"]),
            "db_hi": float(cfg["db_hi"]),
            "gamma": float(cfg["gamma"]),
            "h_min": 4.0,
            "h_max": 64.0,
            "tick_s": 0.1,
            "quantisation": "int16, scale 32768",
        },
        "excerpts": excerpts,
    }
    JSON_PATH.write_text(json.dumps(doc, indent=1, ensure_ascii=False) + "\n", encoding="utf-8")

    print(f"excerpts={len(excerpts)} wav_bytes={WAV_PATH.stat().st_size} "
          f"json_bytes={JSON_PATH.stat().st_size}")


if __name__ == "__main__":
    main()
