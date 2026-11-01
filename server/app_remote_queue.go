package server

import (
	"math"
	"net/http"

	"ux-music-sidecar/pkg/playqueue"
)

func remoteQueueSummary(state playqueue.State) map[string]interface{} {
	index, count := -1, 0
	if state.Active {
		index, count = state.Index, len(state.Items)
	}
	return map[string]interface{}{
		"available": state.Active,
		"shuffled":  state.Shuffled,
		"loopMode":  string(state.LoopMode),
		"index":     index,
		"count":     count,
	}
}

func (ls *LANServer) remoteQueueHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, "GET required", http.StatusMethodNotAllowed)
		return
	}
	state := ls.app.ensureQueue().Snapshot()
	payload := remoteQueueSummary(state)
	delete(payload, "count")
	items := make([]map[string]interface{}, 0, len(state.Items))
	if state.Active {
		for _, item := range state.Items {
			items = append(items, map[string]interface{}{
				"id":        item.ID,
				"type":      string(item.Type),
				"title":     item.Title,
				"artist":    item.Artist,
				"album":     item.Album,
				"artworkId": item.ArtworkID,
			})
		}
	}
	payload["items"] = items
	writeJSON(w, payload)
}

// remoteQueueCommand returns false after writing a validation error. Playback
// errors are returned to remoteCommandHandler's existing command error path.
func (ls *LANServer) remoteQueueCommand(w http.ResponseWriter, action string, value float64, mode, songID string) (error, bool) {
	state := ls.app.ensureQueue().Snapshot()
	if !state.Active {
		writeAPIErrorWithCode(w, "queue_unavailable", "queue control requires the native app", http.StatusConflict)
		return nil, false
	}
	switch action {
	case "set-shuffle":
		ls.app.QueueSetShuffle(value != 0)
	case "set-loop":
		if mode != "off" && mode != "all" && mode != "one" {
			writeAPIError(w, "invalid mode", http.StatusBadRequest)
			return nil, false
		}
		ls.app.QueueSetLoopMode(mode)
	case "queue-jump":
		if value < 0 || value >= float64(len(state.Items)) || math.Trunc(value) != value {
			writeAPIError(w, "invalid index", http.StatusBadRequest)
			return nil, false
		}
		index := int(value)
		if songID != "" && state.Items[index].ID != songID {
			writeAPIErrorWithCode(w, "queue_changed", "queue has changed", http.StatusConflict)
			return nil, false
		}
		return ls.app.QueueJump(index), true
	}
	return nil, true
}
