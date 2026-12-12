package tui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"resonac/internal/catalog"
	"resonac/internal/player"
	"resonac/internal/queue"
)

type stubPlayer struct {
	loadedURL  string
	loadedFile string
	mediaTitle string
	paused     bool
	volume     float64
	lastError  string
}

func (s *stubPlayer) LoadFile(path string) error                            { s.loadedFile = path; return nil }
func (s *stubPlayer) LoadURL(url string, _ map[string]string) error         { s.loadedURL = url; return nil }
func (s *stubPlayer) SetMediaTitle(title string) error                      { s.mediaTitle = title; return nil }
func (s *stubPlayer) TogglePause() error                                    { s.paused = !s.paused; return nil }
func (s *stubPlayer) SetPaused(paused bool) error                           { s.paused = paused; return nil }
func (s *stubPlayer) Stop() error                                           { return nil }
func (s *stubPlayer) Seek(float64) error                                    { return nil }
func (s *stubPlayer) SeekTo(float64) error                                  { return nil }
func (s *stubPlayer) SetVolume(v float64) error                             { s.volume = v; return nil }
func (s *stubPlayer) SetSpeed(float64) error                                { return nil }
func (s *stubPlayer) Status() (player.Status, error) {
	errMsg := s.lastError
	s.lastError = ""
	return player.Status{Playing: !s.paused, Volume: s.volume, LastError: errMsg}, nil
}
func (s *stubPlayer) Close() error                                          { return nil }

func TestSearchPlaysSingleSongAndPopulatesRecommendations(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	fixture, err := filepath.Abs(filepath.Join("..", "..", "..", "tests", "catalog_fixture.py"))
	if err != nil {
		t.Fatal(err)
	}
	client := &catalog.Client{Python: "python3", Helper: fixture}
	ply := &stubPlayer{volume: 80}

	m := NewModel(client, ply, Options{InitialTab: TabSearch})
	m.searchItems = []catalog.Track{
		{ID: "00000000010", VideoID: "00000000010", Kind: "song", Title: "Heer", Artist: "Ali & Shjr", Available: true},
		{ID: "00000000011", VideoID: "00000000011", Kind: "song", Title: "Heer (Other)", Artist: "Other", Available: true},
	}

	nextModel, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nextModel.(Model)
	if cmd == nil {
		t.Fatal("expected commands after activating search result")
	}
	if m.queue.Len() != 1 {
		t.Fatalf("expected search activation to queue only the selected track, got %d", m.queue.Len())
	}
	cur, ok := m.queue.Current()
	if !ok || cur.ID != "00000000010" {
		t.Fatalf("unexpected current track: %+v", cur)
	}
	if ply.mediaTitle != "Heer — Ali & Shjr" {
		t.Fatalf("expected mediaTitle 'Heer — Ali & Shjr', got %q", ply.mediaTitle)
	}

	// Simulate radio returning recommendations
	nextModel, _ = m.Update(radioLoadedMsg{
		Token: m.queue.Token,
		Items: []catalog.Track{
			{ID: "00000000001", VideoID: "00000000001", Kind: "song", Title: "Chann Taara", Artist: "Ali Raza", Available: true},
			{ID: "00000000002", VideoID: "00000000002", Kind: "song", Title: "Majaal", Artist: "Tehseen", Available: true},
		},
	})
	m = nextModel.(Model)

	if m.queue.Len() != 3 {
		t.Fatalf("expected 3 tracks in queue with recommendations, got %d", m.queue.Len())
	}
	if m.queue.Items[1].QueueOrigin != queue.OriginAutoplay || m.queue.Items[1].ID != "00000000001" {
		t.Fatalf("expected autoplay recommendation at index 1, got %+v", m.queue.Items[1])
	}

	view := m.View()
	if !strings.Contains(view, "RESONA") || !strings.Contains(view, "Autoplay") || !strings.Contains(view, "Chann Taara") {
		t.Fatalf("expected rendered TUI to contain RESONA header and Autoplay recommendations, got:\n%s", view)
	}
}

func TestStreamErrorTriggersBufferFallbackThenErrorToast(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	fixture, err := filepath.Abs(filepath.Join("..", "..", "..", "tests", "catalog_fixture.py"))
	if err != nil {
		t.Fatal(err)
	}
	client := &catalog.Client{Python: "python3", Helper: fixture}
	ply := &stubPlayer{volume: 80}

	m := NewModel(client, ply, Options{InitialTab: TabSearch})
	m.searchItems = []catalog.Track{
		{ID: "00000000010", VideoID: "00000000010", Kind: "song", Title: "Heer", Artist: "Ali & Shjr", Available: true},
	}

	nextModel, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nextModel.(Model)
	m.resolving = false

	// First mpv load error triggers local buffer retry once for this token.
	ply.lastError = "loading failed"
	nextModel, cmd := m.Update(tickMsg(time.Now()))
	m = nextModel.(Model)
	if cmd == nil {
		t.Fatal("expected tick and buffer fallback commands on first stream error")
	}
	if !m.resolving || m.bufferedToken != m.queue.Token {
		t.Fatalf("expected buffer fallback to mark resolving and bufferedToken=%d, got resolving=%v bufferedToken=%d",
			m.queue.Token, m.resolving, m.bufferedToken)
	}

	// Simulate buffer failing or a second playback error: should display error toast.
	m.resolving = false
	ply.lastError = "decoder error"
	nextModel, _ = m.Update(tickMsg(time.Now()))
	m = nextModel.(Model)
	if !m.toastErr || !strings.Contains(m.toastText, "Audio error: decoder error") {
		t.Fatalf("expected Audio error toast on second failure, got toastErr=%v toastText=%q", m.toastErr, m.toastText)
	}

	// Verify resolve error in streamReadyMsg also triggers buffer fallback once per token.
	nextModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nextModel.(Model)
	track := m.searchItems[0]
	nextModel, cmd = m.Update(streamReadyMsg{Token: m.queue.Token, Track: track, Err: errFake})
	m = nextModel.(Model)
	if cmd == nil || m.bufferedToken != m.queue.Token || !m.resolving {
		t.Fatalf("expected resolve failure to trigger buffer fallback, got cmd=%v bufferedToken=%d resolving=%v", cmd != nil, m.bufferedToken, m.resolving)
	}
}

var errFake = &fakeErr{}

type fakeErr struct{}

func (*fakeErr) Error() string { return "resolve failed" }

func TestResponsiveLayoutBoundsAcrossSizes(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	fixture, err := filepath.Abs(filepath.Join("..", "..", "..", "tests", "catalog_fixture.py"))
	if err != nil {
		t.Fatal(err)
	}
	client := &catalog.Client{Python: "python3", Helper: fixture}
	ply := &stubPlayer{volume: 80}

	for _, tc := range []struct {
		name string
		w, h int
		tab  Tab
	}{
		{"narrow-search", 72, 22, TabSearch},
		{"medium-library", 96, 28, TabLibrary},
		{"wide-search", 160, 40, TabSearch},
		{"wide-home", 140, 36, TabHome},
		{"wide-lyrics", 150, 32, TabLyrics},
		{"narrow-lyrics", 72, 22, TabLyrics},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewModel(client, ply, Options{InitialTab: tc.tab})
			m.searchItems = []catalog.Track{
				{ID: "00000000010", VideoID: "00000000010", Kind: "song", Title: "A Very Long Song Title That Should Truncate Cleanly", Artist: "An Equally Long Artist Name", Duration: "4:11", Available: true},
			}
			m.queue.PlaySingle(m.searchItems[0])
			m.lyrics = catalog.LyricsResult{
				Source: "YouTube",
				Lines: []catalog.LyricLine{
					{Start: 0, End: 4000, Text: "सनम हर अपना लगे अनजान"},
					{Start: 4000, End: 8000, Text: "मेरा साया तू"},
					{Start: 8000, End: 12000, Text: "हीर मैं तेरी मेरा रांझा तू"},
					{Start: 12000, End: 16000, Text: "देर न कर मेरे सर पे है इश्क़ सवार"},
				},
			}

			nextModel, _ := m.Update(tea.WindowSizeMsg{Width: tc.w, Height: tc.h})
			m = nextModel.(Model)

			view := m.View()
			if gotH := lipgloss.Height(view); gotH != tc.h {
				t.Fatalf("expected total view height %d, got %d\n%s", tc.h, gotH, view)
			}
			for idx, line := range strings.Split(view, "\n") {
				if lw := lipgloss.Width(line); lw > tc.w {
					t.Fatalf("line %d exceeded width %d (got %d): %q", idx, tc.w, lw, line)
				}
			}
			if tc.tab == TabSearch {
				sub := m.renderSubBar()
				// 3 lines for search box + 1 line for single-row filter chips = 4 lines
				if sh := lipgloss.Height(sub); sh != 4 {
					t.Fatalf("expected compact 4-line Search subBar without staircase borders, got %d:\n%s", sh, sub)
				}
			}
		})
	}
}
