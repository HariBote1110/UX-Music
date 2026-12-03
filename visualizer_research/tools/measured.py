#!/usr/bin/env python3
"""Load the measured Dynamic Island bar heights and the test-signal manifest.

    python3 measured.py      # prints steady-state tables per group

Measured heights are in px (4 = resting dot, 64 = observed maximum). An empty
height cell is treated as 4. `t_signal_s` is already on the test-signal timeline.
"""
import csv
import sys
from functools import lru_cache
from pathlib import Path

import numpy as np

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

from gen_test_signal import build_signal  # noqa: E402

CSV_PATH = HERE.parent / "data" / "DynamicIsland_iPhoneAir_iOS27.2.1_bars.csv"
REST_PX = 4.0
N_BARS = 6
TABLE_GROUPS = ["tone_sweep", "level_steps", "band_noise", "agc", "stereo", "determinism"]


@lru_cache(maxsize=None)
def _load_cached():
    ts = []
    rows = []
    with open(CSV_PATH, newline="", encoding="utf-8") as fh:
        for rec in csv.DictReader(fh):
            ts.append(float(rec["t_signal_s"]))
            row = []
            for i in range(N_BARS):
                cell = rec[f"bar{i}_height"].strip()
                row.append(float(cell) if cell else REST_PX)
            rows.append(row)
    ts_arr = np.asarray(ts, dtype=np.float64)
    H = np.asarray(rows, dtype=np.float64)
    ts_arr.setflags(write=False)
    H.setflags(write=False)
    return ts_arr, H


@lru_cache(maxsize=1)
def _manifest_cached():
    _, manifest = build_signal()
    return manifest


def load():
    """Return (ts (n,), H (n,6) heights in px, manifest dict)."""
    ts, H = _load_cached()
    return ts.copy(), H.copy(), _manifest_cached()


@lru_cache(maxsize=1)
def signal_48k_stereo():
    """Return the test signal (n,2) float64 at 48 kHz (cached)."""
    samples, _ = build_signal()
    return samples


def segment(name):
    """Return the manifest segment dict for `name` (KeyError if absent)."""
    for seg in _manifest_cached()["segments"]:
        if seg["name"] == name:
            return seg
    raise KeyError(name)


def segments_in_group(group):
    return [s for s in _manifest_cached()["segments"] if s["group"] == group]


def steady_median(segment_name, lead_s=0.35, tail_s=0.05):
    """Median height per bar over [start+lead, end-tail] of the named segment."""
    seg = segment_name if isinstance(segment_name, dict) else segment(segment_name)
    ts, H = _load_cached()
    lo = seg["start_s"] + lead_s
    hi = seg["end_s"] - tail_s
    sel = (ts >= lo) & (ts <= hi)
    if not np.any(sel):
        raise ValueError(f"no samples in steady window of {seg['name']}")
    return np.median(H[sel], axis=0)


def steady_table(group):
    """List of (segment name, steady median (6,)) for every segment in `group`."""
    return [(s["name"], steady_median(s)) for s in segments_in_group(group)]


def _format_table(group):
    lines = [f"[{group}]", f"{'segment':<22}" + "".join(f"{'bar' + str(i):>6}" for i in range(N_BARS))]
    for name, med in steady_table(group):
        lines.append(f"{name:<22}" + "".join(f"{v:>6.1f}" for v in med))
    return "\n".join(lines)


def main():
    for group in TABLE_GROUPS:
        print(_format_table(group))
        print()


if __name__ == "__main__":
    main()
