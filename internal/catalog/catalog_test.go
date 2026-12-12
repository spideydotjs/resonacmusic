package catalog

import (
	"context"
	"path/filepath"
	"testing"
)

func TestParseLRCAndActiveIndex(t *testing.T) {
	raw := "[00:01.00] First line\n[00:03.50] Second line\n[00:08.00] Third line"
	lines := ParseLRC(raw, 12000)
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines, got %d", len(lines))
	}
	if lines[0].Start != 1000 || lines[0].End != 3500 || lines[0].Text != "First line" {
		t.Fatalf("unexpected first line: %+v", lines[0])
	}
	if got := ActiveLyricIndex(lines, 500); got != -1 {
		t.Fatalf("expected -1 before first lyric, got %d", got)
	}
	if got := ActiveLyricIndex(lines, 2000); got != 0 {
		t.Fatalf("expected index 0 at 2s, got %d", got)
	}
	if got := ActiveLyricIndex(lines, 4000); got != 1 {
		t.Fatalf("expected index 1 at 4s, got %d", got)
	}
	if got := ActiveLyricIndex(lines, 13000); got != -1 {
		t.Fatalf("expected -1 after end, got %d", got)
	}
}

func TestClientWithCatalogFixture(t *testing.T) {
	fixture, err := filepath.Abs(filepath.Join("..", "..", "tests", "catalog_fixture.py"))
	if err != nil {
		t.Fatal(err)
	}
	client := &Client{Python: "python3", Helper: fixture}
	ctx := context.Background()

	sections, err := client.Home(ctx)
	if err != nil || len(sections) == 0 {
		t.Fatalf("Home failed: err=%v sections=%d", err, len(sections))
	}

	items, err := client.Search(ctx, "Heer", "songs", 10)
	if err != nil || len(items) != 10 {
		t.Fatalf("Search failed: err=%v count=%d", err, len(items))
	}

	radio, err := client.Radio(ctx, items[0])
	if err != nil || len(radio) != 4 {
		t.Fatalf("Radio failed: err=%v count=%d", err, len(radio))
	}
}
