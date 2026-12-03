#!/usr/bin/env python3
"""Stage 1: fit the steady-state (spectral / level) part of the waveform model.

Targets: steady medians of tone_sweep (28), level_steps (17), band_noise (9)
= 54 segments x 6 bars = 324 measured values. Model value for a segment is the
per-bar median of the target heights of snapshots every 10 ms over
[start+0.35, end-0.05].

Each of the 72 discrete combinations (fs_a x n_fft x window x combine) is fitted
with continuous dB parameters (db_lo, db_hi, gamma) and bin-quantised band edges.
Band membership only depends on which FFT bin index each edge falls on, so the
edges are searched over bin indices (edge j = L_j means bin L_j is the first bin
of band j; reported as the midpoint (L_j - 0.5) * df between bins L_j-1 and L_j).

Run:  python3 fit_spectral.py
"""
import json
import math
import sys
import time
from pathlib import Path

import numpy as np
from scipy import optimize

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import measured as m  # noqa: E402
import wave_model as wm  # noqa: E402
from wave_model import ModelParams  # noqa: E402

SEED = 20261115
FS_LIST = (48000, 24000, 22050)
NFFT_LIST = (256, 512, 1024, 2048)
WIN_LIST = ("hann", "rect")
COMB_LIST = ("sum_mag", "sqrt_sum_pow", "max_mag")
E0 = np.array([0.0, 95.0, 185.0, 560.0, 1400.0, 4500.0, 11000.0])
DB0 = (-60.0, -15.0, 1.3)
DB_BOUNDS = [(-90.0, -30.0), (-30.0, 6.0), (0.5, 3.0)]
GAIN_BOUNDS = [(-12.0, 12.0)] * 6
EDGE_RATIO = 1.6
H_MIN, H_MAX = 4.0, 64.0
LEAD_S, TAIL_S, STEP_S = 0.35, 0.05, 0.01
N_STARTS = 8
ROUNDS = 6
TOP_GAIN = 5
OUT_DIR = HERE.parent / "out" / "fit"
GROUPS = ("tone_sweep", "level_steps", "band_noise")


def fit_segments():
    segs = []
    for g in GROUPS:
        segs.extend(m.segments_in_group(g))
    return segs


def snap_times(seg):
    t0 = seg["start_s"] + LEAD_S
    t1 = seg["end_s"] - TAIL_S
    cnt = int(math.floor((t1 - t0) / STEP_S + 1e-9)) + 1
    return t0 + STEP_S * np.arange(cnt)


def snapshot_plan(segs, fs):
    """Global snapshot indices at fs, and per-count groups of segment rows."""
    times = [snap_times(s) for s in segs]
    offs = np.cumsum([0] + [len(t) for t in times])
    idx = np.rint(np.concatenate(times) * fs).astype(np.int64)
    by_count = {}
    for i, t in enumerate(times):
        by_count.setdefault(len(t), []).append(i)
    groups = {}
    for c, ids in by_count.items():
        mat = np.array([offs[i] + np.arange(c) for i in ids], dtype=np.int64)
        groups[c] = (np.array(ids, dtype=np.int64), mat)
    return idx, groups


class ComboFitter:
    """Holds one (fs, n_fft, window) magnitude set and one combine rule."""

    def __init__(self, fs, n_fft, mag, combine, groups, meas):
        self.fs = fs
        self.n = n_fft
        self.comb = combine
        self.mag = mag
        self.nb = mag.shape[1]
        self.df = fs / n_fft
        self.groups = groups
        self.meas = meas
        self.nseg = meas.shape[0]
        if combine == "sum_mag":
            self.cs = self._cumsum(mag)
        elif combine == "sqrt_sum_pow":
            self.cs = self._cumsum(mag * mag)
        else:
            self.cs = None
        freqs = np.arange(self.nb) * self.df
        self.Lmin = np.zeros(7, dtype=np.int64)
        self.Lmax = np.zeros(7, dtype=np.int64)
        for j in range(1, 7):
            lo = E0[j] / EDGE_RATIO
            hi = E0[j] * EDGE_RATIO
            self.Lmin[j] = int(math.ceil(lo / self.df - 1e-12))
            self.Lmax[j] = min(int(math.ceil(hi / self.df - 1e-12)), self.nb)
        self.Lmin[1:] = np.maximum(self.Lmin[1:], 1)
        self.Lmin[1:] = np.minimum(self.Lmin[1:], self.Lmax[1:])
        self.freqs = freqs
        self.dB0 = None
        self.L = None

    @staticmethod
    def _cumsum(a):
        return np.concatenate([np.zeros((a.shape[0], 1)), np.cumsum(a, axis=1)], axis=1)

    def initial_L(self):
        L = np.zeros(7, dtype=np.int64)
        for j in range(1, 7):
            L[j] = int(math.ceil(E0[j] / self.df - 1e-12))
            L[j] = min(max(L[j], self.Lmin[j]), self.Lmax[j])
        for j in range(2, 7):
            L[j] = max(L[j], L[j - 1])
        return L

    def random_L(self, rng):
        L = np.zeros(7, dtype=np.int64)
        for j in range(1, 7):
            L[j] = int(rng.integers(self.Lmin[j], self.Lmax[j] + 1))
        L[1:] = np.sort(L[1:])
        for j in range(1, 7):
            L[j] = min(max(L[j], self.Lmin[j]), self.Lmax[j])
        for j in range(2, 7):
            L[j] = max(L[j], L[j - 1])
        return L

    def _db_col(self, i, lo, hi):
        if self.comb == "max_mag":
            v = self.mag[:, lo:hi].max(axis=1) if hi > lo else np.zeros(self.mag.shape[0])
        else:
            d = self.cs[:, hi] - self.cs[:, lo]
            v = np.sqrt(np.maximum(d, 0.0)) if self.comb == "sqrt_sum_pow" else d
        return 20.0 * np.log10(np.maximum(v, 1e-12))

    def set_L(self, L):
        self.L = np.asarray(L, dtype=np.int64).copy()
        self.dB0 = np.stack([self._db_col(i, self.L[i], self.L[i + 1]) for i in range(6)], axis=1)

    def _medians(self, H):
        out = np.empty((self.nseg, 6))
        for _, (ids, mat) in self.groups.items():
            out[ids] = np.median(H[mat], axis=1)
        return out

    def predict(self, p, gains, dB=None):
        dB = self.dB0 if dB is None else dB
        db_lo, db_hi, gamma = p
        x = np.clip((dB + gains - db_lo) / (db_hi - db_lo), 0.0, 1.0)
        H = H_MIN + (H_MAX - H_MIN) * x ** gamma
        return self._medians(H)

    def loss(self, p, gains, dB=None):
        if p[1] - p[0] < 0.5:
            return 1e3
        err = self.predict(p, gains, dB) - self.meas
        return float(np.sqrt(np.mean(err * err)))

    def sweep(self, L, p, gains):
        L = L.copy()
        for j in range(1, 7):
            lo_b = max(int(self.Lmin[j]), int(L[j - 1]))
            hi_b = min(int(self.Lmax[j]), int(L[j + 1]) if j < 6 else self.nb)
            if hi_b < lo_b:
                continue
            best_v, best_c = None, int(L[j])
            for cand in range(lo_b, hi_b + 1):
                L2 = L.copy()
                L2[j] = cand
                dB = self.dB0.copy()
                if j - 1 >= 0:
                    dB[:, j - 1] = self._db_col(j - 1, L2[j - 1], L2[j])
                if j <= 5:
                    dB[:, j] = self._db_col(j, L2[j], L2[j + 1])
                v = self.loss(p, gains, dB)
                if best_v is None or v < best_v - 1e-12:
                    best_v, best_c = v, cand
            L[j] = best_c
        return L

    def nm(self, p, gains, active, maxfev=250):
        x0 = np.concatenate([np.asarray(p, float), gains]) if active else np.asarray(p, float)
        bounds = DB_BOUNDS + (GAIN_BOUNDS if active else [])

        def f(x):
            g = x[3:] if active else np.zeros(6)
            return self.loss(x[:3], g)

        res = optimize.minimize(f, x0, method="Nelder-Mead", bounds=bounds,
                                options={"maxfev": maxfev, "xatol": 1e-4, "fatol": 1e-7,
                                         "adaptive": True})
        x = res.x
        return x[:3], (x[3:] if active else np.zeros(6))

    def descend(self, L, p, gains, active, rounds=ROUNDS):
        L = np.asarray(L, dtype=np.int64).copy()
        self.set_L(L)
        p = np.asarray(p, float)
        gains = np.asarray(gains, float)
        for _ in range(rounds):
            p, gains = self.nm(p, gains, active)
            L_new = self.sweep(L, p, gains)
            changed = not np.array_equal(L_new, L)
            L = L_new
            self.set_L(L)
            if not changed:
                break
        p, gains = self.nm(p, gains, active)
        return L, p, gains, self.loss(p, gains)

    def multistart(self, rng, n_starts=N_STARTS):
        best = None
        for s in range(n_starts):
            if s == 0:
                L0 = self.initial_L()
                p0 = DB0
            else:
                L0 = self.random_L(rng)
                p0 = (rng.uniform(-90, -30), rng.uniform(-30, 6), rng.uniform(0.5, 3))
                p0 = (p0[0], max(p0[1], p0[0] + 5.0), p0[2])
            L, p, g, rms = self.descend(L0, p0, np.zeros(6), active=False)
            if best is None or rms < best["rms"] - 1e-12:
                best = {"L": L, "p": p, "gains": g, "rms": rms}
        return best

    def edges_hz(self, L):
        return [0.0] + [float((int(L[j]) - 0.5) * self.df) for j in range(1, 7)]


def build_fitter(fs, n_fft, win, comb, left, segs, meas):
    params = ModelParams(fs_a=fs, n_fft=n_fft, window=win)
    y = wm.decimate_left(left, fs)
    idx, groups = snapshot_plan(segs, fs)
    mag = wm.frame_magnitudes(y, idx, params)
    return ComboFitter(fs, n_fft, mag, comb, groups, meas)


def cell_table(fitter, p, gains, segs, meas):
    pred = fitter.predict(p, gains)
    return pred, pred - meas


def main():
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    left = m.signal_48k_stereo()[:, 0].copy()
    segs = fit_segments()
    meas = np.array([m.steady_median(s) for s in segs])
    assert meas.shape == (54, 6), meas.shape
    t_start = time.time()
    rows = []
    combo_index = 0
    for fs in FS_LIST:
        for n_fft in NFFT_LIST:
            for win in WIN_LIST:
                params = ModelParams(fs_a=fs, n_fft=n_fft, window=win)
                y = wm.decimate_left(left, fs)
                idx, groups = snapshot_plan(segs, fs)
                mag = wm.frame_magnitudes(y, idx, params)
                for comb in COMB_LIST:
                    combo_index += 1
                    t0 = time.time()
                    fitter = ComboFitter(fs, n_fft, mag, comb, groups, meas)
                    rng = np.random.default_rng(SEED + combo_index)
                    best = fitter.multistart(rng)
                    fitter.set_L(best["L"])
                    err = fitter.predict(best["p"], np.zeros(6)) - meas
                    row = {
                        "fs_a": fs, "n_fft": n_fft, "window": win, "combine": comb,
                        "edges_hz": fitter.edges_hz(best["L"]),
                        "edge_bins": [int(v) for v in best["L"]],
                        "db_lo": float(best["p"][0]), "db_hi": float(best["p"][1]),
                        "gamma": float(best["p"][2]),
                        "band_gain_db": [0.0] * 6,
                        "rms_px": float(np.sqrt(np.mean(err ** 2))),
                        "max_abs_px": float(np.max(np.abs(err))),
                        "seed": SEED + combo_index,
                        "seconds": round(time.time() - t0, 2),
                    }
                    rows.append(row)
                    print(f"[{combo_index:2d}/72] fs={fs} n={n_fft} {win:4s} {comb:13s} "
                          f"rms={row['rms_px']:6.2f} max={row['max_abs_px']:6.2f} "
                          f"({row['seconds']} s)", flush=True)
    rows.sort(key=lambda r: r["rms_px"])
    print(f"stage 1 no-gain total {time.time() - t_start:.1f} s", flush=True)

    gain_rows = []
    for k, r in enumerate(rows[:TOP_GAIN]):
        t0 = time.time()
        fitter = build_fitter(r["fs_a"], r["n_fft"], r["window"], r["combine"], left, segs, meas)
        L = np.array(r["edge_bins"], dtype=np.int64)
        base_p = (r["db_lo"], r["db_hi"], r["gamma"])
        rng = np.random.default_rng(SEED + 1000 + k)
        cands = []
        Lb, pb, gb, rb = fitter.descend(L, base_p, np.zeros(6), active=True)
        cands.append((rb, Lb, pb, gb))
        for _ in range(2):
            p0 = (rng.uniform(-90, -30), rng.uniform(-30, 6), rng.uniform(0.5, 3))
            p0 = (p0[0], max(p0[1], p0[0] + 5.0), p0[2])
            g0 = rng.uniform(-6, 6, size=6)
            Lr, pr, gr, rr = fitter.descend(L, p0, g0, active=True)
            cands.append((rr, Lr, pr, gr))
        rg, Lg, pg, gg = min(cands, key=lambda c: c[0])
        gain_rows.append({
            "fs_a": r["fs_a"], "n_fft": r["n_fft"], "window": r["window"],
            "combine": r["combine"],
            "edges_hz": fitter.edges_hz(Lg), "edge_bins": [int(v) for v in Lg],
            "db_lo": float(pg[0]), "db_hi": float(pg[1]), "gamma": float(pg[2]),
            "band_gain_db": [float(v) for v in gg],
            "rms_px": float(rg),
            "max_abs_px": float(np.max(np.abs(fitter.predict(pg, gg) - meas))),
            "no_gain_rms_px": r["rms_px"],
            "seconds": round(time.time() - t0, 2),
        })
        print(f"gain variant {k + 1}/{TOP_GAIN}: {r['combine']} n={r['n_fft']} fs={r['fs_a']} "
              f"{r['window']} rms {r['rms_px']:.2f} -> {rg:.2f} ({gain_rows[-1]['seconds']} s)",
              flush=True)

    best = rows[0]
    fitter = build_fitter(best["fs_a"], best["n_fft"], best["window"], best["combine"],
                          left, segs, meas)
    L_best = np.array(best["edge_bins"], dtype=np.int64)
    fitter.set_L(L_best)
    pred = fitter.predict((best["db_lo"], best["db_hi"], best["gamma"]), np.zeros(6))
    err = pred - meas
    cells = []
    for i, s in enumerate(segs):
        for b in range(6):
            cells.append({"segment": s["name"], "bar": b, "measured": float(meas[i, b]),
                          "model": float(pred[i, b]), "abs_err": float(abs(err[i, b]))})
    worst = sorted(cells, key=lambda c: -c["abs_err"])[:10]

    out = {
        "seed": SEED,
        "targets": {"groups": list(GROUPS), "segments": len(segs), "values": 324,
                    "steady_window": {"lead_s": LEAD_S, "tail_s": TAIL_S},
                    "snapshot_step_s": STEP_S},
        "optimiser": {"multistart": N_STARTS, "rounds": ROUNDS,
                      "edges": "bin-quantised coordinate descent",
                      "dB": "Nelder-Mead (bounded)"},
        "combos": rows,
        "band_gain_variants": gain_rows,
        "best_no_gain_cells": cells,
        "best_no_gain_worst10": worst,
    }
    (OUT_DIR / "spectral_results.json").write_text(json.dumps(out, indent=2, ensure_ascii=False) + "\n",
                                                   encoding="utf-8")
    write_markdown(out, segs, meas, pred)
    print("top 10 (no band gains):")
    for r in rows[:10]:
        print(f"  fs={r['fs_a']} n={r['n_fft']} {r['window']} {r['combine']} "
              f"edges={[round(e, 1) for e in r['edges_hz']]} db=({r['db_lo']:.1f},{r['db_hi']:.1f}) "
              f"gamma={r['gamma']:.2f} rms={r['rms_px']:.2f} max={r['max_abs_px']:.2f}")
    print(f"total {time.time() - t_start:.1f} s")


def _fmt_edges(e):
    return "[" + ", ".join(f"{v:.0f}" for v in e) + "]"


def write_markdown(out, segs, meas, pred):
    rows = out["combos"]
    lines = ["# Stage 1: 定常状態（スペクトル・レベル）フィット結果", "",
             f"- 対象: tone_sweep 28 + level_steps 17 + band_noise 9 = 54 segments x 6 bars = 324 値",
             f"- 乱数シード: {out['seed']}（組合せ i は seed + i）",
             "- エッジはビン境界に量子化（ビン番号 L の境界は (L-0.5)*df Hz と表記）",
             "- RMS / max は px。band_gain なしの組合せ（72 通り）", "",
             "## 上位 10（band_gain なし）", "",
             "| rank | fs_a | n_fft | window | combine | edges_hz | db_lo | db_hi | gamma | RMS px | max abs px |",
             "|---|---|---|---|---|---|---|---|---|---|---|"]
    for k, r in enumerate(rows[:10], 1):
        lines.append(f"| {k} | {r['fs_a']} | {r['n_fft']} | {r['window']} | {r['combine']} | "
                     f"{_fmt_edges(r['edges_hz'])} | {r['db_lo']:.2f} | {r['db_hi']:.2f} | "
                     f"{r['gamma']:.3f} | {r['rms_px']:.3f} | {r['max_abs_px']:.2f} |")
    lines += ["", "## 全 72 組合せ（RMS 昇順）", "",
              "| rank | fs_a | n_fft | window | combine | edges_hz | db_lo | db_hi | gamma | RMS px | max abs px |",
              "|---|---|---|---|---|---|---|---|---|---|---|"]
    for k, r in enumerate(rows, 1):
        lines.append(f"| {k} | {r['fs_a']} | {r['n_fft']} | {r['window']} | {r['combine']} | "
                     f"{_fmt_edges(r['edges_hz'])} | {r['db_lo']:.2f} | {r['db_hi']:.2f} | "
                     f"{r['gamma']:.3f} | {r['rms_px']:.3f} | {r['max_abs_px']:.2f} |")
    lines += ["", "## 要因別の最良（band_gain なし）", ""]
    for key in ("combine", "n_fft", "fs_a", "window"):
        lines.append(f"### {key}")
        lines.append("")
        lines.append("| 値 | 最良 RMS px | 最良組合せの edges_hz |")
        lines.append("|---|---|---|")
        seen = {}
        for r in rows:
            if r[key] not in seen:
                seen[r[key]] = r
        for v, r in seen.items():
            lines.append(f"| {v} | {r['rms_px']:.3f} | {_fmt_edges(r['edges_hz'])} (fs={r['fs_a']}, n={r['n_fft']}, {r['window']}, {r['combine']}) |")
        lines.append("")
    lines += ["## band_gain 付き（上位 5、別扱い：過学習の危険あり）", "",
              "| fs_a | n_fft | window | combine | edges_hz | db_lo | db_hi | gamma | band_gain_db | RMS px (gain なし → あり) | max abs px |",
              "|---|---|---|---|---|---|---|---|---|---|---|"]
    for r in out["band_gain_variants"]:
        gains = ", ".join(f"{g:.2f}" for g in r["band_gain_db"])
        lines.append(f"| {r['fs_a']} | {r['n_fft']} | {r['window']} | {r['combine']} | "
                     f"{_fmt_edges(r['edges_hz'])} | {r['db_lo']:.2f} | {r['db_hi']:.2f} | "
                     f"{r['gamma']:.3f} | [{gains}] | {r['no_gain_rms_px']:.3f} → {r['rms_px']:.3f} | "
                     f"{r['max_abs_px']:.2f} |")
    best = rows[0]
    lines += ["", "## 最良組合せ（band_gain なし）の 54 segment 全件 測定/モデル（px）", "",
              f"組合せ: fs_a={best['fs_a']}, n_fft={best['n_fft']}, {best['window']}, {best['combine']}, "
              f"edges={_fmt_edges(best['edges_hz'])}, db_lo={best['db_lo']:.2f}, db_hi={best['db_hi']:.2f}, "
              f"gamma={best['gamma']:.3f}", "",
              "| segment | " + " | ".join(f"bar{b}" for b in range(6)) + " |",
              "|---|" + "---|" * 6]
    for i, s in enumerate(segs):
        cellsv = [f"{meas[i, b]:.1f} / {pred[i, b]:.1f}" for b in range(6)]
        lines.append(f"| {s['name']} | " + " | ".join(cellsv) + " |")
    lines += ["", "## 最良組合せの誤差が大きい上位 10 セル", "",
              "| segment | bar | measured | model | abs err |", "|---|---|---|---|---|"]
    for c in out["best_no_gain_worst10"]:
        lines.append(f"| {c['segment']} | {c['bar']} | {c['measured']:.1f} | {c['model']:.2f} | {c['abs_err']:.2f} |")
    (OUT_DIR / "spectral_results.md").write_text("\n".join(lines) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
