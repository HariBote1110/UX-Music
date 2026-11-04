package playback

import (
	"testing"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
)

func TestCollectionShuffleResolution(t *testing.T) {
	for _, tc := range []struct {
		name       string
		global     bool
		preference api.CollectionPreferenceShuffle
	}{
		{"default on", true, ""}, {"default off", false, ""}, {"inherit on", true, "inherit"}, {"inherit off", false, "inherit"}, {"override on", false, "on"}, {"override off", true, "off"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			settings := api.Settings{Playback: api.PlaybackSettings{DefaultShuffle: tc.global}}
			f.put(storage.Settings, storage.SingletonID, settings)
			album := api.Album{Id: "album", Revision: "1", TrackOrder: []string{"a", "b", "c"}}
			f.put(storage.Albums, album.Id, album)
			pref := api.CollectionPreference{CollectionId: "album:" + album.Id, Revision: "1", Shuffle: tc.preference}
			if tc.preference != "" {
				f.put(storage.CollectionPreferences, pref.CollectionId, pref)
			}
			s := f.session("dev_host")
			var src api.QueueSource
			if err := src.FromCollectionRef(api.CollectionRef{Kind: "album", Id: &album.Id, Revision: album.Revision}); err != nil {
				t.Fatal(err)
			}
			q, err := f.c.ReplaceQueue(f.ctx, f.call(), api.ReplaceQueueRequest{Path: api.ReplaceQueuePath{Id: s.SessionId}, Body: api.QueueReplace{Source: src, ExpectedRevision: s.Revision}})
			if err != nil {
				t.Fatal(err)
			}
			want := settings.Playback.DefaultShuffle
			if pref.Shuffle == "on" {
				want = true
			}
			if pref.Shuffle == "off" {
				want = false
			}
			if q.Policy.Shuffle != want {
				t.Fatalf("shuffle=%t want %t", q.Policy.Shuffle, want)
			}
			inline, err := f.replace(s.SessionId, []string{"c", "b"})
			if err != nil {
				t.Fatal(err)
			}
			if inline.Policy.Shuffle != q.Policy.Shuffle {
				t.Fatal("inline source lost the session policy")
			}
		})
	}
}
