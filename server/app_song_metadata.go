package server

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/scanner"
	"ux-music-sidecar/internal/store"

	"github.com/dhowden/tag"
	"go.senan.xyz/taglib"
)

type SongMetadataUpdate struct {
	SongIDs []string           `json:"songIds"`
	Fields  map[string]*string `json:"fields"`
	Artwork *ArtworkChange     `json:"artwork"`
}
type ArtworkChange struct {
	Mode string `json:"mode"`
	Path string `json:"path,omitempty"`
}
type SongMetadataFailure struct {
	SongID string `json:"songId"`
	Title  string `json:"title"`
	Error  string `json:"error"`
}
type SongMetadataResult struct {
	Updated     []string              `json:"updated"`
	LibraryOnly []string              `json:"libraryOnly"`
	Failed      []SongMetadataFailure `json:"failed"`
}
type SongMetadataMergedField struct {
	Value string `json:"value"`
	Mixed bool   `json:"mixed"`
}
type SongMetadataFileInfo struct {
	Format     string  `json:"format"`
	Bitrate    uint    `json:"bitrate"`
	SampleRate uint    `json:"sampleRate"`
	BitDepth   uint    `json:"bitDepth"`
	Duration   float64 `json:"duration"`
	Path       string  `json:"path"`
	FileSize   int64   `json:"fileSize"`
}
type SongMetadataSongSnapshot struct {
	SongID         string               `json:"songId"`
	Library        map[string]string    `json:"library"`
	FileTags       map[string]string    `json:"fileTags"`
	Artwork        interface{}          `json:"artwork"`
	FileHasArtwork bool                 `json:"fileHasArtwork"`
	TagWritable    bool                 `json:"tagWritable"`
	Reason         string               `json:"reason"`
	Mismatch       map[string]bool      `json:"mismatch"`
	FileInfo       SongMetadataFileInfo `json:"fileInfo"`
}
type SongMetadataSnapshot struct {
	Songs  []SongMetadataSongSnapshot         `json:"songs"`
	Merged map[string]SongMetadataMergedField `json:"merged"`
}

var metadataMu sync.Mutex
var metadataKeys = map[string]string{
	"title": "TITLE", "artist": "ARTIST", "album": "ALBUM", "albumArtist": "ALBUMARTIST",
	"year": "DATE", "genre": "GENRE", "trackNumber": "TRACKNUMBER", "trackTotal": "TRACKTOTAL",
	"discNumber": "DISCNUMBER", "discTotal": "DISCTOTAL", "composer": "COMPOSER",
}
var metadataNumbers = map[string]bool{"year": true, "trackNumber": true, "trackTotal": true, "discNumber": true, "discTotal": true}

func metadataLibraryKey(k string) string {
	if k == "albumArtist" {
		return "albumartist"
	}
	return k
}
func metadataText(v interface{}) string {
	if v == nil {
		return ""
	}
	s := fmt.Sprint(v)
	if s == "0" {
		return ""
	}
	return s
}
func metadataLibraryFields(m map[string]interface{}) map[string]string {
	out := map[string]string{}
	for k := range metadataKeys {
		out[k] = metadataText(m[metadataLibraryKey(k)])
	}
	return out
}
func metadataFileFields(tags map[string][]string) map[string]string {
	out := map[string]string{}
	for k, key := range metadataKeys {
		out[k] = strings.Join(tags[key], " / ")
	}
	for _, pair := range [][2]string{{"trackNumber", "trackTotal"}, {"discNumber", "discTotal"}} {
		if number, total, ok := strings.Cut(out[pair[0]], "/"); ok {
			out[pair[0]] = number
			out[pair[1]] = total
		}
	}

	for k := range metadataNumbers {
		value := out[k]
		if k == "year" && len(value) >= 4 {
			value = value[:4]
		}
		n, err := strconv.Atoi(value)
		if err == nil {
			out[k] = metadataText(n)
		}
	}
	return out
}
func metadataWritable(m map[string]interface{}) (bool, string) {
	if m["syncAvailability"] == "remote" {
		return false, "リモートの曲は編集できません。"
	}
	p, _ := m["path"].(string)
	if m["type"] == "youtube" || strings.HasPrefix(p, "https://") || strings.HasPrefix(p, "http://") {
		return false, "この曲は UX Music の中だけで変更します。"
	}
	switch strings.ToLower(filepath.Ext(p)) {
	case ".mp3", ".flac", ".m4a", ".ogg", ".opus":
		return true, ""
	}
	return false, "この形式は UX Music の中だけで変更します。"
}
func metadataRecover(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("メタデータ処理に失敗しました: %v", r)
	}
}
func metadataLoad() ([]interface{}, map[string]map[string]interface{}, error) {
	items, err := store.Instance.LoadSlice("library")
	if err != nil {
		return nil, nil, err
	}
	index := map[string]map[string]interface{}{}
	// Clone maps so a failed save cannot mutate the store's cached library.
	cloned := make([]interface{}, len(items))
	for i, item := range items {
		if m, ok := item.(map[string]interface{}); ok {
			m = cloneSyncMap(m)
			cloned[i] = m
			id, _ := m["id"].(string)
			index[id] = m
		} else {
			cloned[i] = item
		}
	}
	for _, item := range syncRemoteLibrarySongs(map[string]bool{}, true) {
		m := item.(map[string]interface{})
		id, _ := m["id"].(string)
		if index[id] == nil {
			index[id] = m
		}
	}
	return cloned, index, nil
}
func metadataIDs(ids []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (a *App) GetSongMetadata(songIDs []string) (snapshot SongMetadataSnapshot, err error) {
	metadataMu.Lock()
	defer metadataMu.Unlock()
	defer debug.FreeOSMemory()
	defer metadataRecover(&err)
	snapshot = SongMetadataSnapshot{Songs: []SongMetadataSongSnapshot{}, Merged: map[string]SongMetadataMergedField{}}
	_, index, err := metadataLoad()
	if err != nil {
		return snapshot, err
	}
	for _, id := range metadataIDs(songIDs) {
		m := index[id]
		if m == nil {
			return snapshot, fmt.Errorf("曲が見つかりません: %s", id)
		}
		s := SongMetadataSongSnapshot{SongID: id, Library: metadataLibraryFields(m), FileTags: map[string]string{}, Mismatch: map[string]bool{}, Artwork: m["artwork"]}
		s.TagWritable, s.Reason = metadataWritable(m)
		p, _ := m["path"].(string)
		s.FileInfo = SongMetadataFileInfo{Path: p, Format: metadataText(m["fileType"])}
		if m["syncAvailability"] != "remote" && !strings.HasPrefix(p, "http") && p != "" {
			func() {
				var readErr error
				defer func() {
					if readErr != nil {
						s.TagWritable = false
						s.Reason = readErr.Error()
					}
				}()
				defer metadataRecover(&readErr)
				release, e := reserveMetadataPaths(p)
				if e != nil {
					readErr = e
					return
				}
				defer release()
				info, e := os.Stat(p)
				if e != nil {
					readErr = e
					return
				}
				s.FileInfo.FileSize = info.Size()
				tags, e := taglib.ReadTags(p)
				if e != nil {
					readErr = e
					return
				}
				props, e := taglib.ReadProperties(p)
				if e != nil {
					readErr = e
					return
				}
				s.FileTags = metadataFileFields(tags)
				s.FileHasArtwork = len(props.Images) > 0
				s.FileInfo = SongMetadataFileInfo{Path: p, FileSize: info.Size(), Format: props.Format, Bitrate: props.BitRate, SampleRate: props.SampleRate, BitDepth: props.BitDepth, Duration: props.Length.Seconds()}
				if s.TagWritable {
					_, readErr = metadataReadAudio(p)
				}
			}()
		}
		for k, v := range s.Library {
			if fv, ok := s.FileTags[k]; ok {
				s.Mismatch[k] = s.TagWritable && v != fv
			}
		}
		s.Mismatch["artwork"] = s.TagWritable && s.FileHasArtwork && s.Artwork == nil
		snapshot.Songs = append(snapshot.Songs, s)
	}
	for k := range metadataKeys {
		merged := SongMetadataMergedField{}
		if len(snapshot.Songs) > 0 {
			merged.Value = snapshot.Songs[0].Library[k]
		}
		for i, s := range snapshot.Songs {
			if i == 0 {
				continue
			}
			if s.Library[k] != merged.Value {
				merged.Mixed = true
			}
		}
		if merged.Mixed {
			merged.Value = ""
		}
		snapshot.Merged[k] = merged
	}
	return snapshot, nil
}

func (a *App) UpdateSongMetadata(req SongMetadataUpdate) (SongMetadataResult, error) {
	return a.metadataBatch(req, false)
}
func (a *App) ReloadSongTagsFromFile(songIDs []string) (SongMetadataResult, error) {
	return a.metadataBatch(SongMetadataUpdate{SongIDs: songIDs}, true)
}

func (a *App) metadataBatch(req SongMetadataUpdate, reload bool) (result SongMetadataResult, err error) {
	metadataMu.Lock()
	defer metadataMu.Unlock()
	defer debug.FreeOSMemory()
	defer metadataRecover(&err)
	result = SongMetadataResult{Updated: []string{}, LibraryOnly: []string{}, Failed: []SongMetadataFailure{}}
	var fileChanges []metadataFileChange
	var releases []func()
	committed := false
	defer func() {
		if finishErr := metadataFinishFiles(fileChanges, committed); finishErr != nil {
			if err != nil {
				err = fmt.Errorf("%w; %v", err, finishErr)
			} else {
				err = finishErr
			}
		}
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}()

	for k, v := range req.Fields {
		if _, ok := metadataKeys[k]; !ok {
			return result, fmt.Errorf("不明な項目です: %s", k)
		}
		if v != nil && strings.ContainsAny(*v, "\x00\t\v\r\n") {
			return result, fmt.Errorf("項目の値が不正です: %s", k)
		}
		if v != nil && *v != "" && metadataNumbers[k] {
			n, e := strconv.Atoi(*v)
			if e != nil || n < 0 || n > 999999 {
				return result, fmt.Errorf("数値が不正です: %s", k)
			}
		}
	}
	var imageData []byte
	if req.Artwork != nil {
		switch req.Artwork.Mode {
		case "remove":
		case "replace":
			f, e := os.Open(req.Artwork.Path)
			if e != nil {
				return result, e
			}
			imageData, e = io.ReadAll(io.LimitReader(f, (20<<20)+1))
			f.Close()
			if e != nil {
				return result, e
			}
			if len(imageData) > 20<<20 {
				return result, fmt.Errorf("画像は20 MiB以下にしてください。")
			}
			if _, _, e = image.Decode(bytes.NewReader(imageData)); e != nil {
				return result, fmt.Errorf("画像を読み込めません: %w", e)
			}
		default:
			return result, fmt.Errorf("ジャケットの操作が不正です。")
		}
	}
	items, index, err := metadataLoad()
	if err != nil {
		return result, err
	}
	changed := []string{}
	ids := metadataIDs(req.SongIDs)
	for i, id := range ids {
		m := index[id]
		title := ""
		if m != nil {
			title = metadataText(m["title"])
		}
		if len(ids) > 1 {
			a.emit("song-metadata-progress", map[string]interface{}{"current": i + 1, "total": len(ids), "title": title})
		}
		writable := false
		e := func() (err error) {
			defer metadataRecover(&err)
			if m == nil {
				return fmt.Errorf("曲が見つかりません。")
			}
			writable, _ = metadataWritable(m)
			if reload && !writable {
				return fmt.Errorf("この曲はファイルのタグを読み直せません。")
			}
			if m["syncAvailability"] == "remote" {
				return fmt.Errorf("リモートの曲は編集できません。")
			}
			p, _ := m["path"].(string)
			release, e := reserveMetadataPaths(p)
			if e != nil {
				return e
			}
			releases = append(releases, release)
			next := cloneSyncMap(m)
			if reload {
				audio, e := metadataReadAudio(p)
				if e != nil {
					return e
				}
				for k, v := range metadataFileFields(audio.Tags) {
					metadataSet(next, k, v)
				}
				if len(audio.Image) > 0 {
					art, e := metadataPersistArtwork(next, audio.Image)
					if e != nil {
						return e
					}
					next["artwork"] = art
				} else {
					delete(next, "artwork")
				}
			} else {
				if req.Artwork != nil && req.Artwork.Mode == "remove" && strings.EqualFold(filepath.Ext(p), ".m4a") {
					return fmt.Errorf("この形式ではジャケットの削除に対応していません。")
				}
				for k, v := range req.Fields {
					if v != nil {
						metadataSet(next, k, *v)
					}
				}
				if writable {
					if e := metadataWriteFile(p, req, next, imageData, &fileChanges); e != nil {
						return e
					}
				} else if e := metadataPrepareArtwork(m, next, req, imageData); e != nil {
					return e
				}
			}
			revision, _ := strconv.Atoi(metadataText(m["metadataRevision"]))
			next["metadataRevision"] = revision + 1
			for k := range m {
				delete(m, k)
			}
			for k, v := range next {
				m[k] = v
			}
			return nil
		}()
		if e != nil {
			result.Failed = append(result.Failed, SongMetadataFailure{SongID: id, Title: title, Error: e.Error()})
			continue
		}
		changed = append(changed, id)
		if writable {
			result.Updated = append(result.Updated, id)
		} else {
			result.LibraryOnly = append(result.LibraryOnly, id)
		}
	}
	if len(changed) > 0 {
		if err = store.Instance.Save("library", items); err != nil {
			for _, id := range changed {
				result.Failed = append(result.Failed, SongMetadataFailure{SongID: id, Title: metadataText(index[id]["title"]), Error: "ライブラリを保存できませんでした: " + err.Error()})
			}
			result.Updated = []string{}
			result.LibraryOnly = []string{}
			return result, err
		}
		committed = true
		a.emit("song-metadata-changed", map[string]interface{}{"songIds": changed})
	}
	return result, nil
}
func metadataSet(m map[string]interface{}, k, v string) {
	if metadataNumbers[k] {
		n, _ := strconv.Atoi(v)
		m[metadataLibraryKey(k)] = n
	} else {
		m[metadataLibraryKey(k)] = v
	}
}

type metadataAudio struct {
	Tags       map[string][]string
	Properties taglib.Properties
	Image      []byte
	Reader     tag.Metadata
}

func metadataReadAudio(p string) (audio metadataAudio, err error) {
	defer metadataRecover(&err)
	audio.Tags, err = taglib.ReadTags(p)
	if err != nil {
		return
	}
	audio.Properties, err = taglib.ReadProperties(p)
	if err != nil {
		return
	}
	if audio.Properties.Length <= 0 || audio.Properties.SampleRate == 0 || audio.Properties.Channels == 0 {
		return audio, fmt.Errorf("音声情報を確認できません。")
	}
	f, e := os.Open(p)
	if e != nil {
		return audio, e
	}
	defer f.Close()
	audio.Reader, err = tag.ReadFrom(f)
	if err != nil {
		return
	}
	audio.Image, err = taglib.ReadImage(p)
	return
}
func metadataTagChanges(req SongMetadataUpdate, before metadataAudio, p string) map[string][]string {
	tags := map[string][]string{}
	for k, v := range req.Fields {
		if v != nil {
			if *v == "" {
				tags[metadataKeys[k]] = []string{}
			} else {
				tags[metadataKeys[k]] = []string{*v}
			}
		}
	}
	ext := strings.ToLower(filepath.Ext(p))
	if ext == ".mp3" || ext == ".m4a" {
		values := metadataFileFields(before.Tags)
		for _, pair := range [][2]string{{"trackNumber", "trackTotal"}, {"discNumber", "discTotal"}} {
			if req.Fields[pair[0]] == nil && req.Fields[pair[1]] == nil {
				continue
			}
			for _, k := range pair {
				if v := req.Fields[k]; v != nil {
					values[k] = *v
				}
			}
			v := values[pair[0]]
			if values[pair[1]] != "" {
				if v == "" {
					v = "0"
				}
				v += "/" + values[pair[1]]
			}
			tags[metadataKeys[pair[0]]] = []string{}
			if v != "" {
				tags[metadataKeys[pair[0]]] = []string{v}
			}
			delete(tags, metadataKeys[pair[1]])
		}
	}
	return tags
}

var metadataVerify = metadataVerifyFile

func metadataVerifyFile(p string, changes map[string][]string, before metadataAudio, expectedImage []byte, checkImage bool) error {
	after, err := metadataReadAudio(p)
	if err != nil {
		return err
	}
	bp, ap := before.Properties, after.Properties
	if bp.Format != ap.Format || bp.InnerCodec != ap.InnerCodec || bp.Length != ap.Length || bp.Channels != ap.Channels || bp.SampleRate != ap.SampleRate || bp.BitDepth != ap.BitDepth || bp.BitRate != ap.BitRate {
		return fmt.Errorf("音声情報が変化したため保存しませんでした。")
	}
	for k, want := range changes {
		if k == "COMPOSER" && len(want) == 0 {
			if _, present := after.Tags[k]; present {
				return fmt.Errorf("作曲者の削除を確認できませんでした。")
			}
		}
		if strings.Join(after.Tags[k], " / ") != strings.Join(want, " / ") {
			return fmt.Errorf("タグの検証に失敗しました: %s", k)
		}
	}
	fields := metadataFileFields(after.Tags)
	reader := after.Reader
	track, total := reader.Track()
	disc, discs := reader.Disc()
	read := map[string]string{"title": reader.Title(), "artist": reader.Artist(), "album": reader.Album(), "albumArtist": reader.AlbumArtist(), "year": metadataText(reader.Year()), "genre": reader.Genre(), "composer": scanner.ReadComposer(reader), "trackNumber": metadataText(track), "trackTotal": metadataText(total), "discNumber": metadataText(disc), "discTotal": metadataText(discs)}
	for k, key := range metadataKeys {
		_, changed := changes[key]
		if (k == "trackTotal" && changes["TRACKNUMBER"] != nil) || (k == "discTotal" && changes["DISCNUMBER"] != nil) {
			changed = true
		}
		if !changed {
			continue
		}
		// Vorbis Composer() falls back to Artist; absence is checked above.
		if k == "composer" && fields[k] == "" {
			continue
		}
		expected := fields[k]
		if metadataNumbers[k] {
			n, _ := strconv.Atoi(expected)
			expected = metadataText(n)
		}
		if read[k] != expected {
			return fmt.Errorf("読み戻しの検証に失敗しました: %s (%q != %q)", k, read[k], expected)
		}
	}
	if checkImage {
		if sha256.Sum256(after.Image) != sha256.Sum256(expectedImage) {
			return fmt.Errorf("ジャケットの検証に失敗しました。")
		}
		var data []byte
		if pic := reader.Picture(); pic != nil {
			data = pic.Data
		}
		if sha256.Sum256(data) != sha256.Sum256(expectedImage) {
			return fmt.Errorf("ジャケットの読み戻しに失敗しました。")
		}
		if len(expectedImage) == 0 && len(ap.Images) != 0 {
			return fmt.Errorf("ジャケットが残っています。")
		}
	}
	return nil
}
func metadataWriteFile(p string, req SongMetadataUpdate, next map[string]interface{}, imageData []byte, fileChanges *[]metadataFileChange) (err error) {
	p = metadataCanonicalPath(p)
	info, err := os.Stat(p)
	if err != nil {
		return err
	}
	before, err := metadataReadAudio(p)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".ux-metadata-*"+filepath.Ext(p))
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	defer tmp.Close()
	source, err := os.Open(p)
	if err != nil {
		return err
	}
	_, err = io.Copy(tmp, source)
	source.Close()
	if err != nil {
		return err
	}
	if err = tmp.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	// macOS cp preserves extended attributes; failure is best effort.
	if runtime.GOOS == "darwin" {
		_ = exec.Command("/bin/cp", "-p", p, name).Run()
	}
	changes := metadataTagChanges(req, before, p)
	if len(changes) > 0 {
		if err = taglib.WriteTags(name, changes, 0); err != nil {
			return err
		}
	}
	expected := before.Image
	if req.Artwork != nil {
		expected = imageData
		if req.Artwork.Mode == "remove" {
			for i := len(before.Properties.Images) - 1; i >= 0; i-- {
				if err = taglib.WriteImageOptions(name, nil, i, "", "", ""); err != nil {
					return err
				}
			}
		} else if err = taglib.WriteImage(name, imageData); err != nil {
			return err
		}
	}
	if err = metadataVerify(name, changes, before, expected, true); err != nil {
		return err
	}
	if err = metadataPrepareArtwork(nil, next, req, imageData); err != nil {
		return err
	}
	if req.Artwork == nil && (req.Fields["album"] != nil || req.Fields["albumArtist"] != nil) && next["artwork"] != nil {
		if len(before.Image) > 0 {
			art, e := metadataPersistArtwork(next, before.Image)
			if e != nil {
				return e
			}
			next["artwork"] = art
		} else if err = metadataReattachArtwork(next); err != nil {
			return err
		}
	}
	output, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	err = output.Sync()
	closeErr := output.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	// Reject an external replacement or write that happened while copying.
	current, err := os.Stat(p)
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) || info.Size() != current.Size() || !info.ModTime().Equal(current.ModTime()) {
		return fmt.Errorf("処理中に元ファイルが変更されました。")
	}
	backup, err := metadataBackupFile(p)
	if err != nil {
		return err
	}
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(backup)
		}
	}()
	if err = os.Rename(name, p); err != nil {
		return err
	}
	*fileChanges = append(*fileChanges, metadataFileChange{path: p, backup: backup})
	renamed = true
	if updated, e := os.Stat(p); e == nil {
		next["fileSize"] = updated.Size()
	}
	if dir, e := os.Open(filepath.Dir(p)); e == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}
func metadataPersistArtwork(m map[string]interface{}, data []byte) (map[string]string, error) {
	// Content-qualified keys keep replacement covers private to edited songs.
	album := metadataText(m["album"])
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	return scanner.PersistArtworkBytes(filepath.Join(config.GetUserDataPath(), "Artworks"), firstNonEmpty(metadataText(m["albumartist"]), metadataText(m["artist"])), album+"---"+digest, data)
}
func metadataReattachArtwork(m map[string]interface{}) error {
	art := artworkPathFromSong(m)
	var full string
	if value, ok := art.(map[string]interface{}); ok {
		full, _ = value["full"].(string)
	} else {
		full, _ = art.(string)
	}
	if full == "" || filepath.Base(full) != full {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(config.GetUserDataPath(), "Artworks", full))
	if err != nil {
		return err
	}
	next, err := metadataPersistArtwork(m, data)
	if err == nil {
		m["artwork"] = next
	}
	return err
}
func metadataPrepareArtwork(before, next map[string]interface{}, req SongMetadataUpdate, data []byte) error {
	if req.Artwork != nil {
		if req.Artwork.Mode == "remove" {
			delete(next, "artwork")
			return nil
		}
		art, err := metadataPersistArtwork(next, data)
		if err != nil {
			return err
		}
		next["artwork"] = art
	} else if before != nil && next["artwork"] != nil && (req.Fields["album"] != nil || req.Fields["albumArtist"] != nil) {
		return metadataReattachArtwork(next)
	}
	return nil
}
