package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/dhowden/tag"
	"go.senan.xyz/taglib"
	"os"
)

func must(e error) {
	if e != nil {
		panic(e)
	}
}
func inspect(p string) map[string]any {
	t, e := taglib.ReadTags(p)
	img, ie := taglib.ReadImage(p)
	f, fe := os.Open(p)
	must(fe)
	defer f.Close()
	m, de := tag.ReadFrom(f)
	r := map[string]any{"tags": t, "error": fmt.Sprint(e), "image_bytes": len(img), "image_error": fmt.Sprint(ie), "dhowden_error": fmt.Sprint(de)}
	if de == nil {
		r["artist"] = m.Artist()
		r["title"] = m.Title()
		r["composer"] = m.Composer()
		p := m.Picture()
		if p != nil {
			r["dhowden_image_bytes"] = len(p.Data)
		}
	}
	return r
}
func main() {
	p := os.Args[1]
	cover, e := os.ReadFile(os.Args[2])
	must(e)
	must(taglib.WriteTags(p, map[string][]string{"ARTIST": {"歌手一 / 歌手二"}, "TITLE": {"日本語の曲"}, "COMPOSER": {"日本語作曲者"}}, 0))
	must(taglib.WriteImage(p, cover))
	before := inspect(p)
	var ie error
	mode := "all"
	if len(os.Args) > 3 {
		mode = os.Args[3]
	}
	if mode == "all" || mode == "title" {
		must(taglib.WriteTags(p, map[string][]string{"TITLE": {}}, 0))
	}
	if mode == "all" || mode == "composer" {
		must(taglib.WriteTags(p, map[string][]string{"COMPOSER": {}}, 0))
	}
	if mode == "all" || mode == "image" {
		ie = taglib.WriteImage(p, nil)
	}
	after := inspect(p)
	must(json.NewEncoder(os.Stdout).Encode(map[string]any{"before": before, "deleted": after, "delete_image_error": fmt.Sprint(ie), "cover_sha256": fmt.Sprintf("%x", sha256.Sum256(cover))}))
}
