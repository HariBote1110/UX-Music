//go:build !baseline

package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"github.com/dhowden/tag"
	"go.senan.xyz/taglib"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var fields = map[string][]string{"TITLE": {"日本語の曲"}, "ARTIST": {"歌手一", "歌手二"}, "ALBUM": {"日本語アルバム"}, "ALBUMARTIST": {"日本語代表"}, "DATE": {"2024"}, "GENRE": {"日本語ジャンル"}, "TRACKNUMBER": {"3/12"}, "DISCNUMBER": {"2/4"}, "COMPOSER": {"日本語作曲者"}}

func readProbe(path string) error { _, e := taglib.ReadTags(path); return e }
func writeProbe(path string) error {
	return taglib.WriteTags(path, map[string][]string{"TITLE": {"反復測定"}}, 0)
}
func inspect(path string) map[string]any {
	t, e := taglib.ReadTags(path)
	img, ie := taglib.ReadImage(path)
	props, pe := taglib.ReadProperties(path)
	r := map[string]any{"taglib": t, "taglib_error": fmt.Sprint(e), "image_bytes": len(img), "image_sha256": fmt.Sprintf("%x", sha256.Sum256(img)), "image_error": fmt.Sprint(ie), "properties": props, "properties_error": fmt.Sprint(pe)}
	f, e := os.Open(path)
	must(e)
	defer f.Close()
	m, e := tag.ReadFrom(f)
	r["dhowden_error"] = fmt.Sprint(e)
	if e == nil {
		n, total := m.Track()
		d, dt := m.Disc()
		p := m.Picture()
		plen := 0
		ph := ""
		if p != nil {
			plen = len(p.Data)
			ph = fmt.Sprintf("%x", sha256.Sum256(p.Data))
		}
		r["dhowden"] = map[string]any{"title": m.Title(), "artist": m.Artist(), "album": m.Album(), "albumartist": m.AlbumArtist(), "year": m.Year(), "genre": m.Genre(), "track": n, "track_total": total, "disc": d, "disc_total": dt, "composer": m.Composer(), "image_bytes": plen, "image_sha256": ph, "raw": m.Raw()}
	}
	return r
}
func copyFile(src, dst string) { b, e := os.ReadFile(src); must(e); must(os.WriteFile(dst, b, 0600)) }
func experiment(args []string) {
	switch args[0] {
	case "round":
		path := args[1]
		cover, e := os.ReadFile(args[2])
		must(e)
		must(taglib.WriteTags(path, map[string][]string{"REPLAYGAIN_TRACK_GAIN": {"-7.23 dB"}, "UX_CUSTOM": {"保持する日本語"}}, 0))
		before := inspect(path)
		must(taglib.WriteTags(path, fields, 0))
		imageErr := taglib.WriteImage(path, cover)
		after := inspect(path)
		emit(map[string]any{"before": before, "after": after, "write_image_error": fmt.Sprint(imageErr)})
	case "safe":
		path := args[1]
		old, e := os.ReadFile(path)
		must(e)
		f, e := os.Open(path)
		must(e)
		defer f.Close()
		tmp := filepath.Join(filepath.Dir(path), ".編集中 "+filepath.Base(path))
		copyFile(path, tmp)
		stop := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		valid := true
		reads := 0
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_, e := f.Seek(0, 0)
				if e != nil {
					valid = false
					return
				}
				b, e := io.ReadAll(f)
				if e != nil || !bytes.Equal(b, old) {
					valid = false
					return
				}
				reads++
				time.Sleep(time.Millisecond)
			}
		}()
		must(taglib.WriteTags(tmp, fields, 0))
		verified := inspect(tmp)
		must(os.Rename(tmp, path))
		time.Sleep(20 * time.Millisecond)
		close(stop)
		wg.Wait()
		now, e := os.ReadFile(path)
		must(e)
		emit(map[string]any{"old_fd_unchanged": valid, "read_loops": reads, "new_bytes_different": !bytes.Equal(now, old), "verified": verified})
	case "concurrent":
		var wg sync.WaitGroup
		errs := make(chan string, 100)
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				p := fmt.Sprintf("%s/concurrent-%d.flac", args[2], i)
				copyFile(args[1], p)
				for j := 0; j < 10; j++ {
					value := fmt.Sprintf("歌手-%d-%d", i, j)
					e := taglib.WriteTags(p, map[string][]string{"TITLE": {value}}, 0)
					if e != nil {
						errs <- e.Error()
						return
					}
					t, e := taglib.ReadTags(p)
					if e != nil || len(t["TITLE"]) != 1 || t["TITLE"][0] != value {
						errs <- fmt.Sprintf("mismatch %v %v", t, e)
						return
					}
				}
			}(i)
		}
		wg.Wait()
		close(errs)
		failures := []string{}
		for e := range errs {
			failures = append(failures, e)
		}
		emit(map[string]any{"calls": 160, "failures": failures})
	case "corrupt":
		defer func() {
			if p := recover(); p != nil {
				emit(map[string]any{"panic": fmt.Sprint(p)})
			}
		}()
		p := args[1]
		_, r := taglib.ReadTags(p)
		w := taglib.WriteTags(p, fields, 0)
		_, i := taglib.ReadImage(p)
		wi := taglib.WriteImage(p, []byte("bad"))
		props, pr := taglib.ReadProperties(p)
		emit(map[string]any{"read_error": fmt.Sprint(r), "write_error": fmt.Sprint(w), "image_error": fmt.Sprint(i), "write_image_error": fmt.Sprint(wi), "properties_error": fmt.Sprint(pr), "properties": props})
	}
}
