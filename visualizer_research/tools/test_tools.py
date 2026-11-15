#!/usr/bin/env python3
"""Tests for the visualiser research tools. Run with:

    cd visualizer_research/tools && python3 -m unittest -v test_tools
"""
import sys
import unittest
from pathlib import Path

import numpy as np

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import gen_test_signal as gen  # noqa: E402

SR = 48000
MARGIN = int(round(0.010 * SR))  # 10 ms excluded at each edge when measuring
SECTIONS = [
    "sync_start", "reactivity", "level_steps", "agc", "tone_sweep", "band_noise",
    "bursts", "kicks", "stereo", "determinism", "steady_tone", "sync_end",
]
_CACHE = {}


def _signal():
    if "sig" not in _CACHE:
        _CACHE["sig"] = gen.build_signal()
    return _CACHE["sig"]


def _slice(seg):
    return slice(int(round(seg["start_s"] * SR)), int(round(seg["end_s"] * SR)))


def _central(samples, seg):
    s = _slice(seg)
    return samples[s.start + MARGIN: s.stop - MARGIN]


def _segments(name_or_group, key="group"):
    _, manifest = _signal()
    return [s for s in manifest["segments"] if s[key] == name_or_group]


class SignalTests(unittest.TestCase):

    def test_two_builds_are_sample_identical(self):
        a, _ = gen.build_signal()
        b, _ = gen.build_signal()
        self.assertTrue(np.array_equal(a, b))

    def test_sample_rate_and_shape(self):
        samples, manifest = _signal()
        self.assertEqual(manifest["sample_rate"], 48000)
        self.assertEqual(samples.ndim, 2)
        self.assertEqual(samples.shape[1], 2)
        self.assertEqual(samples.dtype, np.float64)
        self.assertAlmostEqual(manifest["duration_s"], samples.shape[0] / SR, places=6)

    def test_segments_sorted_non_overlapping_and_inside_duration(self):
        samples, manifest = _signal()
        segs = manifest["segments"]
        duration = manifest["duration_s"]
        for s in segs:
            self.assertLess(s["start_s"], s["end_s"], s["name"])
            self.assertGreaterEqual(s["start_s"], 0.0, s["name"])
            self.assertLessEqual(s["end_s"], duration + 1e-9, s["name"])
        for prev, cur in zip(segs, segs[1:]):
            self.assertLessEqual(prev["end_s"], cur["start_s"] + 1e-9,
                                 f"{prev['name']} overlaps {cur['name']}")

    def test_group_order_matches_sections(self):
        _, manifest = _signal()
        order = []
        for s in manifest["segments"]:
            if not order or order[-1] != s["group"]:
                order.append(s["group"])
        self.assertEqual(order, SECTIONS)

    def test_measured_rms_matches_requested_level(self):
        samples, manifest = _signal()
        groups = {"tone_sweep", "band_noise", "level_steps", "agc", "steady_tone"}
        checked = 0
        for seg in manifest["segments"]:
            if seg["group"] not in groups:
                continue
            x = _central(samples, seg)[:, 0]
            rms = np.sqrt(np.mean(x ** 2))
            measured = 20 * np.log10(rms)
            self.assertLessEqual(abs(measured - seg["params"]["level_dbfs"]), 0.5, seg["name"])
            checked += 1
        self.assertGreater(checked, 50)

    def test_tone_sweep_dominant_frequency(self):
        samples, _ = _signal()
        segs = _segments("tone_sweep")
        self.assertGreater(len(segs), 20)
        for seg in segs:
            x = _central(samples, seg)[:, 0]
            n = 2 ** 20
            spec = np.abs(np.fft.rfft(x * np.hanning(len(x)), n))
            freqs = np.fft.rfftfreq(n, 1 / SR)
            measured = freqs[int(np.argmax(spec))]
            expected = seg["params"]["freq_hz"]
            self.assertLessEqual(abs(measured - expected) / expected, 0.02, seg["name"])

    def test_steady_noise_repeats_are_identical(self):
        samples, _ = _signal()
        a = _segments("steady_noise_a", key="name")[0]
        b = _segments("steady_noise_b", key="name")[0]
        xa, xb = samples[_slice(a)], samples[_slice(b)]
        self.assertEqual(xa.shape, xb.shape)
        self.assertTrue(np.array_equal(xa, xb))

    def test_stereo_channel_relations(self):
        samples, _ = _signal()
        left = _segments("stereo_left", key="name")[0]
        right = _segments("stereo_right", key="name")[0]
        anti = _segments("stereo_antiphase", key="name")[0]
        self.assertTrue(np.all(samples[_slice(left), 1] == 0.0))
        self.assertTrue(np.all(samples[_slice(right), 0] == 0.0))
        self.assertTrue(np.all(samples[_slice(anti), 0] + samples[_slice(anti), 1] == 0.0))

    def test_peak_below_limit(self):
        samples, _ = _signal()
        self.assertLessEqual(np.max(np.abs(samples)), 0.98)


if __name__ == "__main__":
    unittest.main()
