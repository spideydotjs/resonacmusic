package queue

import (
	"math/rand"

	"resonac/internal/catalog"
)

const (
	OriginManual     = "manual"
	OriginCollection = "collection"
	OriginAutoplay   = "autoplay"
)

type RepeatMode int

const (
	RepeatOff RepeatMode = iota
	RepeatQueue
	RepeatTrack
)

func (r RepeatMode) String() string {
	switch r {
	case RepeatQueue:
		return "Queue"
	case RepeatTrack:
		return "Track"
	default:
		return "Off"
	}
}

type Queue struct {
	Items []catalog.Track
	Index int
	Token uint64
}

func New() *Queue {
	return &Queue{Index: -1}
}

func (q *Queue) Current() (catalog.Track, bool) {
	if q.Index < 0 || q.Index >= len(q.Items) {
		return catalog.Track{}, false
	}
	return q.Items[q.Index], true
}

func (q *Queue) Len() int {
	return len(q.Items)
}

func (q *Queue) PlaySingle(t catalog.Track) bool {
	if !t.Playable() {
		return false
	}
	t.QueueOrigin = OriginManual
	q.Items = []catalog.Track{t}
	q.Index = 0
	q.Token++
	return true
}

func (q *Queue) PlayCollection(items []catalog.Track, startIdx int) bool {
	if startIdx < 0 || startIdx >= len(items) || !items[startIdx].Playable() {
		return false
	}
	var filtered []catalog.Track
	actual := 0
	for i, it := range items {
		if !it.Playable() {
			continue
		}
		if i < startIdx {
			actual++
		}
		it.QueueOrigin = OriginCollection
		filtered = append(filtered, it)
	}
	if len(filtered) == 0 {
		return false
	}
	q.Items = filtered
	q.Index = actual
	q.Token++
	return true
}

func (q *Queue) ManualEnd() int {
	end := len(q.Items)
	floor := q.Index + 1
	if floor < 0 {
		floor = 0
	}
	for end > floor && q.Items[end-1].QueueOrigin == OriginAutoplay {
		end--
	}
	return end
}

func (q *Queue) Enqueue(t catalog.Track, playNext bool) bool {
	if !t.Playable() {
		return false
	}
	t.QueueOrigin = OriginManual
	at := q.ManualEnd()
	if playNext {
		at = q.Index + 1
		if at < 0 {
			at = 0
		}
		if at > len(q.Items) {
			at = len(q.Items)
		}
	}
	q.Items = append(q.Items, catalog.Track{})
	copy(q.Items[at+1:], q.Items[at:])
	q.Items[at] = t
	if q.Index < 0 {
		q.Index = 0
		q.Token++
	} else if at <= q.Index {
		q.Index++
	}
	return true
}

func (q *Queue) AppendAutoplay(items []catalog.Track) int {
	seen := make(map[string]struct{}, len(q.Items))
	for _, it := range q.Items {
		if it.ID != "" {
			seen[it.ID] = struct{}{}
		}
	}
	added := 0
	for _, it := range items {
		if !it.Playable() || it.ID == "" {
			continue
		}
		if _, exists := seen[it.ID]; exists {
			continue
		}
		seen[it.ID] = struct{}{}
		it.QueueOrigin = OriginAutoplay
		q.Items = append(q.Items, it)
		added++
	}
	return added
}

func (q *Queue) TrimAutoplay() int {
	floor := q.Index + 1
	if floor < 0 {
		floor = 0
	}
	end := len(q.Items)
	for end > floor && q.Items[end-1].QueueOrigin == OriginAutoplay {
		end--
	}
	removed := len(q.Items) - end
	if removed > 0 {
		q.Items = q.Items[:end]
	}
	return removed
}

func (q *Queue) Remove(idx int) (removedCurrent bool) {
	if idx < 0 || idx >= len(q.Items) {
		return false
	}
	q.Items = append(q.Items[:idx], q.Items[idx+1:]...)
	if idx == q.Index {
		removedCurrent = true
		if len(q.Items) == 0 {
			q.Index = -1
		} else if q.Index >= len(q.Items) {
			q.Index = len(q.Items) - 1
		}
		q.Token++
	} else if idx < q.Index {
		q.Index--
	}
	return removedCurrent
}

func (q *Queue) Move(from, to int) bool {
	if from < 0 || to < 0 || from >= len(q.Items) || to >= len(q.Items) || from == to {
		return false
	}
	item := q.Items[from]
	q.Items = append(q.Items[:from], q.Items[from+1:]...)
	q.Items = append(q.Items, catalog.Track{})
	copy(q.Items[to+1:], q.Items[to:])
	q.Items[to] = item
	switch {
	case q.Index == from:
		q.Index = to
	case from < q.Index && to >= q.Index:
		q.Index--
	case from > q.Index && to <= q.Index:
		q.Index++
	}
	return true
}

func (q *Queue) Clear() {
	q.Items = nil
	q.Index = -1
	q.Token++
}

func (q *Queue) PlayAt(idx int) bool {
	if idx < 0 || idx >= len(q.Items) {
		return false
	}
	q.Index = idx
	q.Token++
	return true
}

func (q *Queue) Next(shuffle bool, repeat RepeatMode) (advanced bool, replayCurrent bool) {
	if len(q.Items) == 0 {
		return false, false
	}
	if repeat == RepeatTrack && q.Index >= 0 {
		return true, true
	}
	if shuffle && len(q.Items) > 1 {
		next := q.Index
		for next == q.Index {
			next = rand.Intn(len(q.Items))
		}
		q.Index = next
		q.Token++
		return true, false
	}
	if q.Index+1 < len(q.Items) {
		q.Index++
		q.Token++
		return true, false
	}
	if repeat == RepeatQueue {
		q.Index = 0
		q.Token++
		return true, false
	}
	return false, false
}

func (q *Queue) Previous(posSec float64) (seekStart bool, moved bool) {
	if len(q.Items) == 0 {
		return false, false
	}
	if posSec > 3.0 {
		return true, false
	}
	if q.Index > 0 {
		q.Index--
		q.Token++
		return false, true
	}
	return true, false
}

func (q *Queue) NeedsPrefetch(autoplay bool, repeat RepeatMode) bool {
	if !autoplay || repeat != RepeatOff || q.Index < 0 || q.Index != len(q.Items)-1 {
		return false
	}
	cur, ok := q.Current()
	return ok && cur.VideoID != ""
}
