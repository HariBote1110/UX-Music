#!/usr/bin/env python3
"""Parametrised simulator of the Dynamic Island 6-bar audio waveform.

Model (hypothesis under test):
  * the LEFT channel is decimated to `fs_a` (scipy.signal.resample_poly, zero-phase);
  * at each tick the last `n_fft` samples are windowed and FFT'd (magnitude
    scaled so a full-scale on-bin sine reads 1.0);
  * each bar combines the magnitudes of the bins whose centre frequency lies in
    [edges[i], edges[i+1]) with `combine`, is mapped through a dB window to a
    target height, and the displayed height animates linearly to each new target
    over `anim_s` (restarted from the current displayed value at the next tick).

Snapshot convention: "the snapshot ending at sample index i" is the frame
y[i-n_fft:i] of the decimated signal, zero-padded before the start of the signal.
Times map to indices by `round(t * fs_a)`.
"""
from dataclasses import dataclass
from fractions import Fraction

import numpy as np
from numpy.lib.stride_tricks import sliding_window_view
from scipy import signal as sps

N_BARS = 6
SRC_FS = 48000
_DEC_CACHE = {}
_WIN_CACHE = {}
_CHUNK = 2048


@dataclass(frozen=True)
class ModelParams:
    fs_a: int = 48000
    n_fft: int = 1024
    window: str = "hann"            # "hann" | "rect"
    combine: str = "sum_mag"        # "sum_mag" | "sqrt_sum_pow" | "max_mag"
    edges_hz: tuple = (0.0, 95.0, 185.0, 560.0, 1400.0, 4500.0, 11000.0)
    db_lo: float = -60.0
    db_hi: float = -15.0
    gamma: float = 1.3
    band_gain_db: tuple = (0.0, 0.0, 0.0, 0.0, 0.0, 0.0)
    h_min: float = 4.0
    h_max: float = 64.0
    tick_s: float = 1.0 / 12.0
    anim_s: float = 0.1
    phase_s: float = 0.0


def _left(x):
    x = np.asarray(x, dtype=np.float64)
    return x[:, 0] if x.ndim == 2 else x


def decimate_left(left48k, fs_a):
    """Left channel at `fs_a` via resample_poly (cached per array object)."""
    x = _left(left48k)
    key = (id(left48k), int(fs_a))
    hit = _DEC_CACHE.get(key)
    if hit is not None and hit[0] is left48k:
        return hit[1]
    if int(fs_a) == SRC_FS:
        y = np.ascontiguousarray(x)
    else:
        ratio = Fraction(int(fs_a), SRC_FS)
        y = sps.resample_poly(x, ratio.numerator, ratio.denominator)
    _DEC_CACHE[key] = (left48k, y)
    return y


def _window(name, n):
    key = (name, n)
    if key not in _WIN_CACHE:
        if name == "hann":
            _WIN_CACHE[key] = sps.get_window("hann", n)
        elif name == "rect":
            _WIN_CACHE[key] = np.ones(n)
        else:
            raise ValueError(f"unknown window {name!r}")
    return _WIN_CACHE[key]


def frame_magnitudes(y_fs, idx, params):
    """Normalised magnitude spectra (len(idx), n_fft//2+1) of frames ending at idx."""
    n = int(params.n_fft)
    idx = np.minimum(np.asarray(idx, dtype=np.int64), len(y_fs))
    yp = np.concatenate([np.zeros(n), np.asarray(y_fs, dtype=np.float64)])
    sw = sliding_window_view(yp, n)
    w = _window(params.window, n)
    out = np.empty((len(idx), n // 2 + 1))
    for s in range(0, len(idx), _CHUNK):
        frames = sw[idx[s:s + _CHUNK]] * w
        out[s:s + _CHUNK] = np.abs(np.fft.rfft(frames, axis=1)) * (2.0 / w.sum())
    return out


def bin_freqs(params):
    return np.arange(params.n_fft // 2 + 1) * (params.fs_a / params.n_fft)


def edge_bin_indices(freqs, edges_hz):
    """Index of the first bin with centre >= each edge (length len(edges))."""
    return np.searchsorted(freqs, np.asarray(edges_hz, dtype=np.float64), side="left")


def band_values(mag, lo_idx, combine):
    """Combine bin magnitudes per bar. lo_idx has N_BARS+1 entries. Empty bar -> 0."""
    lo = lo_idx[:-1]
    hi = lo_idx[1:]
    if combine in ("sum_mag", "sqrt_sum_pow"):
        p = mag if combine == "sum_mag" else mag * mag
        cs = np.concatenate([np.zeros((mag.shape[0], 1)), np.cumsum(p, axis=1)], axis=1)
        d = cs[:, hi] - cs[:, lo]
        return d if combine == "sum_mag" else np.sqrt(np.maximum(d, 0.0))
    if combine == "max_mag":
        out = np.zeros((mag.shape[0], N_BARS))
        for i in range(N_BARS):
            if hi[i] > lo[i]:
                out[:, i] = mag[:, lo[i]:hi[i]].max(axis=1)
        return out
    raise ValueError(f"unknown combine {combine!r}")


def heights_from_values(V, params):
    """dB window + gamma -> target heights (..., 6). Band gains applied in dB."""
    gain = np.asarray(params.band_gain_db, dtype=np.float64)
    dB = 20.0 * np.log10(np.maximum(V, 1e-12)) + gain
    n = np.clip((dB - params.db_lo) / (params.db_hi - params.db_lo), 0.0, 1.0)
    return params.h_min + (params.h_max - params.h_min) * n ** params.gamma


def target_heights(y_fs, idx, params):
    """Target heights (len(idx), 6) for snapshots ending at sample indices idx."""
    mag = frame_magnitudes(y_fs, idx, params)
    lo = edge_bin_indices(bin_freqs(params), params.edges_hz)
    return heights_from_values(band_values(mag, lo, params.combine), params)


def snapshot_heights(left_fs_a, sample_index, params):
    """Target heights (6,) from the n_fft samples ending at `sample_index`."""
    return target_heights(left_fs_a, np.array([int(sample_index)]), params)[0]


def simulate(left48k, params, t_eval):
    """Displayed heights (len(t_eval), 6) on the signal timeline.

    Ticks sit at phase_s + k*tick_s; the display starts at h_min. At each tick the
    displayed value D_k moves linearly toward the tick target T_k over anim_s, and
    the next tick restarts from the value reached. With r = min(1, tick/anim) this
    gives D_{k+1} = (1-r) D_k + r T_k, computed by a first-order IIR filter.
    """
    t_eval = np.asarray(t_eval, dtype=np.float64)
    out = np.full((len(t_eval), N_BARS), float(params.h_min))
    if len(t_eval) == 0:
        return out
    tick = float(params.tick_s)
    anim = float(params.anim_s)
    phase = float(params.phase_s)
    tmax = float(np.max(t_eval))
    if tmax < phase:
        return out

    y = decimate_left(left48k, params.fs_a)
    K = int(np.floor((tmax - phase) / tick + 1e-9)) + 1
    t_k = phase + np.arange(K) * tick
    T = target_heights(y, np.rint(t_k * params.fs_a).astype(np.int64), params)

    r = min(1.0, tick / anim)
    h0 = float(params.h_min)
    if r >= 1.0:
        Y = T
    else:
        b = np.array([r])
        a = np.array([1.0, -(1.0 - r)])
        zi = np.full((1, N_BARS), (1.0 - r) * h0)
        Y, _ = sps.lfilter(b, a, T, axis=0, zi=zi)
    D = np.vstack([np.full((1, N_BARS), h0), Y[:-1]])  # displayed value at each tick

    active = t_eval >= phase
    k = np.floor((t_eval - phase) / tick + 1e-9).astype(np.int64)
    k = np.clip(k, 0, K - 1)
    frac = np.clip((t_eval - t_k[k]) / anim, 0.0, 1.0)
    vals = D[k] + (T[k] - D[k]) * frac[:, None]
    out[active] = vals[active]
    return out
