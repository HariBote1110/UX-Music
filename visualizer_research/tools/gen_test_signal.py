#!/usr/bin/env python3
"""Generate a deterministic test signal for measuring the iPhone now-playing visualiser.

Writes test_signal.wav (48 kHz, stereo, 24-bit PCM), test_signal.m4a (ALAC) and
test_signal_manifest.json (one entry per individual stimulus).

Usage: python3 gen_test_signal.py --out-dir <dir>
"""
import argparse
import json
import subprocess
from pathlib import Path

import numpy as np
from scipy import signal as sps

SR = 48000
SEED = 20261115
PEAK_LIMIT = 0.98
FADE_S = 0.005        # default fade for stimuli
SHORT_FADE_S = 0.001  # fade for bursts and sync chirps
DEFAULT_OUT = Path(__file__).resolve().parent.parent / "out"


def _amp_sine(level_dbfs):
    """Peak amplitude of a sine whose RMS is level_dbfs."""
    return np.sqrt(2.0) * 10 ** (level_dbfs / 20.0)


def _rms_target(level_dbfs):
    return 10 ** (level_dbfs / 20.0)


def _fade(x, fade_s):
    """Raised-cosine fade in and out over fade_s seconds (applied to a copy)."""
    n = int(round(fade_s * SR))
    ramp = 0.5 * (1.0 - np.cos(np.pi * np.arange(n) / n))
    y = np.array(x, dtype=np.float64, copy=True)
    y[:n] *= ramp
    y[-n:] *= ramp[::-1]
    return y


def _sine(freq_hz, dur_s, amp):
    t = np.arange(int(round(dur_s * SR))) / SR
    return amp * np.sin(2.0 * np.pi * freq_hz * t)


def _chirp(f0, f1, dur_s, amp):
    t = np.arange(int(round(dur_s * SR))) / SR
    return amp * sps.chirp(t, f0, dur_s, f1, method="linear")


def _pink(rng, n):
    """Pink (1/f power) noise by FFT shaping of white noise, zero mean."""
    spec = np.fft.rfft(rng.standard_normal(n))
    f = np.fft.rfftfreq(n, 1.0 / SR)
    f[0] = f[1]
    spec = spec / np.sqrt(f)
    spec[0] = 0.0
    return np.fft.irfft(spec, n)


def _normalise_rms(x, target):
    return x * (target / np.sqrt(np.mean(x ** 2)))


def _limit_to_rms(x, target):
    """Normalise x to an exact RMS. If the peak would exceed PEAK_LIMIT, soft-clip
    with tanh and re-normalise RMS, repeating until the peak is within the limit.
    Returns (samples, limited_flag)."""
    y = _normalise_rms(x, target)
    limited = False
    for _ in range(200):
        if np.max(np.abs(y)) <= PEAK_LIMIT:
            break
        limited = True
        y = _normalise_rms(PEAK_LIMIT * np.tanh(y / PEAK_LIMIT), target)
    assert np.max(np.abs(y)) <= PEAK_LIMIT, "noise could not be limited"
    return y, limited


def _pink_at_level(rng, n, level_dbfs):
    """Pink noise at an exact RMS (see _limit_to_rms)."""
    return _limit_to_rms(_pink(rng, n), _rms_target(level_dbfs))


class _Timeline:
    """Accumulates stereo blocks and records a manifest segment per event."""

    def __init__(self):
        self._chunks = []
        self.n = 0
        self.segments = []

    def block(self, n_samples, events):
        buf = np.zeros((n_samples, 2))
        for ev in events:
            w = ev["wave"]
            if w.ndim == 1:
                w = np.column_stack([w, w])
            i0 = int(ev.get("offset", 0))
            assert i0 >= 0 and i0 + len(w) <= n_samples, ev["name"]
            buf[i0:i0 + len(w)] += w
            window = int(ev.get("window", len(w)))
            self.segments.append({
                "name": ev["name"],
                "group": ev["group"],
                "start_s": (self.n + i0) / SR,
                "end_s": (self.n + i0 + window) / SR,
                "params": ev.get("params", {}),
            })
        self._chunks.append(buf)
        self.n += n_samples

    def stim(self, name, group, wave, params, gap_s=0.0):
        self.block(len(wave) + int(round(gap_s * SR)),
                   [{"name": name, "group": group, "wave": wave, "params": params}])

    def silence(self, dur_s):
        self.block(int(round(dur_s * SR)), [])

    def samples(self):
        return np.concatenate(self._chunks, axis=0)


def _kick_wave():
    t = np.arange(int(round(0.3 * SR))) / SR
    k = np.sin(2.0 * np.pi * 60.0 * t) * np.exp(-t / 0.08)
    k = _fade(k, FADE_S)
    return 0.8 * k / np.max(np.abs(k))


def _hat_wave(rng):
    n = int(round(0.040 * SR))
    sos = sps.butter(4, 6000.0, btype="highpass", fs=SR, output="sos")
    h = sps.sosfilt(sos, rng.standard_normal(n))
    h = _fade(h, FADE_S)
    return 0.4 * h / np.max(np.abs(h))


def build_signal():
    """Return (samples: float64 array (n, 2), manifest: dict)."""
    rng = np.random.default_rng(SEED)
    tl = _Timeline()
    sine_db = -12.0
    amp12 = _amp_sine(sine_db)

    # 1. sync_start
    tl.silence(1.0)
    chirp = _fade(_chirp(1000.0, 8000.0, 0.25, amp12), SHORT_FADE_S)
    tl.stim("sync_chirp_up", "sync_start", chirp,
            {"f0_hz": 1000.0, "f1_hz": 8000.0, "duration_s": 0.25,
             "level_dbfs": sine_db, "fade_s": SHORT_FADE_S}, gap_s=0.0)
    tl.silence(1.5)

    # 2. reactivity
    tl.stim("silence_3s", "reactivity", np.zeros(int(round(3.0 * SR))),
            {"kind": "silence", "duration_s": 3.0}, gap_s=0.0)
    tone = _fade(_sine(1000.0, 2.0, amp12), FADE_S)
    tl.stim("reactivity_1khz", "reactivity", tone,
            {"freq_hz": 1000.0, "level_dbfs": sine_db, "duration_s": 2.0}, gap_s=0.0)
    tl.stim("silence_3s_b", "reactivity", np.zeros(int(round(3.0 * SR))),
            {"kind": "silence", "duration_s": 3.0}, gap_s=0.0)
    tl.silence(1.5)

    # 3. level_steps (contiguous, independent draws)
    levels = [-54, -48, -42, -36, -30, -24, -18, -12, -6] + [-12, -18, -24, -30, -36, -42, -48, -54]
    for i, lvl in enumerate(levels):
        x, limited = _pink_at_level(rng, int(round(1.5 * SR)), lvl)
        tl.stim(f"level_step_{i:02d}", "level_steps", _fade(x, FADE_S),
                {"level_dbfs": float(lvl), "duration_s": 1.5, "limited": limited})
    tl.silence(1.5)

    # 4. agc (contiguous)
    for i, lvl in enumerate([-36, -12, -36]):
        x, limited = _pink_at_level(rng, int(round(10.0 * SR)), lvl)
        tl.stim(f"agc_{i}", "agc", _fade(x, FADE_S),
                {"level_dbfs": float(lvl), "duration_s": 10.0, "limited": limited})
    tl.silence(1.5)

    # 5. tone_sweep
    freqs = [31.5, 40, 50, 63, 80, 100, 125, 160, 200, 250, 315, 400, 500, 630,
             800, 1000, 1250, 1600, 2000, 2500, 3150, 4000, 5000, 6300, 8000,
             10000, 12500, 16000]
    for f in freqs:
        tl.stim(f"tone_{f:g}hz", "tone_sweep", _fade(_sine(f, 1.0, amp12), FADE_S),
                {"freq_hz": float(f), "level_dbfs": sine_db, "duration_s": 1.0}, gap_s=0.4)
    tl.silence(1.5)

    # 6. band_noise (zero-phase octave-ish bands)
    for fc in [63, 125, 250, 500, 1000, 2000, 4000, 8000, 16000]:
        lo = fc / np.sqrt(2.0)
        hi = min(fc * np.sqrt(2.0), 20000.0)
        sos = sps.butter(4, [lo, hi], btype="bandpass", fs=SR, output="sos")
        x = sps.sosfiltfilt(sos, _pink(rng, int(round(1.0 * SR))))
        x, limited = _limit_to_rms(x, _rms_target(sine_db))
        tl.stim(f"band_{fc}hz", "band_noise", _fade(x, FADE_S),
                {"center_hz": float(fc), "band_lo_hz": float(lo), "band_hi_hz": float(hi),
                 "level_dbfs": sine_db, "duration_s": 1.0, "limited": limited,
                 "filter": "butter4_sosfiltfilt"},
                gap_s=0.4)
    tl.silence(1.5)

    # 7. bursts
    durations_ms = [10, 30, 100, 300, 1000]
    for d in durations_ms:
        n = int(round(d / 1000.0 * SR))
        tl.stim(f"burst_sine_{d}ms", "bursts", _fade(_sine(1000.0, d / 1000.0, amp12), SHORT_FADE_S),
                {"freq_hz": 1000.0, "level_dbfs": sine_db, "duration_s": n / SR,
                 "fade_s": SHORT_FADE_S}, gap_s=1.5)
    for d in durations_ms:
        n = int(round(d / 1000.0 * SR))
        x, limited = _pink_at_level(rng, n, sine_db)
        tl.stim(f"burst_pink_{d}ms", "bursts", _fade(x, SHORT_FADE_S),
                {"level_dbfs": sine_db, "duration_s": n / SR, "fade_s": SHORT_FADE_S,
                 "limited": limited}, gap_s=1.5 if d != durations_ms[-1] else 0.0)
    tl.silence(1.5)

    # 8. kicks
    click = np.full(int(round(0.001 * SR)), 0.9)
    tl.block(int(round(3.0 * SR)), [
        {"name": f"click_{i}", "group": "kicks", "wave": click, "offset": int(i * SR),
         "params": {"kind": "click", "width_ms": 1.0, "peak": 0.9}}
        for i in range(3)
    ])
    tl.silence(1.0)
    kick = _kick_wave()
    kick_win = int(round(0.25 * SR))  # listed window; kick decay itself is 300 ms
    beat = int(round(0.5 * SR))
    tl.block(int(round(4.0 * SR)) + int(round(1.0 * SR)), [
        {"name": f"kick_b_{i}", "group": "kicks", "wave": kick, "offset": i * beat,
         "window": kick_win, "params": {"bpm": 120, "kind": "kick", "freq_hz": 60.0,
                                       "decay_tau_s": 0.08, "peak": 0.8,
                                       "listed_window_s": 0.25}}
        for i in range(8)
    ])
    hat_events = []
    for i in range(8):
        hat_events.append({"name": f"kick_c_{i}", "group": "kicks", "wave": kick,
                           "offset": i * beat, "window": kick_win,
                           "params": {"bpm": 120, "kind": "kick", "freq_hz": 60.0,
                                      "decay_tau_s": 0.08, "peak": 0.8,
                                      "listed_window_s": 0.25}})
        hat_events.append({"name": f"hat_{i}", "group": "kicks", "wave": _hat_wave(rng),
                           "offset": i * beat + kick_win,
                           "params": {"kind": "hat", "duration_ms": 40, "highpass_hz": 6000.0,
                                      "peak": 0.4, "offset_s": 0.25}})
    tl.block(int(round(4.0 * SR)), hat_events)
    tl.silence(1.5)

    # 9. stereo
    noise12, limited = _pink_at_level(rng, int(round(2.0 * SR)), sine_db)
    noise12 = _fade(noise12, FADE_S)
    zeros = np.zeros_like(noise12)
    tl.stim("stereo_left", "stereo", np.column_stack([noise12, zeros]),
            {"channels": "L only", "level_dbfs": sine_db, "duration_s": 2.0, "limited": limited},
            gap_s=0.5)
    tl.stim("stereo_right", "stereo", np.column_stack([zeros, noise12]),
            {"channels": "R only", "level_dbfs": sine_db, "duration_s": 2.0, "limited": limited},
            gap_s=0.5)
    tl.stim("stereo_antiphase", "stereo", np.column_stack([noise12, -noise12]),
            {"channels": "R = -L", "level_dbfs": sine_db, "duration_s": 2.0, "limited": limited},
            gap_s=0.0)
    tl.silence(1.5)

    # 10. determinism (same array twice)
    steady, limited = _pink_at_level(rng, int(round(5.0 * SR)), -18.0)
    steady = _fade(steady, FADE_S)
    params = {"level_dbfs": -18.0, "duration_s": 5.0, "limited": limited}
    tl.stim("steady_noise_a", "determinism", steady, dict(params), gap_s=2.0)
    tl.stim("steady_noise_b", "determinism", steady, dict(params), gap_s=0.0)
    tl.silence(1.5)

    # 11. steady_tone
    tl.stim("steady_tone_1khz", "steady_tone", _fade(_sine(1000.0, 6.0, amp12), FADE_S),
            {"freq_hz": 1000.0, "level_dbfs": sine_db, "duration_s": 6.0})
    tl.silence(1.5)

    # 12. sync_end
    chirp_dn = _fade(_chirp(8000.0, 1000.0, 0.25, amp12), SHORT_FADE_S)
    tl.stim("sync_chirp_down", "sync_end", chirp_dn,
            {"f0_hz": 8000.0, "f1_hz": 1000.0, "duration_s": 0.25,
             "level_dbfs": sine_db, "fade_s": SHORT_FADE_S}, gap_s=1.0)

    samples = tl.samples()
    manifest = {
        "sample_rate": SR,
        "seed": SEED,
        "duration_s": samples.shape[0] / SR,
        "segments": tl.segments,
    }
    return samples, manifest


def write_audio(samples, wav_path, m4a_path):
    """Write the 24-bit WAV and the ALAC m4a via ffmpeg, bit-exact and without metadata."""
    raw = np.ascontiguousarray(samples, dtype="<f4").tobytes()
    base = ["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin", "-y",
            "-f", "f32le", "-ar", str(SR), "-ac", "2", "-i", "pipe:0",
            "-map_metadata", "-1", "-fflags", "+bitexact", "-flags:a", "+bitexact"]
    subprocess.run(base + ["-c:a", "pcm_s24le", str(wav_path)], input=raw, check=True)
    subprocess.run(base + ["-c:a", "alac", "-sample_fmt", "s32p", str(m4a_path)],
                   input=raw, check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--out-dir", type=Path, default=DEFAULT_OUT)
    args = parser.parse_args()
    out = args.out_dir
    out.mkdir(parents=True, exist_ok=True)
    samples, manifest = build_signal()
    write_audio(samples, out / "test_signal.wav", out / "test_signal.m4a")
    with open(out / "test_signal_manifest.json", "w", encoding="utf-8") as fh:
        json.dump(manifest, fh, indent=2, ensure_ascii=False)
        fh.write("\n")
    print(f"wrote {out} : {manifest['duration_s']:.3f} s, {len(manifest['segments'])} segments")


if __name__ == "__main__":
    main()
