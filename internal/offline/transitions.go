package offline

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
)

var actionNames = []string{"play", "pause", "stop", "next", "previous", "restart", "ended", "toggleShuffle", "setRepeatOff", "setRepeatAll", "setRepeatOne", "select"}

func stateID(index int, shuffle bool, repeat string) string {
	mode := "o"
	if shuffle {
		mode = "s"
	}
	return fmt.Sprintf("%s/%s/%04d", mode, repeat, index)
}
func parseStateID(id string) (int, bool, string, error) {
	p := strings.Split(id, "/")
	if len(p) != 3 || (p[0] != "o" && p[0] != "s") || !slices.Contains([]string{"off", "all", "one"}, p[1]) {
		return 0, false, "", apicore.InvalidRequest()
	}
	i, e := strconv.Atoi(p[2])
	if e != nil || i < 0 || stateID(i, p[0] == "s", p[1]) != id {
		return 0, false, "", apicore.InvalidRequest()
	}
	return i, p[0] == "s", p[1], nil
}

// ordersFor uses a specified SHA-256 Fisher-Yates sequence, independent of Go's
// random implementation. The current entry heads the shuffled order.
func ordersFor(id string, entries []api.OfflineManifestEntry, current *string) [2][]string {
	var orders [2][]string
	for _, e := range entries {
		orders[0] = append(orders[0], e.EntryId)
	}
	orders[1] = slices.Clone(orders[0])
	if len(entries) == 0 {
		return orders
	}
	first := 0
	if current != nil {
		if i := slices.Index(orders[1], *current); i >= 0 {
			first = i
		}
	}
	orders[1][0], orders[1][first] = orders[1][first], orders[1][0]
	for i := len(entries) - 1; i > 1; i-- {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s/shuffle/%d", id, i)))
		j := 1 + int(binary.BigEndian.Uint64(sum[:8])%uint64(i))
		orders[1][i], orders[1][j] = orders[1][j], orders[1][i]
	}
	return orders
}
func makeTransitions(id string, entries []api.OfflineManifestEntry, current *string) []api.OfflineTransition {
	return transitionsFor(ordersFor(id, entries, current))
}

func transitionsFor(orders [2][]string) []api.OfflineTransition {
	out := make([]api.OfflineTransition, 0, len(orders[0])*6*len(actionNames))
	for mode, order := range orders {
		shuffle := mode == 1
		for _, repeat := range []string{"off", "all", "one"} {
			for i, entry := range order {
				for _, action := range actionNames {
					ni, ns, nr := i, shuffle, repeat
					effect := "retain"
					switch action {
					case "restart":
						effect = "play"
					case "play", "pause", "stop":
						effect = action
					case "next", "ended":
						if action == "ended" && repeat == "one" {
							effect = "play"
						} else if i+1 < len(order) {
							ni++
							effect = "play"
						} else if repeat == "all" {
							ni = 0
							effect = "play"
						} else {
							effect = "stop"
						}
					case "previous":
						if i > 0 || repeat != "off" {
							ni = (i + len(order) - 1) % len(order)
						}
						effect = "play"
					case "toggleShuffle":
						ns = !shuffle
						ni = slices.Index(orders[1-mode], entry)
					case "setRepeatOff":
						nr = "off"
					case "setRepeatAll":
						nr = "all"
					case "setRepeatOne":
						nr = "one"
					case "select":
						effect = "selectManifestEntry"
					}
					out = append(out, api.OfflineTransition{StateId: stateID(i, shuffle, repeat), EntryId: entry, Shuffle: shuffle, Repeat: api.OfflineTransitionRepeat(repeat), Action: api.OfflineAction(action), NextStateId: stateID(ni, ns, nr), Effect: api.OfflineTransitionEffect(effect)})
				}
			}
		}
	}
	return out
}

// Step is the reference executor. Select accepts only a manifest entry and
// retains the current shuffle/repeat modes; seek and volume have no transition.
func Step(plan api.OfflinePlaybackPlan, entries []api.OfflineManifestEntry, transitions []api.OfflineTransition, state, action, entry string) (string, string, error) {
	if !slices.Contains(plan.AllowedActions, api.OfflineAction(action)) {
		return "", "", unavailable("offline_action_unavailable")
	}
	known := false
	for _, t := range transitions {
		if t.StateId != state {
			continue
		}
		known = true
		if string(t.Action) != action {
			continue
		}
		if action == "select" {
			for _, target := range transitions {
				if target.EntryId == entry && target.Shuffle == t.Shuffle && target.Repeat == t.Repeat {
					return target.StateId, string(t.Effect), nil
				}
			}
			return "", "", apicore.InvalidRequest()
		}
		return t.NextStateId, string(t.Effect), nil
	}
	if !known {
		return "", "", apicore.InvalidRequest()
	}
	return "", "", unavailable("offline_action_unavailable")
}
