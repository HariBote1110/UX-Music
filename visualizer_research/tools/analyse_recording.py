#!/usr/bin/env python3
"""Measure the now-playing bars in a screen recording and align them to the test signal.

Steps:
  1. Extract the audio (mono, 48 kHz) with ffmpeg and locate the sync_start and sync_end
     chirps by normalised cross-correlation. This gives offset_s (t_signal = t_video - offset_s)
     and, when both chirps are found, a linear map that also absorbs clock drift.
     With --offset-s the audio is not read at all. If the audio is missing or silent and no
     offset is given, offset_s is 0.0 and alignment is "none" (with a warning).
  2. Scan the ROI once for frame timestamps and temporal max/min projections, pick a threshold
     (Otsu or fixed), and find the bar columns from the column profile.
  3. Scan again and record top/bottom/height of every bar on every frame.

Outputs (in --out-dir): bars.csv, summary.json and, when a manifest is given, plots/<group>.png.

Usage:
  python3 analyse_recording.py <video> --roi x,y,w,h [--bars N] [--out-dir DIR]
      [--manifest JSON] [--threshold auto|0-255] [--invert] [--offset-s S]
  python3 analyse_recording.py <video> --dump-frame <t_s> --out <png>
  python3 analyse_recording.py <video> --dump-activity <png>
"""
import argparse
import csv
import json
import subprocess
import sys
from pathlib import Path

import cv2
import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt  # noqa: E402
import numpy as np  # noqa: E402
from scipy import signal as sps  # noqa: E402

sys.path.insert(0, str(Path(__file__).resolve().parent))
import gen_test_signal as gen  # noqa: E402

SR = gen.SR
ALIGN_HEAD_S = 30.0       # search the first 30 s of audio for sync_start
END_SEARCH_PAD_S = 3.0    # search +-3 s around the expected sync_end position
WARN_PEAK = 0.3
ENVELOPE_HOP = 480        # 10 ms at 48 kHz
SILENCE_PEAK = 1e-6       # an audio track whose peak sample is below this is treated as silent


def _warn(msg, sink):
    sink.append(msg)
    print(f"WARNING: {msg}", file=sys.stderr)


# ---------------------------------------------------------------- audio alignment

def extract_audio(video):
    """Return the video's first audio stream as mono float64 at SR."""
    cmd = ["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin",
           "-i", str(video), "-vn", "-map", "0:a:0", "-ac", "1", "-ar", str(SR),
           "-f", "f32le", "pipe:1"]
    proc = subprocess.run(cmd, capture_output=True)
    if proc.returncode != 0 or not proc.stdout:
        raise RuntimeError(f"could not extract audio from {video}: {proc.stderr.decode(errors='replace')}")
    return np.frombuffer(proc.stdout, dtype="<f4").astype(np.float64)


def _chirp_template(samples, manifest, group):
    seg = next(s for s in manifest["segments"] if s["group"] == group)
    i0, i1 = int(round(seg["start_s"] * SR)), int(round(seg["end_s"] * SR))
    return samples[i0:i1].mean(axis=1), seg["start_s"]


def find_chirp(audio, template, lo, hi):
    """Normalised cross-correlation of template within audio[lo:hi].
    Returns (time_s of template start in the recording, normalised peak value)."""
    seg = audio[lo:hi]
    m = len(template)
    if len(seg) < m:
        raise RuntimeError("search window is shorter than the chirp template")
    corr = sps.correlate(seg, template, mode="valid", method="fft")
    cs = np.concatenate(([0.0], np.cumsum(seg ** 2)))
    energy = cs[m:] - cs[:-m]
    # Floor the window energy relative to the loudest window: in near-silent windows
    # corr and energy are both ~0 and their ratio would otherwise be meaningless.
    floor = max(float(energy.max()) * 1e-4, 1e-30)
    norm = corr / np.sqrt(np.maximum(energy, floor) * np.sum(template ** 2))
    k = int(np.argmax(norm))
    return (lo + k) / SR, float(norm[k])


def align(audio, samples, manifest, warnings):
    """Return the alignment dict with offsets, peaks, drift and a mapping function."""
    tmpl1, s1 = _chirp_template(samples, manifest, "sync_start")
    head_hi = min(len(audio), int(round(ALIGN_HEAD_S * SR)))
    p1, peak1 = find_chirp(audio, tmpl1, 0, head_hi)
    offset_start = p1 - s1
    if peak1 < WARN_PEAK:
        _warn(f"sync_start correlation peak {peak1:.3f} < {WARN_PEAK}: alignment is unreliable",
              warnings)

    result = {"offset_start_s": offset_start, "start_peak": peak1,
              "offset_end_s": None, "end_peak": None, "drift_s": None,
              "p1": p1, "s1": s1, "p2": None, "s2": None}

    tmpl2, s2 = _chirp_template(samples, manifest, "sync_end")
    expected = s2 + offset_start
    lo = max(0, int(round((expected - END_SEARCH_PAD_S) * SR)))
    hi = min(len(audio), int(round((expected + END_SEARCH_PAD_S) * SR)) + len(tmpl2))
    if hi - lo >= len(tmpl2):
        p2, peak2 = find_chirp(audio, tmpl2, lo, hi)
        result.update({"offset_end_s": p2 - s2, "end_peak": peak2,
                       "drift_s": (p2 - s2) - offset_start, "p2": p2, "s2": s2})
        if peak2 < WARN_PEAK:
            _warn(f"sync_end correlation peak {peak2:.3f} < {WARN_PEAK}", warnings)
    return result


def _usable_audio(video):
    """Return (audio, None) when the track has signal, else (None, reason)."""
    try:
        audio = extract_audio(video)
    except RuntimeError:
        return None, "the video has no readable audio track"
    if np.max(np.abs(audio)) < SILENCE_PEAK:
        return None, "the audio track is digitally silent"
    return audio, None


def fixed_offset(offset):
    """Alignment dict for a known offset: no correlation peaks, no drift."""
    return {"offset_start_s": offset, "start_peak": None, "offset_end_s": None,
            "end_peak": None, "drift_s": None, "p1": None, "s1": None, "p2": None, "s2": None}


def make_mapper(al):
    """Return (function t_video -> t_signal, mapping name)."""
    if al["p2"] is not None:
        scale = (al["s2"] - al["s1"]) / (al["p2"] - al["p1"])
        p1, s1 = al["p1"], al["s1"]
        return (lambda tv: s1 + (tv - p1) * scale), "linear"
    offset = al["offset_start_s"]
    return (lambda tv: tv - offset), "constant"


# ---------------------------------------------------------------- video passes

def _open(video):
    cap = cv2.VideoCapture(str(video))
    if not cap.isOpened():
        raise RuntimeError(f"cannot open video {video}")
    return cap


def _check_roi(roi, frame_w, frame_h):
    x, y, w, h = roi
    if w < 1 or h < 1 or x < 0 or y < 0 or x + w > frame_w or y + h > frame_h:
        raise ValueError(f"ROI {roi} is outside the {frame_w}x{frame_h} frame")


def scan(video, roi):
    """Pass 1: timestamps plus temporal max and min projections of the ROI (grey)."""
    cap = _open(video)
    fps = cap.get(cv2.CAP_PROP_FPS)
    frame_w = int(cap.get(cv2.CAP_PROP_FRAME_WIDTH))
    frame_h = int(cap.get(cv2.CAP_PROP_FRAME_HEIGHT))
    _check_roi(roi, frame_w, frame_h)
    x, y, w, h = roi
    ts, mx, mn = [], None, None
    while True:
        ok, frame = cap.read()
        if not ok:
            break
        ts.append(cap.get(cv2.CAP_PROP_POS_MSEC) / 1000.0)
        g = cv2.cvtColor(frame, cv2.COLOR_BGR2GRAY)[y:y + h, x:x + w]
        mx = g.copy() if mx is None else np.maximum(mx, g)
        mn = g.copy() if mn is None else np.minimum(mn, g)
    cap.release()
    n = len(ts)
    if n == 0:
        raise RuntimeError(f"no frames decoded from {video}")
    ts = np.asarray(ts, dtype=np.float64)
    if fps <= 0:
        raise RuntimeError("video reports no frame rate")
    if np.all(np.isfinite(ts)) and np.all(np.diff(ts) > 0):
        source = "CAP_PROP_POS_MSEC"
    else:
        ts = np.arange(n) / fps
        source = "frame_index/fps (POS_MSEC not monotonic)"
    return {"fps": float(fps), "frame_count": n, "ts": ts, "max": mx, "min": mn,
            "timestamp_source": source, "frame_size": (frame_w, frame_h)}


def choose_threshold(sc, threshold, invert):
    proj = sc["min"] if invert else sc["max"]
    if threshold == "auto":
        thr, _ = cv2.threshold(proj, 0, 255, cv2.THRESH_BINARY + cv2.THRESH_OTSU)
        thr = int(thr)
    else:
        thr = int(threshold)
        if not 0 <= thr <= 255:
            raise ValueError("--threshold must be 'auto' or 0-255")
    union = (sc["min"] <= thr) if invert else (sc["max"] > thr)
    return thr, union


def find_bar_runs(union):
    """Contiguous ROI-relative column runs (>= 2 px) where the union mask is set."""
    profile = union.sum(axis=0) > 0
    runs, start = [], None
    for x, v in enumerate(profile):
        if v and start is None:
            start = x
        elif not v and start is not None:
            runs.append((start, x - 1))
            start = None
    if start is not None:
        runs.append((start, len(profile) - 1))
    return [r for r in runs if r[1] - r[0] + 1 >= 2]


def measure(video, roi, runs, thr, invert, n_expected):
    """Pass 2: per-frame top/bottom/height for every bar. Missing rows are NaN."""
    cap = _open(video)
    x0, y0, w, h = roi
    n_bars = len(runs)
    tops = np.full((n_expected, n_bars), np.nan)
    bottoms = np.full((n_expected, n_bars), np.nan)
    heights = np.zeros((n_expected, n_bars), dtype=np.int64)
    k = 0
    while k < n_expected:
        ok, frame = cap.read()
        if not ok:
            break
        g = cv2.cvtColor(frame, cv2.COLOR_BGR2GRAY)[y0:y0 + h, x0:x0 + w]
        fg = (g <= thr) if invert else (g > thr)
        for i, (a, b) in enumerate(runs):
            cols = b - a + 1
            count = fg[:, a:b + 1].sum(axis=1)
            good = np.nonzero(2 * count >= cols)[0]
            if good.size:
                tops[k, i] = good[0] + y0
                bottoms[k, i] = good[-1] + y0
                heights[k, i] = good[-1] - good[0] + 1
        k += 1
    cap.release()
    return tops[:k], bottoms[:k], heights[:k]


# ---------------------------------------------------------------- outputs

def write_csv(path, t_video, t_signal, tops, bottoms, heights):
    n_bars = heights.shape[1]
    fields = ["frame", "t_video_s", "t_signal_s"]
    for i in range(n_bars):
        fields += [f"bar{i}_top", f"bar{i}_bottom", f"bar{i}_height"]
    with open(path, "w", newline="", encoding="utf-8") as fh:
        writer = csv.writer(fh)
        writer.writerow(fields)
        for k in range(len(t_video)):
            row = [k, f"{t_video[k]:.6f}", f"{t_signal[k]:.6f}"]
            for i in range(n_bars):
                if np.isnan(tops[k, i]):
                    row += ["", "", 0]
                else:
                    row += [int(tops[k, i]), int(bottoms[k, i]), int(heights[k, i])]
            writer.writerow(row)


def _envelope_db(samples):
    sq = np.mean(samples ** 2, axis=1)
    nb = len(sq) // ENVELOPE_HOP
    rms = np.sqrt(sq[: nb * ENVELOPE_HOP].reshape(nb, ENVELOPE_HOP).mean(axis=1))
    return np.arange(nb) * (ENVELOPE_HOP / SR), 20 * np.log10(np.maximum(rms, 1e-9))


def write_plots(plot_dir, samples, manifest, t_signal, heights):
    plot_dir.mkdir(parents=True, exist_ok=True)
    t_env, env_db = _envelope_db(samples)
    groups = []
    for seg in manifest["segments"]:
        if seg["group"] not in groups:
            groups.append(seg["group"])
    for group in groups:
        segs = [s for s in manifest["segments"] if s["group"] == group]
        t0 = min(s["start_s"] for s in segs)
        t1 = max(s["end_s"] for s in segs)
        env_mask = (t_env >= t0) & (t_env <= t1)
        bar_mask = (t_signal >= t0 - 0.05) & (t_signal <= t1 + 0.05)
        fig, (ax1, ax2) = plt.subplots(2, 1, figsize=(11, 7), sharex=True)
        ax1.plot(t_env[env_mask], env_db[env_mask], lw=0.8)
        ax1.set_ylabel("test signal RMS (dBFS, 10 ms)")
        ax1.set_title(group)
        for i in range(heights.shape[1]):
            ax2.plot(t_signal[bar_mask], heights[bar_mask, i], lw=0.9, label=f"bar{i}")
        ax2.set_ylabel("bar height (px)")
        ax2.set_xlabel("t_signal (s)")
        if heights.shape[1] <= 10:
            ax2.legend(fontsize=7, ncol=min(6, heights.shape[1]))
        for s in segs:
            for ax in (ax1, ax2):
                ax.axvline(s["start_s"], ls="--", lw=0.6, color="grey")
        fig.tight_layout()
        fig.savefig(plot_dir / f"{group}.png", dpi=100)
        plt.close(fig)


def _frame_interval_ms(t_video):
    """Spread of the gaps between consecutive frame timestamps (ms); exposes variable frame rate."""
    if len(t_video) < 2:
        return {"median": None, "p05": None, "p95": None, "max": None}
    gaps = np.diff(t_video) * 1000.0
    return {"median": float(np.median(gaps)), "p05": float(np.percentile(gaps, 5)),
            "p95": float(np.percentile(gaps, 95)), "max": float(gaps.max())}


def _load_manifest(manifest):
    if manifest is None or isinstance(manifest, dict):
        return manifest
    with open(manifest, encoding="utf-8") as fh:
        return json.load(fh)


def analyse(video_path, roi, bars=None, out_dir=None, manifest=None, threshold="auto",
            invert=False, offset_s=None):
    """Analyse one recording. Returns the summary dict (also written to summary.json).

    manifest: dict or path to the test-signal manifest. Plots are produced only when given.
    offset_s: manual offset (t_signal = t_video - offset_s). When given, the audio is not read.
    Without offset_s, the audio is correlated with the sync chirps; if it is missing or silent,
    the offset is 0.0 and alignment is "none".
    Raises ValueError when bars is given and a different number of bar runs is detected.
    """
    video_path = Path(video_path)
    roi = tuple(int(v) for v in roi)
    out_dir = Path(out_dir) if out_dir else video_path.with_name(video_path.stem + "_analysis")
    out_dir.mkdir(parents=True, exist_ok=True)
    manifest_given = manifest is not None
    manifest = _load_manifest(manifest)
    samples, built_manifest = gen.build_signal()
    manifest = manifest or built_manifest
    warnings = []

    if offset_s is not None:
        alignment = "manual"
        al = fixed_offset(float(offset_s))
    else:
        audio, reason = _usable_audio(video_path)
        if audio is None:
            _warn(f"{reason}; alignment skipped and offset set to 0.0. "
                  "Supply --offset-s to align the bars with the test signal.", warnings)
            alignment = "none"
            al = fixed_offset(0.0)
        else:
            alignment = "audio"
            al = align(audio, samples, manifest, warnings)
    to_signal, mapping = make_mapper(al)

    sc = scan(video_path, roi)
    thr, union = choose_threshold(sc, threshold, invert)
    runs = find_bar_runs(union)
    if bars is not None and len(runs) != bars:
        raise ValueError(f"--bars {bars} requested but {len(runs)} bar runs were detected "
                         f"(x ranges in ROI: {runs})")
    if not runs:
        raise ValueError(f"no bars detected in ROI {roi} (threshold {thr})")

    n = sc["frame_count"]
    t_video = sc["ts"]
    t_signal = np.array([to_signal(t) for t in t_video])
    tops, bottoms, heights = measure(video_path, roi, runs, thr, invert, n)
    n = heights.shape[0]
    frame_interval = _frame_interval_ms(t_video[:n])

    out_dir.mkdir(parents=True, exist_ok=True)
    write_csv(out_dir / "bars.csv", t_video[:n], t_signal[:n], tops, bottoms, heights)

    if manifest_given:
        write_plots(out_dir / "plots", samples, manifest, t_signal[:n], heights)

    x0, y0, _, _ = roi
    summary = {
        "video": str(video_path),
        "sample_rate": SR,
        "fps": sc["fps"],
        "frame_count": n,
        "roi": list(roi),
        "threshold": {"mode": threshold if threshold == "auto" else "fixed",
                      "value": thr, "invert": bool(invert),
                      "projection": "temporal min" if invert else "temporal max"},
        "bars_detected": len(runs),
        "bar_x_ranges": [[x0 + a, x0 + b] for a, b in runs],
        "alignment": alignment,
        "offset_s": al["offset_start_s"],
        "frame_interval_ms": frame_interval,
        "offsets": {
            "start_s": al["offset_start_s"], "start_peak": al["start_peak"],
            "end_s": al["offset_end_s"], "end_peak": al["end_peak"],
            "drift_s": al["drift_s"], "mapping": mapping,
        },
        "timestamp_source": sc["timestamp_source"],
        "warnings": warnings,
        "out_dir": str(out_dir),
        "plots": bool(manifest_given),
    }
    with open(out_dir / "summary.json", "w", encoding="utf-8") as fh:
        json.dump(summary, fh, indent=2, ensure_ascii=False)
        fh.write("\n")
    return summary


# ---------------------------------------------------------------- helper modes

def dump_frame(video, t_s, out_png):
    cap = _open(video)
    fps = cap.get(cv2.CAP_PROP_FPS)
    cap.set(cv2.CAP_PROP_POS_FRAMES, int(round(t_s * fps)))
    ok, frame = cap.read()
    cap.release()
    if not ok:
        raise RuntimeError(f"could not read a frame at t={t_s}s")
    cv2.imwrite(str(out_png), frame)


def dump_activity(video, out_png):
    """Per-pixel temporal standard deviation over frames sampled every 0.5 s (Welford)."""
    cap = _open(video)
    step = max(1, int(round(cap.get(cv2.CAP_PROP_FPS) * 0.5)))
    count, mean, m2 = 0, None, None
    idx = 0
    while True:
        ok, frame = cap.read()
        if not ok:
            break
        if idx % step == 0:
            g = cv2.cvtColor(frame, cv2.COLOR_BGR2GRAY).astype(np.float64)
            count += 1
            if mean is None:
                mean, m2 = g.copy(), np.zeros_like(g)
            else:
                delta = g - mean
                mean += delta / count
                m2 += delta * (g - mean)
        idx += 1
    cap.release()
    if mean is None:
        raise RuntimeError("no frames decoded")
    std = np.sqrt(m2 / max(count, 1))
    peak = std.max()
    img = (std / peak * 255.0 if peak > 0 else std).astype(np.uint8)
    cv2.imwrite(str(out_png), img)


def main():
    parser = argparse.ArgumentParser(description="Measure bar heights in a screen recording.")
    parser.add_argument("video", type=Path)
    parser.add_argument("--roi", help="x,y,w,h of the bar area in full-frame pixels")
    parser.add_argument("--bars", type=int, default=None)
    parser.add_argument("--out-dir", type=Path, default=None)
    parser.add_argument("--manifest", type=Path, default=None)
    parser.add_argument("--threshold", default="auto")
    parser.add_argument("--invert", action="store_true")
    parser.add_argument("--offset-s", type=float, default=None, metavar="S",
                        help="manual offset in seconds (t_signal = t_video - S); skips audio alignment")
    parser.add_argument("--dump-frame", type=float, default=None, metavar="T")
    parser.add_argument("--dump-activity", type=Path, default=None, metavar="PNG")
    parser.add_argument("--out", type=Path, default=None, help="PNG path for --dump-frame")
    args = parser.parse_args()

    if args.dump_frame is not None:
        if args.out is None:
            parser.error("--dump-frame needs --out <png>")
        dump_frame(args.video, args.dump_frame, args.out)
        print(f"wrote {args.out}")
        return
    if args.dump_activity is not None:
        dump_activity(args.video, args.dump_activity)
        print(f"wrote {args.dump_activity}")
        return
    if args.roi is None:
        parser.error("--roi x,y,w,h is required")
    roi = [int(v) for v in args.roi.split(",")]
    if len(roi) != 4:
        parser.error("--roi must be x,y,w,h")
    try:
        summary = analyse(args.video, roi, bars=args.bars, out_dir=args.out_dir,
                          manifest=args.manifest, threshold=args.threshold, invert=args.invert,
                          offset_s=args.offset_s)
    except ValueError as exc:
        print(f"error: {exc}", file=sys.stderr)
        sys.exit(2)
    print(json.dumps({k: summary[k] for k in ("frame_count", "bars_detected", "alignment",
                                              "offset_s", "offsets", "frame_interval_ms",
                                              "timestamp_source", "out_dir")},
                     indent=2, ensure_ascii=False))


if __name__ == "__main__":
    main()
