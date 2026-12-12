package tui

import (
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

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

func clickAt(m Model, x, y int) (Model, tea.Cmd) {
	next, cmd := m.Update(tea.MouseMsg{
		X:      x,
		Y:      y,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	return next.(Model), cmd
}

func findXZone(t *testing.T, zones []xZone, id string) xZone {
	t.Helper()
	for _, z := range zones {
		if z.id == id {
			return z
		}
	}
	t.Fatalf("missing xZone %q in %+v", id, zones)
	return xZone{}
}

func findRectZone(t *testing.T, zones []rectZone, id string) rectZone {
	t.Helper()
	for _, z := range zones {
		if z.id == id {
			return z
		}
	}
	t.Fatalf("missing rectZone %q in %+v", id, zones)
	return rectZone{}
}

func TestMouseAndTouchClicksAcrossUI(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	ply := &stubPlayer{volume: 80}
	m := NewModel(catalog.NewClient(), ply, Options{})
	nextM, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 28})
	m = nextM.(Model)

	m.queue.PlaySingle(catalog.Track{ID: "t1", VideoID: "t1", Kind: "song", Title: "Heer", Artist: "Afusic", Seconds: 200, Available: true})
	m.queue.Enqueue(catalog.Track{ID: "t2", VideoID: "t2", Kind: "song", Title: "Second", Artist: "Singer", Seconds: 180, Available: true}, false)
	m.status = player.Status{Playing: true, Position: 10, Duration: 200}
	m.lyrics = catalog.LyricsResult{
		Source: "Synced",
		Lines: []catalog.LyricLine{
			{Start: 0, End: 5000, Text: "Line 1"},
			{Start: 50000, End: 60000, Text: "Line 2"},
		},
	}

	// 1. Header tab click: Search tab -> switches to TabSearch
	_, hdrZones := m.headerLayout()
	zSearch := findXZone(t, hdrZones, "tab:1")
	m, _ = clickAt(m, zSearch.x0+1, 0)
	if m.tab != TabSearch {
		t.Fatalf("expected clicking Search tab to set TabSearch, got %v", m.tab)
	}

	// 2. Search filter chip click: Albums (filter:1)
	subBar, subZones := m.subBarLayout()
	lm := m.computeLayout(subBar)
	zFilter := findRectZone(t, subZones, "filter:1")
	m, _ = clickAt(m, zFilter.x0+1, zFilter.y)
	if m.searchFilter != 1 {
		t.Fatalf("expected filter click to select searchFilter=1, got %d", m.searchFilter)
	}

	// 3. Player card controls: Play/Pause, Autoplay, Shuffle, Progress seek
	_, pZones, barX0, barW := m.playerLayout()
	zPlay := findXZone(t, pZones, "play")
	wasPaused := ply.paused
	m, _ = clickAt(m, zPlay.x0, lm.playerY+1)
	if ply.paused == wasPaused {
		t.Fatalf("expected clicking player ▶/⏸ button to toggle pause")
	}

	zVol := findXZone(t, pZones, "vol")
	m, _ = clickAt(m, zVol.x0+1, lm.playerY+1)
	if !m.muted {
		t.Fatalf("expected clicking VOL indicator to toggle mute on")
	}
	m, _ = clickAt(m, zVol.x0+1, lm.playerY+1)
	if m.muted {
		t.Fatalf("expected clicking VOL indicator again to unmute")
	}
	zAuto := findXZone(t, pZones, "auto")
	m, _ = clickAt(m, zAuto.x0+1, lm.playerY+1)
	if m.autoplay {
		t.Fatalf("expected clicking [AUTO] badge to toggle autoplay off")
	}

	// Click middle of progress bar -> seeks near 50% of 200s = ~100s
	midBarX := barX0 + barW/2
	m, _ = clickAt(m, midBarX, lm.playerY+2)
	if m.status.Position < 80 || m.status.Position > 120 {
		t.Fatalf("expected clicking middle of progress bar to seek near ~100s, got %.1fs", m.status.Position)
	}

	// 4. Footer button click: vol-down (-) and focus (Tab)
	_, fZones := m.footerLayout()
	zVolDown := findXZone(t, fZones, "vol-down")
	m, _ = clickAt(m, zVolDown.x0, lm.footerY)
	if m.volume != 75 {
		t.Fatalf("expected clicking footer '-' to reduce volume to 75, got %.0f", m.volume)
	}

	zFocus := findXZone(t, fZones, "focus")
	m, _ = clickAt(m, zFocus.x0+1, lm.footerY)
	if !m.focusQueue {
		t.Fatalf("expected clicking footer Tab Focus to focus Queue")
	}

	// 5. Header Help button opens & click dismisses (clear transient toast first)
	m.toastText = ""
	_, hdrZones = m.headerLayout()
	zHelp := findXZone(t, hdrZones, "right:help")
	m, _ = clickAt(m, zHelp.x0+1, 0)
	if !m.showHelp {
		t.Fatalf("expected clicking ? Help in header to open help modal")
	}
	m, _ = clickAt(m, 10, 10)
	if m.showHelp {
		t.Fatalf("expected clicking help modal to close help")
	}

	// 6. Lyrics tab click seeks to synced line timestamp
	_, hdrZones = m.headerLayout()
	zLyrics := findXZone(t, hdrZones, "tab:3")
	m, _ = clickAt(m, zLyrics.x0+1, 0)
	if m.tab != TabLyrics {
		t.Fatalf("expected clicking Lyrics tab to set TabLyrics, got %v", m.tab)
	}
	subBar, _ = m.subBarLayout()
	lm = m.computeLayout(subBar)
	mainInnerW := max(16, lm.mainOuterW-4)
	headLines, _, _, _, _, _ := m.lyricsWindow(mainInnerW, lm.paneInnerH)
	lyricY := lm.bodyY + 1 + headLines + 1 // second line (Start: 50000ms = 50s)
	m, _ = clickAt(m, 10, lyricY)
	if m.status.Position != 50 {
		t.Fatalf("expected clicking second lyric line to seek to 50s, got %.1fs", m.status.Position)
	}

	// 7. Queue pane item click plays second track (index 1)
	m.queueCursor = 0
	queueInnerW := max(16, lm.queueOuterW-4)
	headQ, _, _, _, _, twoLine, _ := m.queueListWindow(queueInnerW, lm.paneInnerH)
	qRowY := lm.bodyY + 1 + headQ
	if twoLine {
		qRowY += 2
	} else {
		qRowY += 1
	}
	m, _ = clickAt(m, lm.mainOuterW+4, qRowY)
	if m.queue.Index != 1 {
		t.Fatalf("expected clicking second queue item to switch queue.Index to 1, got %d", m.queue.Index)
	}
}

func TestSettingsModalThemesAndPersistence(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgDir)
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	// Verify expected theme families exist: Default + 4 Catppuccin + Tokyo Night + Dracula + extras.
	required := []string{
		"resona",
		"catppuccin-mocha",
		"catppuccin-macchiato",
		"catppuccin-frappe",
		"catppuccin-latte",
		"tokyo-night",
		"dracula",
	}
	for _, id := range required {
		got, idx := ThemeByID(id)
		if got.ID != id || Themes[idx].ID != id {
			t.Fatalf("missing required theme %q", id)
		}
	}
	if len(Themes) < 10 {
		t.Fatalf("expected extra curated themes beyond the requested set, got %d", len(Themes))
	}

	m := NewModel(catalog.NewClient(), &stubPlayer{volume: 80}, Options{})
	nextM, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 28})
	m = nextM.(Model)

	// Open Settings via header button click
	_, hdrZones := m.headerLayout()
	zSet := findXZone(t, hdrZones, "right:settings")
	m, _ = clickAt(m, zSet.x0+1, 0)
	if !m.showSettings {
		t.Fatalf("expected clicking Settings header button to open settings modal")
	}

	view := m.View()
	if lipgloss.Height(view) != 28 {
		t.Fatalf("expected settings modal view height 28, got %d", lipgloss.Height(view))
	}
	for i, ln := range strings.Split(view, "\n") {
		if lw := lipgloss.Width(ln); lw > 120 {
			t.Fatalf("settings modal line %d width %d > 120", i, lw)
		}
	}

	// Click Catppuccin Latte (index 4 in Themes) inside the modal
	boxX0, boxY0, _, _, _, start, _ := m.settingsMetrics()
	latteRow := 4
	m, _ = clickAt(m, boxX0+6, boxY0+4+(latteRow-start))
	if m.styles.Theme.ID != "catppuccin-latte" || !m.styles.Theme.IsLight {
		t.Fatalf("expected clicking Catppuccin Latte row to activate light theme, got %+v", m.styles.Theme.ID)
	}

	// Switch to General tab via Tab key and back via '1' key without scrolling past all themes
	nextM, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = nextM.(Model)
	if m.settingsTab != 1 || m.settingsTotalRows() != 6 {
		t.Fatalf("expected Tab in settings to switch to General tab (6 rows), got tab=%d rows=%d", m.settingsTab, m.settingsTotalRows())
	}
	nextM, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'1'}})
	m = nextM.(Model)
	if m.settingsTab != 0 {
		t.Fatalf("expected '1' in settings to switch back to Themes tab, got %d", m.settingsTab)
	}

	// Reload fresh model and confirm theme persisted
	reloaded := NewModel(catalog.NewClient(), &stubPlayer{volume: 80}, Options{})
	if reloaded.styles.Theme.ID != "catppuccin-latte" {
		t.Fatalf("expected persisted theme catppuccin-latte across restart, got %q", reloaded.styles.Theme.ID)
	}

	// Switch to Tokyo Night by keyboard navigation down twice, then close with Esc
	nextM, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = nextM.(Model)
	if m.styles.Theme.ID != "tokyo-night" {
		t.Fatalf("expected KeyDown in settings to switch live to tokyo-night, got %q", m.styles.Theme.ID)
	}
	nextM, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = nextM.(Model)
	if m.showSettings {
		t.Fatalf("expected Esc to close settings modal")
	}
}

func TestAlbumArtRenderingAndSettingsToggle(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	// Build a smooth synthetic landscape 16:9 image with black letterbox bars + colorful square artwork center.
	src := image.NewRGBA(image.Rect(0, 0, 160, 90))
	for y := 0; y < 90; y++ {
		for x := 0; x < 160; x++ {
			if y < 12 || y >= 78 {
				src.Set(x, y, color.RGBA{2, 2, 2, 255})
			} else {
				src.Set(x, y, color.RGBA{uint8(x * 255 / 160), uint8(y * 255 / 90), 210, 255})
			}
		}
	}

	th := Themes[0]
	// Seam-free GPU half-blocks mode (default in text-only terminals like GNOME Console kgx)
	// renders edge-to-edge without vertical Cairo seams or hollow border moats.
	t.Setenv("RESONA_KITTY_ART", "0")
	artLines := renderRoundedArt(src, 14, 7, th, th.Bg)
	if len(artLines) != 7 {
		t.Fatalf("expected 7 half-block art rows, got %d", len(artLines))
	}
	for i, ln := range artLines {
		if gotW := ansi.StringWidth(ln); gotW != 14 {
			t.Fatalf("art row %d expected display width 14, got %d", i, gotW)
		}
		if !strings.Contains(ln, "48;2;") {
			t.Fatalf("expected TrueColor ANSI pixel art in row %d", i)
		}
	}

	// Smooth Cover mode renders a pure zero-pixelation vector album sleeve card.
	smoothLines := renderSmoothPaletteCover(src, 14, 7, th, th.Bg)
	if len(smoothLines) != 7 || !strings.Contains(ansi.Strip(strings.Join(smoothLines, "\n")), "◉") {
		t.Fatalf("expected crisp vector vinyl emblem inside Smooth Cover card")
	}
	for i, ln := range smoothLines {
		if gotW := ansi.StringWidth(ln); gotW != 14 {
			t.Fatalf("smooth art row %d expected display width 14, got %d", i, gotW)
		}
	}

	// Verify squareArtCols calibrates to ~2.18:1 monospace cell aspect ratio (no vertical stretch).
	if got := squareArtCols(10); got != 22 {
		t.Fatalf("expected squareArtCols(10)=22 for 1:1 square aspect ratio, got %d", got)
	}
	if got := squareArtCols(5); got != 11 {
		t.Fatalf("expected squareArtCols(5)=11 for 1:1 square aspect ratio, got %d", got)
	}

	// Optional Octants mode (RESONA_ART_GLYPHS=octant) renders cleanly within exact bounds.
	t.Setenv("RESONA_ART_GLYPHS", "octant")
	octLines := renderOctantCard(src, 16, 8, th, th.Bg)
	if len(octLines) != 8 || !strings.Contains(ansi.Strip(octLines[0]), "╭") {
		t.Fatalf("expected 8 octant art rows inside crisp rounded card")
	}
	for i, ln := range artLines {
		if gotW := ansi.StringWidth(ln); gotW != 14 {
			t.Fatalf("art row %d expected display width 14, got %d", i, gotW)
		}
		if !strings.Contains(ln, "48;2;") {
			t.Fatalf("expected TrueColor ANSI pixel art in row %d", i)
		}
	}

	// Verify model stores art, renders clean bounds on Home (Queue panel art) and Lyrics (Hero art), and persists Album Art toggle.
	m := NewModel(catalog.NewClient(), &stubPlayer{volume: 80}, Options{})
	nextM, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 28})
	m = nextM.(Model)
	m.queue.PlaySingle(catalog.Track{ID: "art1", VideoID: "art1", Kind: "song", Title: "Heer", Artist: "Afusic", Album: "Singles", Seconds: 196, Available: true})
	m.art.SetImage("art1", src)

	for _, tab := range []Tab{TabHome, TabLyrics} {
		m.tab = tab
		view := m.View()
		if lipgloss.Height(view) != 28 {
			t.Fatalf("tab %v expected height 28, got %d", tab, lipgloss.Height(view))
		}
		for r, ln := range strings.Split(view, "\n") {
			if lipgloss.Width(ln) > 120 {
				t.Fatalf("tab %v line %d exceeded 120 cols: %d", tab, r, lipgloss.Width(ln))
			}
		}
		if !strings.Contains(view, "48;2;") {
			t.Fatalf("expected TrueColor album art on tab %v", tab)
		}
	}

	// Open Settings, click General tab directly, cycle Album Art mode (Auto -> Smooth -> Blocks -> Off), verify persistence across NewModel
	m.openSettings()
	boxX0, boxY0, _, _, _, _, _ := m.settingsMetrics()
	m, _ = clickAt(m, boxX0+15, boxY0+2) // "2 General" tab
	if m.settingsTab != 1 {
		t.Fatalf("expected clicking 2 General tab in settings to switch to tab 1, got %d", m.settingsTab)
	}
	expectedCycle := []ArtMode{ArtSmooth, ArtBlocks, ArtOff}
	for _, want := range expectedCycle {
		m, _ = clickAt(m, boxX0+6, boxY0+4) // Row 0 in General tab: Album Art
		if m.artMode != want {
			t.Fatalf("expected clicking Album Art row to cycle to %q, got %q", want, m.artMode)
		}
	}
	reloaded := NewModel(catalog.NewClient(), &stubPlayer{volume: 80}, Options{})
	if reloaded.artMode != ArtOff {
		t.Fatalf("expected Album Art mode %q to persist across restart, got %q", ArtOff, reloaded.artMode)
	}
}

func TestUrduRTLDualPaneIsolation(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	m := NewModel(catalog.NewClient(), &stubPlayer{volume: 80}, Options{InitialTab: TabLyrics})
	nextM, _ := m.Update(tea.WindowSizeMsg{Width: 140, Height: 28})
	m = nextM.(Model)
	m.queue.PlaySingle(catalog.Track{ID: "u1", VideoID: "u1", Kind: "song", Title: "Alfaaz", Artist: "Hamza Malik, Zain Zohaib", Seconds: 185, Available: true})
	m.queue.AppendAutoplay([]catalog.Track{
		{ID: "u2", VideoID: "u2", Kind: "song", Title: "Heer", Artist: "Afusic", Seconds: 196, Available: true},
		{ID: "u3", VideoID: "u3", Kind: "song", Title: "Pal Pal", Artist: "Afusic", Seconds: 190, Available: true},
		{ID: "u4", VideoID: "u4", Kind: "song", Title: "Paro", Artist: "Aditya Rikhari", Seconds: 170, Available: true},
	})
	m.lyrics = catalog.LyricsResult{
		Source: "Synced",
		Lines: []catalog.LyricLine{
			{Start: 0, End: 5000, Text: "پتا نہیں چلا، ہم بدل گئے"},
			{Start: 5000, End: 10000, Text: "تیرے دیدار سے پہلے"},
			{Start: 10000, End: 15000, Text: "الفاظ ہی نہیں ہیں"},
		},
	}

	view := m.View()
	if lipgloss.Height(view) != 28 {
		t.Fatalf("expected height 28, got %d", lipgloss.Height(view))
	}
	for i, ln := range strings.Split(view, "\n") {
		if lipgloss.Width(ln) > 140 {
			t.Fatalf("line %d exceeded 140 cols: %d", i, lipgloss.Width(ln))
		}
		if containsRTL(ln) {
			stripped := ansi.Strip(ln)
			if !strings.Contains(stripped, "ˑ") {
				t.Fatalf("expected RTL line %d to contain LTR Bidi isolation guard: %q", i, stripped)
			}
		}
	}
}

func TestPlayerOnlyFocusViewAndLyricsSwitch(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	ply := &stubPlayer{volume: 80}
	m := NewModel(catalog.NewClient(), ply, Options{})
	nextM, _ := m.Update(tea.WindowSizeMsg{Width: 110, Height: 26})
	m = nextM.(Model)
	m.queue.PlaySingle(catalog.Track{ID: "p1", VideoID: "p1", Kind: "song", Title: "Midnight signal", Artist: "Resonac", Album: "Midnight signal", Seconds: 222, Available: true})
	m.status = player.Status{Playing: true, Position: 84, Duration: 222}

	// Open Player-Only view via 'v' key
	nextM, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	m = nextM.(Model)
	if !m.playerOnly {
		t.Fatalf("expected 'v' key to enter Player-Only view")
	}

	// Populate synced lyrics and verify Player-Only split panel renders Lyrics, supports click-to-seek,
	// wheel-scroll unfollow, and isolates Urdu RTL lines cleanly next to the art column.
	m.lyrics = catalog.LyricsResult{
		Source: "Synced",
		Lines: []catalog.LyricLine{
			{Start: 0, End: 40000, Text: "پتا نہیں چلا، ہم بدل گئے"},
			{Start: 40000, End: 95000, Text: "تیرے دیدار سے پہلے"},
			{Start: 95000, End: 145000, Text: "الفاظ ہی نہیں ہیں"},
		},
	}

	for _, sz := range [][2]int{{72, 20}, {96, 26}, {140, 36}} {
		nextM, _ = m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		m = nextM.(Model)
		view := m.View()
		if gotH := lipgloss.Height(view); gotH != sz[1] {
			t.Fatalf("size %dx%d expected height %d, got %d", sz[0], sz[1], sz[1], gotH)
		}
		for r, ln := range strings.Split(view, "\n") {
			if lw := lipgloss.Width(ln); lw > sz[0] {
				t.Fatalf("size %dx%d line %d exceeded width: %d", sz[0], sz[1], r, lw)
			}
			if containsRTL(ln) {
				stripped := ansi.Strip(ln)
				if !strings.Contains(stripped, "ˑ") {
					t.Fatalf("size %dx%d RTL line %d missing Bidi isolation guard: %q", sz[0], sz[1], r, stripped)
				}
			}
		}
		if !strings.Contains(view, "NOW PLAYING") || !strings.Contains(view, "Midnight signal") {
			t.Fatalf("expected Player-Only view to render Now Playing metadata at %dx%d", sz[0], sz[1])
		}
		if sz[0] >= 80 && !strings.Contains(view, "LYRICS") {
			t.Fatalf("expected wide Player-Only view (%dx%d) to render right-hand LYRICS column", sz[0], sz[1])
		}
	}

	// Click play/pause pill, seek bar, and a synced lyric line in Player-Only view
	_, zones, barY, barX0, barW, splitX := m.playerOnlyLayout()
	if splitX <= 0 {
		t.Fatalf("expected positive splitX on wide Player-Only layout, got %d", splitX)
	}
	zPlay := findRectZone(t, zones, "play")
	wasPaused := ply.paused
	m, _ = clickAt(m, zPlay.x0+1, zPlay.y)
	if ply.paused == wasPaused {
		t.Fatalf("expected clicking play pill in Player-Only view to toggle pause")
	}
	m, _ = clickAt(m, barX0+barW/2, barY)
	if m.status.Position < 90 || m.status.Position > 130 {
		t.Fatalf("expected clicking middle of Player-Only seek bar to seek near ~111s, got %.1fs", m.status.Position)
	}
	zLyric2 := findRectZone(t, zones, "seek-lyric:2")
	m, _ = clickAt(m, zLyric2.x0+1, zLyric2.y)
	if m.status.Position < 90 || m.status.Position > 100 {
		t.Fatalf("expected clicking lyric line 2 in Player-Only view to seek to ~95s, got %.1fs", m.status.Position)
	}

	// Wheel down in the right Lyrics column toggles follow off cleanly
	nextM, _ = m.Update(tea.MouseMsg{X: splitX + 4, Y: 8, Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	m = nextM.(Model)
	if m.lyricsFollow {
		t.Fatalf("expected scrolling right Lyrics column in Player-Only view to disable lyricsFollow")
	}

	// Pressing '4' from Player-Only view opens Lyrics directly
	nextM, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'4'}})
	m = nextM.(Model)
	if m.playerOnly || m.tab != TabLyrics {
		t.Fatalf("expected pressing '4' in Player-Only view to exit to TabLyrics, got playerOnly=%v tab=%v", m.playerOnly, m.tab)
	}

	// Re-enter via 'v' then exit via [v] Full UI click
	nextM, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	m = nextM.(Model)
	_, zones, _, _, _, _ = m.playerOnlyLayout()
	zExit := findRectZone(t, zones, "exit")
	m, _ = clickAt(m, zExit.x0+1, zExit.y)
	if m.playerOnly {
		t.Fatalf("expected clicking [v] Full UI to exit Player-Only view")
	}
}

func TestDevanagariIndicWidthAndBounds(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	m := NewModel(catalog.NewClient(), &stubPlayer{volume: 80}, Options{})
	nextM, _ := m.Update(tea.WindowSizeMsg{Width: 148, Height: 27})
	m = nextM.(Model)
	m.queue.PlaySingle(catalog.Track{ID: "h1", VideoID: "h1", Kind: "song", Title: "Heer", Artist: "Afusic, AliSoomroMusic", Seconds: 196, Available: true})
	m.lyrics = catalog.LyricsResult{
		Source: "Synced",
		Lines: []catalog.LyricLine{
			{Start: 0, End: 5000, Text: "रख ले भरम"},
			{Start: 5000, End: 10000, Text: "मेरी दुनिया ख़त्म तेरे बाद"},
			{Start: 10000, End: 15000, Text: "मेरा साया तू"},
			{Start: 15000, End: 20000, Text: "हीर मैं तेरी मेरा रांझा तू"},
			{Start: 20000, End: 25000, Text: "देर न कर मेरे सर पे है इश्क़ सवार"},
		},
	}

	for _, playerOnly := range []bool{false, true} {
		m.playerOnly = playerOnly
		m.tab = TabLyrics
		view := m.View()
		lines := strings.Split(view, "\n")
		if len(lines) != 27 {
			t.Fatalf("playerOnly=%v expected 27 lines, got %d", playerOnly, len(lines))
		}
		for i, ln := range lines {
			if got := safeTermWidth(ln); got > 148 {
				t.Fatalf("playerOnly=%v line %d safeTermWidth=%d exceeded 148: %q", playerOnly, i, got, ansi.Strip(ln))
			}
		}
	}
}
