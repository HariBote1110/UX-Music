#!/usr/bin/env python3
"""Render a synthetic video with bars of KNOWN heights and the test audio at a KNOWN offset.

Used only to verify analyse_recording.py. Writes the ground-truth CSV alongside the video.

Bar height is a known function of SIGNAL time t (not video time):
    height_i(t) = round(6 + 74 * (0.5 + 0.5 * sin(2*pi*(0.5 + 0.25*i)*t + i)))
and is exactly 6 px while t < 0 or t > signal duration. Video frame k shows t = k/fps - offset.
"""
import argparse
import csv
import math
import subprocess
import sys
import tempfile
from pathlib import Path

import cv2
import numpy as np
from scipy.io import wavfile

sys.path.insert(0, str(Path(__file__).resolve().parent))
import gen_test_signal as gen  # noqa: E402

WIDTH, HEIGHT = 400, 300
BACKGROUND = (30, 30, 30)
BAR_COLOUR = (235, 235, 235)
BAR_W, BAR_GAP = 8, 6
REGION = (150, 100, 250, 200)  # x0, y0, x1, y1 (exclusive) for the bar area
DISTRACTOR = ((5, 5), (44, 14))  # 40 x 10 white rectangle, far outside the bar area
CENTRE_ROW = 150               # bar centre for --anchor centre
BOTTOM_ROW = 190               # bottom bar row for --anchor bottom
H_MIN, H_MAX = 6, 80


def bar_height(i, t, duration_s):
    """Known bar height (px) for bar i at signal time t."""
    if t < 0.0 or t > duration_s:
        return H_MIN
    value = 6 + 74 * (0.5 + 0.5 * math.sin(2.0 * math.pi * (0.5 + 0.25 * i) * t + i))
    return int(round(value))


def bar_columns(n_bars):
    """Left x of each bar and the common right inclusive offset (BAR_W - 1)."""
    x0, _, x1, _ = REGION
    total = n_bars * BAR_W + (n_bars - 1) * BAR_GAP
    start = x0 + (x1 - x0 - total) // 2
    return [start + i * (BAR_W + BAR_GAP) for i in range(n_bars)]


def bar_rows(height, anchor):
    """Return (top, bottom) inclusive full-frame rows for a bar of this height."""
    if anchor == "centre":
        top = CENTRE_ROW - height // 2
        bottom = top + height - 1
    else:
        bottom = BOTTOM_ROW
        top = bottom - height + 1
    return top, bottom


def render_frame(heights, lefts, anchor):
    img = np.full((HEIGHT, WIDTH, 3), BACKGROUND, dtype=np.uint8)
    cv2.rectangle(img, DISTRACTOR[0], DISTRACTOR[1], (255, 255, 255), -1)
    for h, left in zip(heights, lefts):
        top, bottom = bar_rows(h, anchor)
        cv2.rectangle(img, (left, top), (left + BAR_W - 1, bottom), BAR_COLOUR, -1)
    return img


def synthesise(out, offset_s=2.0, bars=6, anchor="centre", fps=60, truth_csv=None,
               max_signal_s=None, silent_audio=False):
    """Render the video, mux the audio, and write the truth CSV. Returns the path info."""
    if anchor not in ("centre", "bottom"):
        raise ValueError("anchor must be centre or bottom")
    samples, _ = gen.build_signal()
    if max_signal_s is not None:
        samples = samples[: int(round(max_signal_s * gen.SR))]
    duration_s = samples.shape[0] / gen.SR
    audio = np.concatenate([np.zeros((int(round(offset_s * gen.SR)), 2)), samples])
    if silent_audio:
        audio = np.zeros_like(audio)  # same length, digital silence

    n_frames = int(math.ceil(round((offset_s + duration_s) * fps, 6)))
    lefts = bar_columns(bars)
    out = Path(out)
    out.parent.mkdir(parents=True, exist_ok=True)

    with tempfile.TemporaryDirectory() as tmp:
        wav = Path(tmp) / "audio.wav"
        wavfile.write(wav, gen.SR, audio.astype(np.float32))
        cmd = ["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin", "-y",
               "-f", "rawvideo", "-pix_fmt", "bgr24", "-s", f"{WIDTH}x{HEIGHT}",
               "-r", str(fps), "-i", "pipe:0",
               "-i", str(wav),
               "-map", "0:v", "-map", "1:a",
               "-c:v", "libx264", "-crf", "12", "-pix_fmt", "yuv420p",
               "-c:a", "alac", "-map_metadata", "-1", str(out)]
        proc = subprocess.Popen(cmd, stdin=subprocess.PIPE)
        truth_rows = []
        for k in range(n_frames):
            t_video = k / fps
            t_signal = t_video - offset_s
            heights = [bar_height(i, t_signal, duration_s) for i in range(bars)]
            proc.stdin.write(render_frame(heights, lefts, anchor).tobytes())
            row = {"frame": k, "t_video_s": f"{t_video:.6f}", "t_signal_s": f"{t_signal:.6f}"}
            for i, h in enumerate(heights):
                top, bottom = bar_rows(h, anchor)
                row[f"bar{i}_top"] = top
                row[f"bar{i}_bottom"] = bottom
                row[f"bar{i}_height"] = h
            truth_rows.append(row)
        proc.stdin.close()
        if proc.wait() != 0:
            raise RuntimeError("ffmpeg failed while encoding the synthetic video")

    if truth_csv is not None:
        fields = ["frame", "t_video_s", "t_signal_s"]
        for i in range(bars):
            fields += [f"bar{i}_top", f"bar{i}_bottom", f"bar{i}_height"]
        truth_csv = Path(truth_csv)
        truth_csv.parent.mkdir(parents=True, exist_ok=True)
        with open(truth_csv, "w", newline="", encoding="utf-8") as fh:
            writer = csv.DictWriter(fh, fieldnames=fields)
            writer.writeheader()
            writer.writerows(truth_rows)
    return {"frames": n_frames, "duration_s": duration_s, "offset_s": offset_s}


def main():
    parser = argparse.ArgumentParser(description="Render a synthetic bar video with known truth.")
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--offset-s", type=float, default=2.0)
    parser.add_argument("--bars", type=int, default=6)
    parser.add_argument("--anchor", choices=["bottom", "centre"], default="centre")
    parser.add_argument("--fps", type=int, default=60)
    parser.add_argument("--truth-csv", type=Path, default=None)
    parser.add_argument("--max-signal-s", type=float, default=None,
                        help="truncate the test signal (the video then ends there)")
    parser.add_argument("--silent-audio", action="store_true",
                        help="mux digital silence of the same length instead of the test signal")
    args = parser.parse_args()
    info = synthesise(args.out, args.offset_s, args.bars, args.anchor, args.fps,
                      args.truth_csv, args.max_signal_s, silent_audio=args.silent_audio)
    print(f"wrote {args.out}: {info['frames']} frames, signal {info['duration_s']:.3f} s, "
          f"offset {info['offset_s']} s")


if __name__ == "__main__":
    main()
