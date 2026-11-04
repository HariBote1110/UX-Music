package playback

import (
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
)

func (t *transaction) applyCollectionShuffle(ref api.CollectionRef) error {
	settings, _, err := read[api.Settings](t.snap, storage.Settings, storage.SingletonID)
	if err != nil {
		return err
	}
	t.queue.Policy.Shuffle = settings.Playback.DefaultShuffle
	if ref.Id == nil {
		return nil
	}
	preference, ok, err := read[api.CollectionPreference](t.snap, storage.CollectionPreferences, string(ref.Kind)+":"+*ref.Id)
	if err != nil {
		return err
	}
	if ok {
		switch preference.Shuffle {
		case "on":
			t.queue.Policy.Shuffle = true
		case "off":
			t.queue.Policy.Shuffle = false
		}
	}
	return nil
}
