package parity

import (
	"fmt"
	"strings"
)

// TrackSection is the track count and per-track field comparison.
type TrackSection struct {
	Legacy              int      `json:"legacy"`
	Contract            int      `json:"contract"`
	MissingFromContract []string `json:"missingFromContract"`
	MissingFromLegacy   []string `json:"missingFromLegacy"`
	// MissingFromLegacyCount is the full count of contract ids absent from the legacy library (the list above is capped).
	MissingFromLegacyCount int      `json:"missingFromLegacyCount"`
	FieldMismatchCount     int      `json:"fieldMismatchCount"`
	FieldMismatches        []string `json:"fieldMismatches"`
}

// PlaylistRow is one legacy playlist compared with the contract playlist of the same title.
type PlaylistRow struct {
	Name     string `json:"name"`
	Found    bool   `json:"found"`
	Legacy   int    `json:"legacyResolvableEntries"`
	Contract int    `json:"contractEntries"`
	Order    string `json:"orderMismatch"`
}

// PlayCountSection is the play count comparison over every track.
type PlayCountSection struct {
	Mismatches int      `json:"mismatches"`
	First      []string `json:"first"`
}

// LyricsSection covers the lyrics the migration rule assigns to tracks.
type LyricsSection struct {
	Assigned      int      `json:"assigned"`
	Fetched       int      `json:"fetched"`
	Untimed       int      `json:"lrcWithoutTimedCues"`
	FirstFailures []string `json:"firstFailures"`
}

// ArtworkSection covers artwork references of tracks and albums.
type ArtworkSection struct {
	LegacyFiles   int      `json:"legacyFiles"`
	Referenced    int      `json:"referencedIds"`
	LegacyLinked  int      `json:"legacyTracksWithArtwork"`
	Unlinked      int      `json:"unlinkedLegacyArtwork"`
	Resolved      int      `json:"resolved"`
	FirstFailures []string `json:"firstFailures"`
}

// MediaSection is the ranged-read sample of track audio.
type MediaSection struct {
	Sampled       int      `json:"sampled"`
	Passed        int      `json:"passed"`
	Skipped       int      `json:"skippedMissingFile"`
	FirstFailures []string `json:"firstFailures"`
}

// Report is the full parity result. It is written as parity.json and summarised in REPORT.md.
type Report struct {
	Mode      string           `json:"mode"`
	LegacyDir string           `json:"legacyDir"`
	ElapsedMs int64            `json:"elapsedMs"`
	Tracks    TrackSection     `json:"tracks"`
	Playlists []PlaylistRow    `json:"playlists"`
	PlayCount PlayCountSection `json:"playCounts"`
	Lyrics    LyricsSection    `json:"lyrics"`
	Artwork   ArtworkSection   `json:"artwork"`
	Media     MediaSection     `json:"media"`
	Settings  []SettingCheck   `json:"settings"`
	DiskFiles DiskFilesSection `json:"diskFiles"`
}

// Markdown renders the Japanese section 「実データの突き合わせ」 for REPORT.md.
func Markdown(r Report) string {
	var b strings.Builder
	b.WriteString("## 実データの突き合わせ\n\n")
	fmt.Fprintf(&b, "- 旧の曲数 %d / 契約の曲数 %d（旧にだけある %d・契約にだけある %d。先頭 20 件まで）\n", r.Tracks.Legacy, r.Tracks.Contract, len(r.Tracks.MissingFromContract), len(r.Tracks.MissingFromLegacy))
	fmt.Fprintf(&b, "- 曲の項目の不一致 %d 件（先頭 20 件まで）\n", r.Tracks.FieldMismatchCount)
	ok := 0
	for _, p := range r.Playlists {
		if p.Found && p.Order == "" {
			ok++
		}
	}
	fmt.Fprintf(&b, "- プレイリスト %d 件中 %d 件が順序まで一致\n", len(r.Playlists), ok)
	fmt.Fprintf(&b, "- 再生回数の不一致 %d 件\n", r.PlayCount.Mismatches)
	writeList(&b, r.PlayCount.First)
	fmt.Fprintf(&b, "- 歌詞 %d 件中 %d 件が本文を返す。timed cue のない .lrc %d 件\n", r.Lyrics.Assigned, r.Lyrics.Fetched, r.Lyrics.Untimed)
	fmt.Fprintf(&b, "- 旧の artwork ファイル %d・参照された ID %d 件のうち解決できた %d 件\n", r.Artwork.LegacyFiles, r.Artwork.Referenced, r.Artwork.Resolved)
	fmt.Fprintf(&b, "- 媒体の抜き取り %d 件中 %d 件（ファイルがない %d 件は除く）\n", r.Media.Sampled, r.Media.Passed, r.Media.Skipped)
	writeList(&b, r.Tracks.FieldMismatches)
	writeList(&b, r.Lyrics.FirstFailures)
	writeList(&b, r.Artwork.FirstFailures)
	writeList(&b, r.Media.FirstFailures)
	for _, s := range r.Settings {
		status := "一致"
		if !s.Pass {
			status = "不一致"
		}
		fmt.Fprintf(&b, "- 設定 %s: %s（%s）\n", s.Name, status, s.Message)
	}
	fmt.Fprintf(&b, "- ライブラリ直下の音声ファイル %d 件（%d 件の root）のうち、契約に実ファイルとして現れないもの %d 件。移行後に追加されたため旧ライブラリに無いファイル %d 件（契約側で旧 id を持たないローカル音声の曲 %d 件と一致すべき）。ローカル音声を持つ契約の曲 %d 件\n", r.DiskFiles.OnDisk, r.DiskFiles.Roots, r.DiskFiles.MissingFromContract, r.DiskFiles.NotInLegacy, r.DiskFiles.ContractWithoutLegacyID, r.DiskFiles.TracksWithLocalFile)
	writeList(&b, r.DiskFiles.MissingFirst)
	b.WriteString("\n")
	return b.String()
}

// writeList writes at most listCap items as indented bullets.
func writeList(b *strings.Builder, items []string) {
	for i, item := range items {
		if i >= listCap {
			break
		}
		fmt.Fprintf(b, "  - %s\n", item)
	}
}
