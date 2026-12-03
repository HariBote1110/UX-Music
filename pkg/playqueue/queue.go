// Package playqueue implements pure playback-queue logic (order, shuffle,
// loop mode, next/previous/jump) with no dependency on Wails, PortAudio, or
// any other server/audio package. It exists so the queue behaviour that
// previously lived only in the WebView's playback-manager.ts can be TDD'd
// and driven from Go while remaining trivially unit-testable.
//
// The semantics deliberately mirror src/renderer/js/features/playback-manager.ts
// (playNextSong / playPrevSong / toggleShuffle / toggleLoopMode) so that
// behaviour is unchanged for callers migrating from the JS queue. See
// progress/native-play-queue.md for a parity note and any deliberate
// divergences.
package playqueue

import (
	"math/rand"
	"sync"
)

// ItemType distinguishes how a queue item is played.
type ItemType string

const (
	ItemTypeLocal   ItemType = "local"
	ItemTypeYouTube ItemType = "youtube"
)

// LoopMode mirrors the JS PLAYBACK_MODES (NORMAL/LOOP_ALL/LOOP_ONE), renamed
// for clarity on the Go side.
type LoopMode string

const (
	LoopOff LoopMode = "off"
	LoopAll LoopMode = "all"
	LoopOne LoopMode = "one"
)

// Item is one entry in the playback queue. Path holds the local file path
// for ItemTypeLocal, or the original source URL for ItemTypeYouTube (from
// which a stream URL is resolved on demand — see server/app_queue.go).
type Item struct {
	ID        string   `json:"id"`
	Type      ItemType `json:"type"`
	Path      string   `json:"path"`
	Title     string   `json:"title"`
	Artist    string   `json:"artist"`
	Album     string   `json:"album"`
	ArtworkID string   `json:"artworkId"`
}

// State is a read-only snapshot of the queue, suitable for the
// "queue-state-changed" event payload and the QueueGetState binding.
type State struct {
	Items    []Item   `json:"items"`
	Index    int      `json:"index"`
	Shuffled bool     `json:"shuffled"`
	LoopMode LoopMode `json:"loopMode"`
	Active   bool     `json:"active"`
}

// Queue owns playback-queue order, current position, shuffle and loop mode.
// It is opt-in: a zero-value Queue (or one on which SetQueue has never been
// called) reports Active() == false, so callers can leave legacy
// (renderer-driven) behaviour untouched until something explicitly hands the
// queue a track list.
//
// All exported methods are safe for concurrent use: real call sites span
// multiple goroutines (Wails bindings, audio.Player's OnFinished callback
// firing from the playback/decoder goroutine, the LAN remote command HTTP
// handler, and the OS media-key callback), so every method locks mu.
type Queue struct {
	mu sync.Mutex

	original []Item
	items    []Item
	origin   []int // origin[i] is the index in original of items[i]; kept in step with items
	index    int   // -1 when nothing is current (empty queue, or ran off the end with loop off)
	shuffled bool
	loopMode LoopMode
	active   bool

	// shuffle reorders items in place. Defaults to a Fisher-Yates shuffle
	// backed by math/rand; overridable via NewWithShuffler for deterministic
	// tests.
	shuffle func(items []Item)
}

// New creates an empty Queue using a real random shuffle.
func New() *Queue {
	return NewWithShuffler(fisherYatesShuffle)
}

// NewWithShuffler creates an empty Queue using the given shuffle function
// in place of the default random shuffle. Intended for deterministic tests.
// A nil shuffle selects the default random shuffle.
func NewWithShuffler(shuffle func(items []Item)) *Queue {
	if shuffle == nil {
		shuffle = fisherYatesShuffle
	}
	return &Queue{
		index:    -1,
		loopMode: LoopOff,
		shuffle:  shuffle,
	}
}

func fisherYatesShuffle(items []Item) {
	for i := len(items) - 1; i > 0; i-- {
		j := rand.Intn(i + 1)
		items[i], items[j] = items[j], items[i]
	}
}

// SetQueue replaces the queue contents with items (the "original", unshuffled
// order) and starts at startIndex. If shuffle is currently enabled, the
// queue is immediately reshuffled with items[startIndex] pinned to the
// front — matching playSong()'s behaviour when handed a fresh sourceList
// while shuffled. Calling SetQueue activates the queue (Active() becomes
// true) regardless of prior state.
func (q *Queue) SetQueue(items []Item, startIndex int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.setQueueLocked(items, startIndex)
}

// SetQueueWithShuffle replaces the queue and selects its shuffle state under
// one lock. This lets callers start a collection with an explicit shuffle
// preference without first emitting an intermediate queue state.
func (q *Queue) SetQueueWithShuffle(items []Item, startIndex int, shuffled bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.shuffled = shuffled
	q.setQueueLocked(items, startIndex)
}

func (q *Queue) setQueueLocked(items []Item, startIndex int) {

	q.original = cloneItems(items)
	q.active = true

	if q.shuffled {
		q.items, q.origin = shuffledFrom(q.original, startIndex, q.shuffle)
		if startIndex < 0 || startIndex >= len(q.items) {
			q.index = -1
			return
		}
		q.index = 0
		return
	}

	q.items = cloneItems(items)
	q.origin = identityOrigins(len(q.items))
	if startIndex < 0 || startIndex >= len(q.items) {
		q.index = -1
		return
	}
	q.index = startIndex
}

// shuffledFrom builds a shuffled copy of source with source[pinIndex] moved
// to the front (unless pinIndex is out of range, in which case the whole
// list is shuffled with no pinned item), matching playSong()'s shuffle
// branch and toggleShuffle()'s "keep current song first" behaviour.
//
// It also returns origin, where origin[i] is the index in source of result[i].
// Items sharing an ID are interchangeable, so the shuffled remainder is matched
// back to source first-in-first-out by ID; the pinned item is exact.
func shuffledFrom(source []Item, pinIndex int, shuffle func([]Item)) ([]Item, []int) {
	if len(source) == 0 {
		return nil, nil
	}
	// A zero-value Queue (a supported opt-in state) has no shuffle function;
	// fall back to the default rather than dereferencing nil.
	if shuffle == nil {
		shuffle = fisherYatesShuffle
	}

	pinned := pinIndex >= 0 && pinIndex < len(source)
	rest := make([]Item, 0, len(source))
	restSource := make([]int, 0, len(source))
	for i, it := range source {
		if pinned && i == pinIndex {
			continue
		}
		rest = append(rest, it)
		restSource = append(restSource, i)
	}

	shuffle(rest)

	pending := make(map[string][]int, len(restSource))
	for _, i := range restSource {
		pending[source[i].ID] = append(pending[source[i].ID], i)
	}
	restOrigin := make([]int, len(rest))
	for p, it := range rest {
		candidates := pending[it.ID]
		if len(candidates) == 0 {
			restOrigin[p] = -1
			continue
		}
		restOrigin[p] = candidates[0]
		pending[it.ID] = candidates[1:]
	}

	if !pinned {
		return rest, restOrigin
	}
	result := make([]Item, 0, len(source))
	result = append(result, source[pinIndex])
	result = append(result, rest...)
	origin := make([]int, 0, len(source))
	origin = append(origin, pinIndex)
	origin = append(origin, restOrigin...)
	return result, origin
}

func identityOrigins(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// findOriginalLocked returns the index in q.original of current. origin is the
// hinted index; if it does not hold a matching ID, the first occurrence is used.
func (q *Queue) findOriginalLocked(current Item, origin int) int {
	if origin >= 0 && origin < len(q.original) && q.original[origin].ID == current.ID {
		return origin
	}
	for i, it := range q.original {
		if it.ID == current.ID {
			return i
		}
	}
	return -1
}

func cloneItems(items []Item) []Item {
	out := make([]Item, len(items))
	copy(out, items)
	return out
}

// Active reports whether the Go queue currently owns playback control (i.e.
// SetQueue has been called at least once). Legacy renderer-driven behaviour
// should remain untouched while this is false.
func (q *Queue) Active() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.active
}

// Shuffled reports whether shuffle is currently enabled.
func (q *Queue) Shuffled() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.shuffled
}

// LoopMode returns the current loop mode.
func (q *Queue) LoopMode() LoopMode {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.loopMode
}

// SetLoopMode sets the loop mode directly (off/all/one). Unlike the JS
// toggleLoopMode(), which only cycles to the next mode, this is a direct
// setter — callers wanting a cycling toggle should read LoopMode() and pick
// the next value themselves. Unrecognised values are ignored.
func (q *Queue) SetLoopMode(mode LoopMode) {
	q.mu.Lock()
	defer q.mu.Unlock()
	switch mode {
	case LoopOff, LoopAll, LoopOne:
		q.loopMode = mode
	}
}

// currentItemLocked is CurrentItem's body, for callers that already hold
// q.mu (sync.Mutex is not reentrant, so CurrentItem itself must not be
// called from inside another locked method).
func (q *Queue) currentItemLocked() (Item, bool) {
	if q.index < 0 || q.index >= len(q.items) {
		return Item{}, false
	}
	return q.items[q.index], true
}

// CurrentItem returns the item at the current position, or ok=false if the
// queue is empty or the position has run off the end.
func (q *Queue) CurrentItem() (Item, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.currentItemLocked()
}

// Advance moves to the next item, honouring loop mode:
//   - LoopOne: stays on (returns) the current item unchanged.
//   - otherwise, past the end of the queue: LoopAll wraps to index 0; plain
//     off stops (ok=false, current position cleared) — matching
//     playNextSong()'s stop-at-end behaviour.
func (q *Queue) Advance() (Item, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.advanceLocked(false)
}

// AdvanceAfterFailure skips an unplayable item even in repeat-one mode.
func (q *Queue) AdvanceAfterFailure() (Item, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.advanceLocked(true)
}

func (q *Queue) advanceLocked(failed bool) (Item, bool) {
	if len(q.items) == 0 {
		return Item{}, false
	}

	if q.loopMode == LoopOne && !failed {
		return q.currentItemLocked()
	}

	next := q.index + 1
	if next >= len(q.items) {
		if q.loopMode == LoopAll {
			next = 0
		} else {
			q.index = -1
			return Item{}, false
		}
	}
	q.index = next
	return q.currentItemLocked()
}

// Previous moves to the previous item, wrapping to the last item when
// already at index 0. Unlike Advance, loop mode (including LoopOne) has no
// effect here — this matches playPrevSong(), which always steps back
// regardless of the loop setting.
func (q *Queue) Previous() (Item, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.items) == 0 {
		return Item{}, false
	}

	prev := q.index - 1
	if prev < 0 {
		prev = len(q.items) - 1
	}
	q.index = prev
	return q.currentItemLocked()
}

// JumpTo moves directly to the given index in the current (possibly
// shuffled) order. An out-of-range index leaves the queue position
// unchanged and returns ok=false.
func (q *Queue) JumpTo(index int) (Item, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if index < 0 || index >= len(q.items) {
		return Item{}, false
	}
	q.index = index
	return q.currentItemLocked()
}

// SetShuffle enables or disables shuffle, matching toggleShuffle():
//   - enabling: reshuffles from the original (unshuffled) order with the
//     current item pinned to the front (new index 0); if there is no
//     current item, the position becomes empty (-1).
//   - disabling: restores the original order and relocates the current item
//     within it by ID; if the current item is no longer present, the
//     position becomes empty (-1).
func (q *Queue) SetShuffle(shuffled bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if shuffled == q.shuffled {
		return
	}

	current, hasCurrent := q.currentItemLocked()
	currentOrigin := -1
	if hasCurrent && q.index < len(q.origin) {
		currentOrigin = q.origin[q.index]
	}
	q.shuffled = shuffled

	if shuffled {
		pinIndex := -1
		if hasCurrent {
			pinIndex = q.findOriginalLocked(current, currentOrigin)
		}
		q.items, q.origin = shuffledFrom(q.original, pinIndex, q.shuffle)
		if hasCurrent && len(q.items) > 0 {
			q.index = 0
		} else {
			q.index = -1
		}
		return
	}

	q.items = cloneItems(q.original)
	q.origin = identityOrigins(len(q.items))
	q.index = -1
	if hasCurrent {
		if idx := q.findOriginalLocked(current, currentOrigin); idx >= 0 {
			q.index = idx
		}
	}
}

// Snapshot returns a read-only copy of the current queue state, suitable
// for emitting to the frontend or answering QueueGetState.
func (q *Queue) Snapshot() State {
	q.mu.Lock()
	defer q.mu.Unlock()
	return State{
		Items:    cloneItems(q.items),
		Index:    q.index,
		Shuffled: q.shuffled,
		LoopMode: q.loopMode,
		Active:   q.active,
	}
}

// ReplaceCurrentItem installs a downloaded song only if it is still current.
// The original order is updated too, so toggling shuffle retains the local song.
func (q *Queue) ReplaceCurrentItem(expected, replacement Item) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	current, ok := q.currentItemLocked()
	if !ok || current != expected {
		return false
	}
	q.items[q.index] = replacement
	for i, item := range q.original {
		if item == expected {
			q.original[i] = replacement
			break
		}
	}
	return true
}

// ClearCurrent stops the queue without discarding its items or loop settings.
func (q *Queue) ClearCurrent() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.index = -1
}
