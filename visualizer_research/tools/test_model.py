#!/usr/bin/env python3
"""Tests for the Dynamic Island waveform model and measured-data loader. Run with:

    cd visualizer_research/tools && python3 -m unittest -v test_model
"""
import sys
import unittest
from pathlib import Path

import numpy as np

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import measured as m  # noqa: E402
from wave_model import ModelParams, simulate, snapshot_heights  # noqa: E402

FS = 48000
EDGES = (0.0, 95.0, 185.0, 560.0, 1400.0, 4500.0, 11000.0)
BIN20 = 20 * FS / 1024  # 937.5 Hz, exactly on a 1024-point bin, inside band 3


def _params(**kw):
    base = dict(fs_a=FS, n_fft=1024, window="hann", combine="sum_mag",
                edges_hz=EDGES, db_lo=-60.0, db_hi=0.0, gamma=1.0,
                band_gain_db=(0.0,) * 6, h_min=4.0, h_max=64.0,
                tick_s=0.1, anim_s=0.05, phase_s=0.0)
    base.update(kw)
    return ModelParams(**base)


def _sine(freq, amp, dur_s, fs=FS):
    t = np.arange(int(round(dur_s * fs))) / fs
    return amp * np.sin(2.0 * np.pi * freq * t)


class MeasuredTests(unittest.TestCase):
    def test_reactivity_steady_pattern(self):
        np.testing.assert_array_equal(m.steady_median("reactivity_1khz"),
                                      [4, 4, 4, 56, 4, 4])

    def test_stereo_right_is_rest(self):
        np.testing.assert_array_equal(m.steady_median("stereo_right"), [4] * 6)

    def test_tone_31_5_drives_bar0(self):
        self.assertEqual(m.steady_median("tone_31.5hz")[0], 46)


class ModelTests(unittest.TestCase):
    def test_silence_is_floor(self):
        x = np.zeros(4096)
        h = snapshot_heights(x, 4096, _params())
        np.testing.assert_array_equal(h, [4.0] * 6)

    def test_full_scale_bin_sine_saturates_band3_only(self):
        x = _sine(BIN20, 1.0, 4096 / FS)
        h = snapshot_heights(x, 4096, _params(db_hi=0.0, db_lo=-60.0, gamma=1.0))
        self.assertLess(abs(h[3] - 64.0), 0.5)
        for i in (0, 1, 2, 4, 5):
            self.assertLess(abs(h[i] - 4.0), 1e-6, msg=f"bar {i}")

    def test_band_gain_shifts_linearly_when_gamma_is_one(self):
        x = _sine(BIN20, 0.1, 4096 / FS)
        h0 = snapshot_heights(x, 4096, _params())
        h3 = snapshot_heights(x, 4096, _params(band_gain_db=(0, 0, 0, 3.0, 0, 0)))
        expected = (64.0 - 4.0) * 3.0 / (0.0 - (-60.0))
        self.assertAlmostEqual(h3[3] - h0[3], expected, places=9)
        self.assertLess(abs(h3[0] - h0[0]), 1e-12)

    def test_step_animates_linearly_then_holds(self):
        # Sine from t=0; first tick at 0.5 s sees a full frame, so the target
        # steps from rest (4) to 64 at 0.5 s. anim (0.05) < tick (0.1): reach at once.
        x = _sine(BIN20, 1.0, 2.0)
        p = _params(tick_s=0.1, anim_s=0.05, phase_s=0.5)
        mid = simulate(x, p, np.array([0.5 + 0.025]))[0, 3]
        self.assertAlmostEqual(mid, 34.0, places=6)
        late = simulate(x, p, np.array([0.5 + 0.2, 1.0]))[:, 3]
        np.testing.assert_allclose(late, [64.0, 64.0], atol=1e-6)

    def test_long_animation_is_continuous(self):
        x = _sine(BIN20, 1.0, 2.0)
        p = _params(tick_s=0.05, anim_s=0.2, phase_s=0.0)
        t = np.arange(0.0, 1.9, 0.001)
        y = simulate(x, p, t)
        slope_bound = (64.0 - 4.0) / 0.2 * 0.001 + 1e-9
        self.assertLessEqual(np.max(np.abs(np.diff(y, axis=0))), slope_bound * 1.0001)

    def test_simulate_deterministic_and_order_independent(self):
        rng = np.random.default_rng(1)
        x = rng.standard_normal(FS) * 0.05
        p = _params(tick_s=1 / 12, anim_s=0.15, phase_s=0.03)
        t = np.linspace(0.0, 0.9, 37)
        a = simulate(x, p, t)
        b = simulate(x, p, t)
        np.testing.assert_array_equal(a, b)
        perm = np.random.default_rng(2).permutation(len(t))
        c = simulate(x, p, t[perm])
        np.testing.assert_allclose(c, a[perm], atol=0.0)


if __name__ == "__main__":
    unittest.main()
