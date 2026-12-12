package queue

import (
	"testing"

	"resonac/internal/catalog"
)

func song(id string) catalog.Track {
	return catalog.Track{
		ID:        id,
		VideoID:   id,
		Kind:      "song",
		Title:     "Song " + id,
		Artist:    "Artist",
		Available: true,
	}
}

func TestSearchSingleAndAutoplayInsertionOrder(t *testing.T) {
	q := New()
	if !q.PlaySingle(song("heer")) {
		t.Fatal("PlaySingle failed")
	}
	if !q.NeedsPrefetch(true, RepeatOff) {
		t.Fatal("expected NeedsPrefetch=true on last track")
	}
	if added := q.AppendAutoplay([]catalog.Track{song("heer"), song("rec1"), song("rec2")}); added != 2 {
		t.Fatalf("expected 2 autoplay items added (seed deduplicated), got %d", added)
	}
	if !q.Enqueue(song("manual1"), false) {
		t.Fatal("Enqueue failed")
	}
	if q.Len() != 4 {
		t.Fatalf("expected 4 items, got %d", q.Len())
	}
	if q.Items[1].ID != "manual1" || q.Items[1].QueueOrigin != OriginManual {
		t.Fatalf("expected manual track before autoplay block, got %+v", q.Items[1])
	}
	if q.Items[2].ID != "rec1" || q.Items[2].QueueOrigin != OriginAutoplay {
		t.Fatalf("expected autoplay track after manual block, got %+v", q.Items[2])
	}
	if trimmed := q.TrimAutoplay(); trimmed != 2 {
		t.Fatalf("expected 2 trailing autoplay items trimmed, got %d", trimmed)
	}
	if q.Len() != 2 || q.Items[1].ID != "manual1" {
		t.Fatalf("unexpected queue after TrimAutoplay: %+v", q.Items)
	}
}
