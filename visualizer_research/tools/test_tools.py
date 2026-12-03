#!/usr/bin/env python3
"""Tests for the visualiser research tools. Run with:

    cd visualizer_research/tools && python3 -m unittest -v test_tools
"""
import contextlib
import csv
import io
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

import numpy as np

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import analyse_recording as ar  # noqa: E402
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


ROI = (150, 100, 100, 100)
TOLERANCE_PX = 2
MIN_FRACTION = 0.99


def _read_csv(path):
    with open(path, newline="", encoding="utf-8") as fh:
        return list(csv.DictReader(fh))


class EndToEndTests(unittest.TestCase):
    """Synthetic video -> analyse() -> compare against the ground-truth CSV."""

    @classmethod
    def setUpClass(cls):
        cls._tmp = tempfile.TemporaryDirectory()
        cls.root = Path(cls._tmp.name)

    @classmethod
    def tearDownClass(cls):
        cls._tmp.cleanup()

    def _make_case(self, anchor, offset, silent=False):
        case = self.root / f"{anchor}_{offset}{'_silent' if silent else ''}"
        case.mkdir(parents=True, exist_ok=True)
        video = case / "synth.mp4"
        truth = case / "truth.csv"
        if video.exists() and truth.exists():
            return case, video, truth
        cmd = [sys.executable, str(HERE / "make_synthetic_video.py"),
               "--out", str(video), "--truth-csv", str(truth),
               "--offset-s", str(offset), "--bars", "6", "--anchor", anchor,
               "--fps", "60", "--max-signal-s", "12"]
        if silent:
            cmd.append("--silent-audio")
        subprocess.run(cmd, check=True, capture_output=True)
        return case, video, truth

    def _check_case(self, anchor, offset, silent=False, manual=False):
        case, video, truth_csv = self._make_case(anchor, offset, silent=silent)
        out_dir = case / "analysis_manual" if manual else case / "analysis"
        extra = {"offset_s": offset} if manual else {}
        result = ar.analyse(video, roi=ROI, bars=6, out_dir=out_dir, **extra)

        self.assertEqual(len(result["bar_x_ranges"]), 6)
        if manual:
            self.assertEqual(result["alignment"], "manual")
        self.assertLessEqual(abs(result["offset_s"] - offset), 0.010,
                             f"recovered offset {result['offset_s']} vs {offset}")

        truth = {int(r["frame"]): r for r in _read_csv(truth_csv)}
        rows = _read_csv(out_dir / "bars.csv")
        self.assertEqual(list(rows[0].keys())[:3], ["frame", "t_video_s", "t_signal_s"])
        self.assertEqual(len(rows), len(truth))

        compared = []  # (bar, kind, error_px)
        for row in rows:
            k = int(row["frame"])
            t = truth[k]
            if not (0.5 <= float(t["t_signal_s"]) <= 11.5):
                continue
            for i in range(6):
                h_err = abs(int(row[f"bar{i}_height"]) - int(t[f"bar{i}_height"]))
                compared.append((i, "height", h_err))
                for edge in ("top", "bottom"):
                    a, b = row[f"bar{i}_{edge}"], t[f"bar{i}_{edge}"]
                    self.assertNotEqual(a, "", f"frame {k} bar {i} {edge} missing")
                    compared.append((i, edge, abs(int(a) - int(b))))
        self.assertGreater(len(compared), 0)

        for kind in ("height", "top", "bottom"):
            errs = np.array([e for _, kd, e in compared if kd == kind])
            frac = np.mean(errs <= TOLERANCE_PX)
            median = float(np.median(errs))
            self.assertGreaterEqual(
                frac, MIN_FRACTION,
                f"{anchor}/{offset} {kind}: {frac:.4f} within {TOLERANCE_PX}px; "
                f"median {median}, p99 {np.percentile(errs, 99)}, max {errs.max()}")
            self.assertLessEqual(median, 1.0, f"{anchor}/{offset} {kind} median {median}")

    def test_centre_anchor_offset_2s(self):
        self._check_case("centre", 2.0)

    def test_bottom_anchor_offset_0_73s(self):
        self._check_case("bottom", 0.73)

    def test_silent_audio_with_manual_offset(self):
        self._check_case("centre", 2.0, silent=True, manual=True)

    def test_silent_audio_without_offset_reports_none_alignment(self):
        case, video, _ = self._make_case("centre", 2.0, silent=True)
        out_dir = case / "analysis_none"
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            result = ar.analyse(video, roi=ROI, bars=6, out_dir=out_dir)

        self.assertEqual(result["alignment"], "none")
        self.assertEqual(result["offset_s"], 0.0)
        self.assertIn("--offset-s", stderr.getvalue())
        rows = _read_csv(out_dir / "bars.csv")
        self.assertGreater(len(rows), 0)
        for row in rows:
            self.assertAlmostEqual(float(row["t_signal_s"]), float(row["t_video_s"]), places=6)

    def test_audio_video_without_offset_reports_audio_alignment(self):
        case, video, _ = self._make_case("centre", 2.0)
        result = ar.analyse(video, roi=ROI, bars=6, out_dir=case / "analysis")
        self.assertEqual(result["alignment"], "audio")
        self.assertLessEqual(abs(result["offset_s"] - 2.0), 0.010)

    def test_frame_interval_median_matches_60fps(self):
        case, video, _ = self._make_case("centre", 2.0)
        result = ar.analyse(video, roi=ROI, bars=6, out_dir=case / "analysis")
        fi = result["frame_interval_ms"]
        self.assertEqual(set(fi), {"median", "p05", "p95", "max"})
        self.assertLessEqual(abs(fi["median"] - 1000 / 60), 1.0, fi)

    def test_wrong_bar_count_is_an_error(self):
        _, video, _ = self._make_case("centre", 2.0)
        with self.assertRaises(ValueError):
            ar.analyse(video, roi=ROI, bars=5, out_dir=self.root / "wrong_count")


if __name__ == "__main__":
    unittest.main()
