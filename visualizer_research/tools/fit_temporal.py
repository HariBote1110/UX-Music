#!/usr/bin/env python3
"""Stage 2: fit the temporal behaviour (tick rate, phase, animation) with the
spectral parameters fixed to a Stage-1 combination.

Grid: tick_s in {1/30, 0.05, 1/15, 1/12, 0.1, 0.125, 0.15, 0.2} x
      anim_s in {tick_s, 0.05, 0.1, 0.15} (deduplicated). For each grid point the
model is run over 200 phases uniformly spread over [0, tick_s).

Every model output is evaluated at the measured capture timestamps t_signal_s
(same sampling as the measurement) and rounded to integer px before thresholds
and statistics. Measured statistics are computed with the same functions on the CSV.

Run:  python3 fit_temporal.py [--combo-rank K]
"""
import argparse
import json
import sys
import time
from pathlib import Path

import numpy as np

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import measured as m  # noqa: E402
from wave_model import ModelParams, simulate  # noqa: E402

SEED = 20261115
TICKS = (1.0 / 30.0, 0.05, 1.0 / 15.0, 1.0 / 12.0, 0.1, 0.125, 0.15, 0.2)
ANIM_EXTRA = (0.05, 0.1, 0.15)
N_PHASE = 200
N_NOISE_PHASE = 20
THR = 5.0
FLOOR = 1e-3
BURSTS = ["burst_sine_10ms", "burst_sine_30ms", "burst_sine_100ms",
          "burst_pink_10ms", "burst_pink_30ms", "burst_pink_100ms"]
CLICKS = ["click_0", "click_1", "click_2"]
KICKS = [f"kick_b_{i}" for i in range(8)]
NOISE = ["steady_noise_a", "steady_noise_b", "agc_1"]
REACT = "reactivity_1khz"
OUT_DIR = HERE.parent / "out" / "fit"
EPS = 1e-9


def wmask(ts, a, b):
    return (ts >= a - EPS) & (ts <= b + EPS)


def _seg(name):
    return m.segment(name)


# ---- per-output metrics (Y: (n,6) integer-valued px, ts: (n,)) ----

def response(Y, ts, name):
    s = _seg(name)
    mk = wmask(ts, s["start_s"], s["start_s"] + 0.5)
    return bool(np.any(Y[mk] > THR))


def kick_stats(Y, ts, name):
    s = _seg(name)
    mk_peak = wmask(ts, s["start_s"], s["start_s"] + 0.24)
    peak = float(np.max(Y[mk_peak, 0])) if np.any(mk_peak) else float("nan")
    mk_d = wmask(ts, s["start_s"], s["start_s"] + 0.25)
    idx = np.nonzero(mk_d)[0]
    move = idx[(Y[idx, 0] > THR) | (Y[idx, 1] > THR)]
    delay = float(ts[move[0]] - s["start_s"]) if len(move) else float("nan")
    return peak, delay


def steady_height(Y, ts, name, bar=3):
    s = _seg(name)
    mk = wmask(ts, s["start_s"] + 0.35, s["end_s"] - 0.05)
    return float(np.median(Y[mk, bar]))


def reactivity(Y, ts):
    s = _seg(REACT)
    SH = steady_height(Y, ts, REACT, 3)
    y3 = Y[:, 3]
    mk = wmask(ts, s["start_s"], s["end_s"])
    i1 = np.nonzero(mk & (y3 > THR))[0]
    i2 = np.nonzero(mk & (y3 >= 0.95 * SH))[0]
    rise = float(ts[i2[0]] - ts[i1[0]]) if len(i1) and len(i2) else float("nan")
    mk_pre = wmask(ts, s["start_s"], s["end_s"] + 1.0)
    i3 = np.nonzero(mk_pre & (y3 >= 0.95 * SH))[0]
    mk_post = wmask(ts, s["end_s"], s["end_s"] + 1.0)
    i4 = np.nonzero(mk_post & (y3 <= THR))[0]
    fall = float(ts[i4[0]] - ts[i3[-1]]) if len(i3) and len(i4) else float("nan")
    return rise, fall, SH


def noise_stats(Y, ts, name):
    s = _seg(name)
    mk = wmask(ts, s["start_s"] + 0.5, s["end_s"] - 0.1)
    W = Y[mk]
    tt = ts[mk]
    std = np.std(W, axis=0)
    d = np.diff(W[:, 0])
    d = d[d != 0]
    sg = np.sign(d)
    tp = int(np.sum(sg[1:] != sg[:-1])) if len(sg) > 1 else 0
    dur = float(tt[-1] - tt[0]) if len(tt) > 1 else float("nan")
    return float(std[0]), float(std[4]), tp / dur


def probe_outcomes(Y, ts):
    out = {n: response(Y, ts, n) for n in BURSTS + CLICKS}
    return out


def measured_row(H, ts):
    row = {"probe_resp": probe_outcomes(H, ts)}
    kp = [kick_stats(H, ts, k) for k in KICKS]
    row["kick_peak"] = [p for p, _ in kp]
    row["kick_delay"] = [d for _, d in kp]
    r, f, sh = reactivity(H, ts)
    row["rise_s"], row["fall_s"], row["steady_bar3"] = r, f, sh
    row["noise"] = {n: noise_stats(H, ts, n) for n in NOISE}
    return row


def _clip_p(p):
    return float(min(max(p, FLOOR), 1.0 - FLOOR))


def _summ(arr):
    a = np.asarray(arr, dtype=np.float64)
    a = a[np.isfinite(a)]
    if a.size == 0:
        return {"min": None, "med": None, "max": None, "n": 0}
    return {"min": float(a.min()), "med": float(np.median(a)), "max": float(a.max()), "n": int(a.size)}


def run_grid_point(left, ts, base, tick, anim, phases, noise_idx):
    probe_hits = {n: [] for n in BURSTS + CLICKS}
    peaks = []
    delays = []
    rises = []
    falls = []
    noise_vals = {n: [] for n in NOISE}
    for pi, ph in enumerate(phases):
        p = ModelParams(**{**base, "tick_s": float(tick), "anim_s": float(anim), "phase_s": float(ph)})
        Y = np.round(simulate(left, p, ts))
        for n in BURSTS + CLICKS:
            probe_hits[n].append(response(Y, ts, n))
        kp = [kick_stats(Y, ts, k) for k in KICKS]
        peaks.append([x for x, _ in kp])
        delays.append([d for _, d in kp])
        r, f, _ = reactivity(Y, ts)
        rises.append(r)
        falls.append(f)
        if pi in noise_idx:
            for n in NOISE:
                noise_vals[n].append(noise_stats(Y, ts, n))
    probe_p = {n: float(np.mean(v)) for n, v in probe_hits.items()}
    return probe_hits, probe_p, np.array(peaks), np.array(delays), np.array(rises), np.array(falls), noise_vals


def log_likelihood(probe_p, obs):
    ll = 0.0
    for n in BURSTS:
        p_resp = _clip_p(probe_p[n])
        ll += np.log(p_resp if obs[n] else 1.0 - p_resp)
    p = _clip_p(probe_p["click_0"])
    k = sum(1 for c in CLICKS if obs[c])
    ll += k * np.log(p) + (len(CLICKS) - k) * np.log(1.0 - p)
    return float(ll)


def fmt(x, nd=1):
    return "—" if x is None or (isinstance(x, float) and not np.isfinite(x)) else f"{x:.{nd}f}"


def rng_str(s, nd=0):
    if s["n"] == 0:
        return "—"
    return f"{s['min']:.{nd}f} / {s['med']:.{nd}f} / {s['max']:.{nd}f}"


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--combo-rank", type=int, default=0)
    args = ap.parse_args()
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    spec = json.loads((OUT_DIR / "spectral_results.json").read_text(encoding="utf-8"))
    rec = spec["combos"][args.combo_rank]
    base = dict(fs_a=rec["fs_a"], n_fft=rec["n_fft"], window=rec["window"], combine=rec["combine"],
                edges_hz=tuple(rec["edges_hz"]), db_lo=rec["db_lo"], db_hi=rec["db_hi"],
                gamma=rec["gamma"], band_gain_db=tuple(rec["band_gain_db"]))
    left = m.signal_48k_stereo()[:, 0].copy()
    ts, H, _ = m.load()
    t0 = time.time()

    meas = measured_row(H, ts)
    obs = meas["probe_resp"]
    print("measured outcomes:", {k: int(v) for k, v in obs.items()}, flush=True)

    anims_all = []
    for tk in TICKS:
        cand = [tk] + list(ANIM_EXTRA)
        seen = []
        for a in cand:
            if all(abs(a - s) > 1e-9 for s in seen):
                seen.append(a)
        anims_all.append((tk, seen))
    phase_frac = np.arange(N_PHASE) / N_PHASE
    noise_idx = set(np.linspace(0, N_PHASE - 1, N_NOISE_PHASE).astype(int).tolist())

    rows = []
    for tk, anims in anims_all:
        for an in anims:
            t1 = time.time()
            phases = phase_frac * tk
            probe_hits, probe_p, peaks, delays, rises, falls, noise_vals = run_grid_point(
                left, ts, base, tk, an, phases, noise_idx)
            ll = log_likelihood(probe_p, obs)
            row = {
                "tick_s": float(tk), "anim_s": float(an),
                "loglik": ll,
                "probe_p_resp": probe_p,
                "kick_peak": _summ(peaks),
                "kick_delay": _summ(delays),
                "delay_nan_frac": float(np.mean(~np.isfinite(delays))),
                "rise_s": _summ(rises), "fall_s": _summ(falls),
                "rise_nan_frac": float(np.mean(~np.isfinite(rises))),
                "fall_nan_frac": float(np.mean(~np.isfinite(falls))),
                "noise": {n: {
                    "std_bar0": float(np.mean([v[0] for v in noise_vals[n]])),
                    "std_bar4": float(np.mean([v[1] for v in noise_vals[n]])),
                    "tp_per_s_bar0": float(np.mean([v[2] for v in noise_vals[n]])),
                } for n in NOISE},
                "seconds": round(time.time() - t1, 2),
            }
            rows.append(row)
            print(f"tick={tk:.4f} anim={an:.3f} LL={ll:9.3f} ({row['seconds']} s)", flush=True)

    best = max(rows, key=lambda r: r["loglik"])
    out = {
        "seed": SEED,
        "spectral_source": {"combo_rank": args.combo_rank, "params": rec},
        "phases_per_point": N_PHASE,
        "noise_phases": N_NOISE_PHASE,
        "threshold_px": THR,
        "probe_floor": FLOOR,
        "loglik_note": "Bernoulli terms only (no binomial coefficient); probabilities floored at 1e-3",
        "measured": {
            "probe_outcomes": meas["probe_resp"],
            "kick_peak": meas["kick_peak"],
            "kick_delay": meas["kick_delay"],
            "rise_s": meas["rise_s"], "fall_s": meas["fall_s"],
            "steady_bar3": meas["steady_bar3"],
            "noise": {n: {"std_bar0": v[0], "std_bar4": v[1], "tp_per_s_bar0": v[2]}
                      for n, v in meas["noise"].items()},
        },
        "grid": rows,
        "best_by_loglik": {"tick_s": best["tick_s"], "anim_s": best["anim_s"], "loglik": best["loglik"]},
        "seconds_total": round(time.time() - t0, 1),
    }
    (OUT_DIR / "temporal_results.json").write_text(json.dumps(out, indent=2, ensure_ascii=False) + "\n",
                                                   encoding="utf-8")
    write_markdown(out)
    print_table(out)
    print(f"total {time.time() - t0:.1f} s")


def _tp(v):
    return f"{v:.1f}"


def write_markdown(out):
    meas = out["measured"]
    mo = meas["probe_outcomes"]
    lines = ["# Stage 2: 時間挙動フィット結果", "",
             f"- Stage 1 の組合せ rank {out['spectral_source']['combo_rank']}: "
             f"fs_a={out['spectral_source']['params']['fs_a']}, n_fft={out['spectral_source']['params']['n_fft']}, "
             f"{out['spectral_source']['params']['window']}, {out['spectral_source']['params']['combine']}",
             f"- 位相は各格子点で 200 点（[0, tick) 一様）、ノイズ統計は 20 位相の平均",
             "- モデル出力は測定時刻 t_signal_s で評価し、整数 px に丸めてから判定・統計",
             "- 対数尤度: 試行の Bernoulli 項のみ（二項係数は省略）。確率は 1e-3 で床",
             f"- 乱数シード: {out['seed']}（本段は確率的要素なし、位相は決定的）",
             "", "## 測定値（CSV から同じ関数で算出）", "",
             "- 探針の応答（5 px 超を 0.5 s 以内）: " + ", ".join(f"{k}={'応答' if v else '無応答'}" for k, v in mo.items()),
             f"- キック bar0 ピーク（8 個）: min/med/max = {rng_str({'min': min(meas['kick_peak']), 'med': float(np.median(meas['kick_peak'])), 'max': max(meas['kick_peak']), 'n': 8})}",
             f"- キック初動遅延 s（8 個）: min/max = {min(meas['kick_delay']):.3f} / {max(meas['kick_delay']):.3f}",
             f"- reactivity bar3: rise={fmt(meas['rise_s'], 3)} s, fall={fmt(meas['fall_s'], 3)} s, 定常={meas['steady_bar3']:.0f} px",
             "- ノイズ（sn_a / sn_b / agc1）: " + "; ".join(
                 f"{n}: std0={v['std_bar0']:.2f}, std4={v['std_bar4']:.2f}, tp/s0={v['tp_per_s_bar0']:.2f}"
                 for n, v in meas["noise"].items()),
             "", "## 格子点ごとの結果", "",
             "| tick_s | anim_s | LL | kick peak bar0 min/med/max | kick 初動遅延 s min..max | rise s med (min..max) | fall s med (min..max) | noise std0 sn_a/sn_b/agc1 | noise std4 sn_a/sn_b/agc1 | tp/s0 sn_a/sn_b/agc1 |",
             "|---|---|---|---|---|---|---|---|---|---|"]
    kpk = meas["kick_peak"]
    kd_m = meas["kick_delay"]
    lines.append(
        "| **実測** | — | — | "
        f"{min(kpk):.0f} / {float(np.median(kpk)):.1f} / {max(kpk):.0f} | "
        f"{min(kd_m):.3f}..{max(kd_m):.3f} | "
        f"{fmt(meas['rise_s'], 3)} (single) | {fmt(meas['fall_s'], 3)} (single) | "
        + "/".join(f"{meas['noise'][n]['std_bar0']:.2f}" for n in NOISE) + " | "
        + "/".join(f"{meas['noise'][n]['std_bar4']:.2f}" for n in NOISE) + " | "
        + "/".join(f"{meas['noise'][n]['tp_per_s_bar0']:.2f}" for n in NOISE) + " |")
    for r in out["grid"]:
        kd = r["kick_delay"]
        rs = r["rise_s"]
        fs_ = r["fall_s"]
        nz = r["noise"]
        kpk_s = r["kick_peak"]
        rise_txt = (f"{fmt(rs['med'], 3)} ({fmt(rs['min'], 3)}..{fmt(rs['max'], 3)})" if rs["n"] else "—")
        fall_txt = (f"{fmt(fs_['med'], 3)} ({fmt(fs_['min'], 3)}..{fmt(fs_['max'], 3)})" if fs_["n"] else "—")
        delay_txt = f"{fmt(kd['min'], 3)}..{fmt(kd['max'], 3)}" if kd["n"] else "—"
        lines.append(
            f"| {r['tick_s']:.4f} | {r['anim_s']:.3f} | {r['loglik']:.2f} | "
            f"{fmt(kpk_s['min'], 0)} / {fmt(kpk_s['med'])} / {fmt(kpk_s['max'], 0)} | "
            f"{delay_txt} | {rise_txt} | {fall_txt} | "
            + "/".join(f"{nz[n]['std_bar0']:.2f}" for n in NOISE) + " | "
            + "/".join(f"{nz[n]['std_bar4']:.2f}" for n in NOISE) + " | "
            + "/".join(f"{nz[n]['tp_per_s_bar0']:.2f}" for n in NOISE) + " |")
    lines += ["", "## 探針の応答確率 P(応答) （モデル、200 位相）", "",
              "| tick_s | anim_s | " + " | ".join(BURSTS + CLICKS) + " |",
              "|---|---|" + "---|" * (len(BURSTS) + len(CLICKS))]
    lines.append("| **実測（0/1）** | — | " + " | ".join("1" if mo[n] else "0" for n in BURSTS + CLICKS) + " |")
    for r in out["grid"]:
        lines.append(f"| {r['tick_s']:.4f} | {r['anim_s']:.3f} | "
                     + " | ".join(f"{r['probe_p_resp'][n]:.3f}" for n in BURSTS + CLICKS) + " |")
    b = out["best_by_loglik"]
    lines += ["", f"最大対数尤度: tick={b['tick_s']:.4f}, anim={b['anim_s']:.3f}, LL={b['loglik']:.2f}", ""]
    (OUT_DIR / "temporal_results.md").write_text("\n".join(lines) + "\n", encoding="utf-8")


def print_table(out):
    meas = out["measured"]
    print(f"{'tick':>7} {'anim':>6} {'LL':>9}  kickpk(min/med/max)   delay(min..max)   rise(med,min..max)   fall(med,min..max)   std0 sn_a/sn_b/agc")
    kp = meas["kick_peak"]
    print(f"{'MEAS':>7} {'-':>6} {'-':>9}  {min(kp):.0f}/{np.median(kp):.1f}/{max(kp):.0f}   "
          f"{min(meas['kick_delay']):.3f}..{max(meas['kick_delay']):.3f}   "
          f"{fmt(meas['rise_s'], 3)}   {fmt(meas['fall_s'], 3)}   "
          + "/".join(f"{meas['noise'][n]['std_bar0']:.2f}" for n in NOISE))
    for r in out["grid"]:
        k = r["kick_peak"]
        d = r["kick_delay"]
        rs = r["rise_s"]
        fs_ = r["fall_s"]
        print(f"{r['tick_s']:7.4f} {r['anim_s']:6.3f} {r['loglik']:9.2f}  "
              f"{fmt(k['min'], 0)}/{fmt(k['med'])}/{fmt(k['max'], 0)}   "
              f"{fmt(d['min'], 3)}..{fmt(d['max'], 3)}   {fmt(rs['med'], 3)}({fmt(rs['min'], 3)}..{fmt(rs['max'], 3)})   "
              f"{fmt(fs_['med'], 3)}({fmt(fs_['min'], 3)}..{fmt(fs_['max'], 3)})   "
              + "/".join(f"{r['noise'][n]['std_bar0']:.2f}" for n in NOISE))


if __name__ == "__main__":
    main()
