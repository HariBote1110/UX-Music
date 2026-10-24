package main

import (
	"encoding/json"
	"fmt"
	"github.com/dhowden/tag"
	"go.senan.xyz/taglib"
	"os"
)

func main() {
	p := os.Args[1]
	e := taglib.WriteTags(p, map[string][]string{"TRACKNUMBER": {"3"}, "TRACKTOTAL": {"12"}, "DISCNUMBER": {"2"}, "DISCTOTAL": {"4"}}, 0)
	if e != nil {
		panic(e)
	}
	t, e := taglib.ReadTags(p)
	if e != nil {
		panic(e)
	}
	f, e := os.Open(p)
	if e != nil {
		panic(e)
	}
	defer f.Close()
	m, e := tag.ReadFrom(f)
	if e != nil {
		panic(e)
	}
	n, nt := m.Track()
	d, dt := m.Disc()
	json.NewEncoder(os.Stdout).Encode(map[string]any{"taglib": t, "track": n, "track_total": nt, "disc": d, "disc_total": dt, "artist": m.Artist(), "raw": fmt.Sprint(m.Raw())})
}
