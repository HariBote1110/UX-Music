package parity

import (
	"strings"
	"testing"
)

func TestMarkdownHasJapaneseSectionWithCounts(t *testing.T) {
	r := Report{
		Tracks:     TrackSection{Legacy: 3, Contract: 2, MissingFromContract: []string{"x"}},
		PlayCounts: PlayCountSection{Mismatches: 1, First: []string{"x: legacy 1, contract 0"}},
		Media:      MediaSection{Sampled: 4, Passed: 4},
	}
	md := Markdown(r)
	for _, want := range []string{"## 実データの突き合わせ", "旧の曲数 3", "契約の曲数 2", "再生回数の不一致 1", "x: legacy 1, contract 0", "媒体の抜き取り 4 件中 4 件"} {
		if !strings.Contains(md, want) {
			t.Errorf("Markdown missing %q:\n%s", want, md)
		}
	}
}
