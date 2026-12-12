package tui

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"resonac/internal/catalog"
	"resonac/internal/mpris"
	"resonac/internal/player"
	"resonac/internal/queue"
)

type Tab int

const (
	TabHome Tab = iota
	TabSearch
	TabLibrary
	TabLyrics
	TabQueue
)

type LibTab int

const (
	LibFavorites LibTab = iota
	LibHistory
	LibPlaylists
	LibLocal
)

var searchFilters = []string{"songs", "albums", "artists", "playlists", "videos"}

type listRow struct {
	Header bool
	Label  string
	Track  catalog.Track
	Index  int
}

type navSnapshot struct {
	Title string
	Items []catalog.Track
	Cursor int
	Kind  string
}

// Async tea.Msg types
type homeLoadedMsg struct {
	Sections []catalog.Section
	Err      error
}

type searchLoadedMsg struct {
	Query  string
	Filter string
	Items  []catalog.Track
	Err    error
}

type collectionLoadedMsg struct {
	Title string
	Items []catalog.Track
	Err   error
	Push  bool
}

type streamReadyMsg struct {
	Token  uint64
	Track  catalog.Track
	Stream catalog.StreamResult
	Err    error
}

type radioLoadedMsg struct {
	Token   uint64
	SeedID  string
	Items   []catalog.Track
	Advance bool
	Manual  bool
	Err     error
}

type lyricsLoadedMsg struct {
	Token  uint64
	Result catalog.LyricsResult
	Err    error
}

type tickMsg time.Time

type MPRISActionMsg struct {
	Action mpris.Action
}

type Model struct {
	client *catalog.Client
	player player.Player
	mpris  *mpris.Service
	queue  *queue.Queue
	lib    catalog.LibraryData
	styles Styles

	width  int
	height int

	tab          Tab
	libTab       LibTab
	focusQueue   bool
	playerOnly   bool
	showHelp     bool
	showSettings bool

	themeIdx       int
	settingsTab    int
	settingsCursor int

	searchInput  textinput.Model
	searchFilter int
	spinner      spinner.Model
	progress     progress.Model
	lyricsView   viewport.Model

	homeSections []catalog.Section
	searchItems  []catalog.Track
	searchQuery  string

	collectionTitle string
	collectionItems []catalog.Track
	inCollection    bool
	navStack        []navSnapshot

	cursor      int
	scroll      int
	queueCursor int
	queueScroll int

	artMode      ArtMode
	art          *artStore
	autoplay     bool
	shuffle      bool
	repeat       queue.RepeatMode
	volume       float64
	muted        bool
	prevVolume   float64
	quality        string
	loadingCount   int
	resolving      bool
	bufferedToken  uint64
	status         player.Status

	autoplayToken   uint64
	autoplayAdvance bool
	lyrics          catalog.LyricsResult
	lyricsToken     uint64
	lyricsFollow    bool
	lyricsScroll    int

	toastText string
	toastErr  bool
	toastTill time.Time

	initialTab   Tab
	initialQuery string
}

type Options struct {
	InitialTab   Tab
	InitialQuery string
	Quality      string
	MPRIS        *mpris.Service
}

func NewModel(client *catalog.Client, ply player.Player, opts Options) Model {
	saved := loadUserSettings()
	th, themeIdx := ThemeByID(saved.ThemeID)
	styles := NewStylesForTheme(th)

	ti := textinput.New()
	ti.Placeholder = "Search songs, albums, artists, playlists, or paste YouTube URL..."
	ti.CharLimit = 256
	ti.Prompt = "> "
	ti.Width = 60
	ti.PromptStyle = lipgloss.NewStyle().Foreground(th.Accent)
	ti.TextStyle = lipgloss.NewStyle().Foreground(th.Text)
	ti.PlaceholderStyle = lipgloss.NewStyle().Foreground(th.Muted)

	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = lipgloss.NewStyle().Foreground(th.Accent)

	pr := progress.New(
		progress.WithSolidFill(string(th.Accent)),
		progress.WithoutPercentage(),
	)
	pr.Full = '━'
	pr.Empty = '─'
	pr.EmptyColor = string(th.Border)

	vp := viewport.New(60, 12)

	q := queue.New()
	lib := catalog.LoadLibrary()

	quality := opts.Quality
	if quality == "" {
		quality = saved.Quality
	}
	if quality == "" {
		quality = "standard"
	}

	artMode := ParseArtMode(saved.ArtMode)
	if saved.ArtMode == "" && saved.ShowArt != nil && !*saved.ShowArt {
		artMode = ArtOff
	}

	m := Model{
		client:       client,
		player:       ply,
		mpris:        opts.MPRIS,
		queue:        q,
		lib:          lib,
		styles:       styles,
		themeIdx:     themeIdx,
		artMode:      artMode,
		art:          newArtStore(),
		tab:          opts.InitialTab,
		initialTab:   opts.InitialTab,
		initialQuery: strings.TrimSpace(opts.InitialQuery),
		searchInput:  ti,
		spinner:      sp,
		progress:     pr,
		lyricsView:   vp,
		autoplay:     true,
		lyricsFollow: true,
		volume:       80,
		prevVolume:   80,
		quality:      quality,
		width:        110,
		height:       34,
	}
	if m.initialQuery != "" {
		m.tab = TabSearch
		m.searchInput.SetValue(m.initialQuery)
		m.searchQuery = m.initialQuery
	}
	m.syncLayoutDimensions()
	return m
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.spinner.Tick, tickCmd()}
	if m.initialQuery != "" {
		m.loadingCount++
		cmds = append(cmds, m.cmdSearch(m.initialQuery, searchFilters[m.searchFilter]))
	} else {
		m.loadingCount++
		cmds = append(cmds, m.cmdHome())
	}
	return tea.Batch(cmds...)
}

func tickCmd() tea.Cmd {
	return tea.Tick(250*time.Millisecond, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func (m *Model) setToast(msg string, isErr bool) {
	m.toastText = msg
	m.toastErr = isErr
	m.toastTill = time.Now().Add(4 * time.Second)
}

func (m *Model) wideLayout() bool {
	return m.width >= 96
}

func (m *Model) syncLayoutDimensions() {
	innerW := max(16, m.width-8)
	m.searchInput.Width = innerW
	m.lyricsView.Width = max(24, m.mainPaneInnerWidth())
	m.lyricsView.Height = max(4, m.paneInnerHeight()-1)
	m.progress.Width = max(12, m.width-20)
}

func (m *Model) mainRows() []listRow {
	switch m.tab {
	case TabHome:
		if m.inCollection {
			return trackRows(m.collectionItems, false)
		}
		var rows []listRow
		for _, sec := range m.homeSections {
			if len(sec.Items) == 0 {
				continue
			}
			rows = append(rows, listRow{Header: true, Label: sec.Title})
			for _, item := range sec.Items {
				rows = append(rows, listRow{Track: item})
			}
		}
		return rows
	case TabSearch:
		if m.inCollection {
			return trackRows(m.collectionItems, false)
		}
		return trackRows(m.searchItems, false)
	case TabLibrary:
		if m.inCollection {
			return trackRows(m.collectionItems, false)
		}
		switch m.libTab {
		case LibFavorites:
			return trackRows(m.lib.Favorites, false)
		case LibHistory:
			return trackRows(m.lib.History, false)
		case LibPlaylists:
			rows := make([]listRow, 0, len(m.lib.Playlists))
			for _, p := range m.lib.Playlists {
				rows = append(rows, listRow{
					Track: catalog.Track{
						ID:     p.ID,
						Kind:   "local-playlist",
						Title:  p.Title,
						Artist: fmt.Sprintf("%d tracks", len(p.Tracks)),
					},
				})
			}
			return rows
		case LibLocal:
			return trackRows(m.lib.LocalTracks, false)
		}
	}
	return nil
}

func trackRows(items []catalog.Track, numbered bool) []listRow {
	rows := make([]listRow, 0, len(items))
	for i, it := range items {
		rows = append(rows, listRow{Track: it, Index: i})
	}
	_ = numbered
	return rows
}

func (m *Model) clampMainCursor() {
	rows := m.mainRows()
	if len(rows) == 0 {
		m.cursor = 0
		m.scroll = 0
		return
	}
	if m.cursor >= len(rows) {
		m.cursor = len(rows) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	if rows[m.cursor].Header {
		for i := m.cursor; i < len(rows); i++ {
			if !rows[i].Header {
				m.cursor = i
				return
			}
		}
		for i := m.cursor; i >= 0; i-- {
			if !rows[i].Header {
				m.cursor = i
				return
			}
		}
	}
}

func (m *Model) moveMainCursor(delta int) {
	rows := m.mainRows()
	if len(rows) == 0 {
		return
	}
	pos := m.cursor
	step := 1
	if delta < 0 {
		step = -1
		delta = -delta
	}
	for moved := 0; moved < delta; {
		next := pos + step
		if next < 0 || next >= len(rows) {
			break
		}
		pos = next
		if !rows[pos].Header {
			moved++
		}
	}
	if !rows[pos].Header {
		m.cursor = pos
	}
}

func (m *Model) selectedMainItem() (catalog.Track, int, []catalog.Track, bool) {
	rows := m.mainRows()
	if m.cursor < 0 || m.cursor >= len(rows) || rows[m.cursor].Header {
		return catalog.Track{}, -1, nil, false
	}
	selected := rows[m.cursor].Track
	var list []catalog.Track
	selectedIdx := -1
	for i, r := range rows {
		if r.Header {
			continue
		}
		if i == m.cursor {
			selectedIdx = len(list)
		}
		list = append(list, r.Track)
	}
	return selected, selectedIdx, list, true
}

func (m *Model) isSearchView() bool {
	return m.tab == TabSearch && !m.inCollection
}

func (m *Model) isLiked(id string) bool {
	if id == "" {
		return false
	}
	for _, f := range m.lib.Favorites {
		if f.ID == id {
			return true
		}
	}
	return false
}

func (m *Model) toggleLike(t catalog.Track) {
	if t.ID == "" {
		return
	}
	for i, f := range m.lib.Favorites {
		if f.ID == t.ID {
			m.lib.Favorites = append(m.lib.Favorites[:i], m.lib.Favorites[i+1:]...)
			_ = catalog.SaveLibrary(m.lib)
			m.setToast("Removed from liked songs", false)
			return
		}
	}
	m.lib.Favorites = append([]catalog.Track{t}, m.lib.Favorites...)
	_ = catalog.SaveLibrary(m.lib)
	m.setToast("Added to liked songs", false)
}

func (m *Model) recordHistory(t catalog.Track) {
	if t.ID == "" {
		return
	}
	filtered := make([]catalog.Track, 0, len(m.lib.History)+1)
	filtered = append(filtered, t)
	for _, old := range m.lib.History {
		if old.ID != t.ID {
			filtered = append(filtered, old)
		}
		if len(filtered) >= 200 {
			break
		}
	}
	m.lib.History = filtered
	_ = catalog.SaveLibrary(m.lib)
}

func (m *Model) activateTrack(item catalog.Track, idx int, list []catalog.Track) tea.Cmd {
	if item.Kind == "local-playlist" {
		for _, p := range m.lib.Playlists {
			if p.ID == item.ID {
				m.navStack = append(m.navStack, navSnapshot{
					Title:  m.collectionTitle,
					Items:  m.collectionItems,
					Cursor: m.cursor,
				})
				m.inCollection = true
				m.collectionTitle = p.Title
				m.collectionItems = p.Tracks
				m.cursor = 0
				m.scroll = 0
				return nil
			}
		}
		return nil
	}
	if !item.Playable() {
		m.loadingCount++
		switch item.Kind {
		case "album":
			return m.cmdOpenAlbum(item)
		case "artist":
			return m.cmdOpenArtist(item)
		default:
			return m.cmdOpenPlaylist(item)
		}
	}

	// Search results are independent hits; play ONLY the chosen track so
	// recommendations fill Up Next instead of unrelated search matches.
	if m.isSearchView() || m.tab == TabHome && !m.inCollection {
		if !m.queue.PlaySingle(item) {
			return nil
		}
	} else {
		if !m.queue.PlayCollection(list, idx) {
			return nil
		}
	}
	return m.startCurrentPlayback()
}

func (m *Model) startCurrentPlayback() tea.Cmd {
	cur, ok := m.queue.Current()
	if !ok {
		return nil
	}
	m.resolving = true
	m.bufferedToken = 0
	m.autoplayAdvance = false
	m.lyrics = catalog.LyricsResult{}
	m.lyricsToken = m.queue.Token
	m.lyricsFollow = true
	m.lyricsScroll = 0
	m.recordHistory(cur)
	if m.player != nil {
		_ = m.player.SetMediaTitle(formatMediaTitle(cur))
	}
	m.syncMPRIS()

	cmds := []tea.Cmd{m.cmdResolveAndPlay(m.queue.Token, cur)}
	if m.artMode != ArtOff {
		cmds = append(cmds, m.cmdFetchArt(m.queue.Token, cur))
	}
	if cur.VideoID != "" {
		cmds = append(cmds, m.cmdFetchLyrics(m.queue.Token, cur))
	}
	if cmd := m.maybePrefetchAutoplay(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

func (m *Model) maybePrefetchAutoplay() tea.Cmd {
	if !m.queue.NeedsPrefetch(m.autoplay, m.repeat) {
		return nil
	}
	if m.autoplayToken == m.queue.Token {
		return nil
	}
	cur, ok := m.queue.Current()
	if !ok {
		return nil
	}
	m.autoplayToken = m.queue.Token
	m.loadingCount++
	return m.cmdRadio(m.queue.Token, cur, false, false)
}

func (m *Model) advanceNext() tea.Cmd {
	if advanced, replay := m.queue.Next(m.shuffle, m.repeat); advanced {
		if replay {
			return m.startCurrentPlayback()
		}
		return m.startCurrentPlayback()
	}
	if m.autoplay {
		cur, ok := m.queue.Current()
		if ok && cur.VideoID != "" {
			if m.autoplayToken == m.queue.Token && m.loadingCount > 0 {
				m.autoplayAdvance = true
				m.resolving = true
				return nil
			}
			m.autoplayToken = m.queue.Token
			m.autoplayAdvance = true
			m.resolving = true
			m.loadingCount++
			return m.cmdRadio(m.queue.Token, cur, true, false)
		}
	}
	if m.player != nil {
		_ = m.player.SetPaused(true)
	}
	return nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if !m.wideLayout() && m.focusQueue {
			m.tab = TabQueue
			m.focusQueue = false
		} else if m.wideLayout() && m.tab == TabQueue {
			m.tab = TabHome
			m.focusQueue = true
		}
		m.syncLayoutDimensions()
		m.refreshLyricsViewport()

	case tea.MouseMsg:
		if cmd := m.handleMouse(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		cmds = append(cmds, cmd)

	case tickMsg:
		if m.toastText != "" && time.Now().After(m.toastTill) {
			m.toastText = ""
		}
		if m.player != nil && m.queue.Len() > 0 {
			if st, err := m.player.Status(); err == nil {
				m.status = st
				if st.LastError != "" && !m.resolving {
					if cur, ok := m.queue.Current(); ok && cur.VideoID != "" && m.bufferedToken != m.queue.Token {
						m.bufferedToken = m.queue.Token
						m.resolving = true
						m.setToast("Retrying playback via local buffer...", false)
						cmds = append(cmds, m.cmdBufferAndPlay(m.queue.Token, cur))
					} else {
						m.setToast("Audio error: "+st.LastError, true)
					}
				} else if st.EOF && !m.resolving {
					if cmd := m.advanceNext(); cmd != nil {
						cmds = append(cmds, cmd)
					}
				}
				if m.tab == TabLyrics {
					m.refreshLyricsViewport()
				}
			}
		}
		cmds = append(cmds, tickCmd())

	case homeLoadedMsg:
		m.loadingCount = max(0, m.loadingCount-1)
		if msg.Err != nil {
			m.setToast(msg.Err.Error(), true)
		} else {
			m.homeSections = msg.Sections
			m.clampMainCursor()
		}

	case searchLoadedMsg:
		m.loadingCount = max(0, m.loadingCount-1)
		if msg.Err != nil {
			m.setToast(msg.Err.Error(), true)
		} else {
			m.searchQuery = msg.Query
			m.searchItems = msg.Items
			m.inCollection = false
			m.cursor = 0
			m.scroll = 0
		}

	case collectionLoadedMsg:
		m.loadingCount = max(0, m.loadingCount-1)
		if msg.Err != nil {
			m.setToast(msg.Err.Error(), true)
		} else {
			if msg.Push {
				m.navStack = append(m.navStack, navSnapshot{
					Title:  m.collectionTitle,
					Items:  m.collectionItems,
					Cursor: m.cursor,
				})
			}
			m.inCollection = true
			m.collectionTitle = msg.Title
			m.collectionItems = msg.Items
			m.cursor = 0
			m.scroll = 0
		}

	case streamReadyMsg:
		if msg.Token != m.queue.Token {
			break
		}
		if msg.Err != nil {
			if msg.Track.VideoID != "" && m.bufferedToken != m.queue.Token {
				m.bufferedToken = m.queue.Token
				m.resolving = true
				m.setToast("Retrying playback via local buffer...", false)
				cmds = append(cmds, m.cmdBufferAndPlay(m.queue.Token, msg.Track))
				break
			}
			m.resolving = false
			m.setToast("Playback failed: "+msg.Err.Error(), true)
			break
		}
		if m.player != nil {
			_ = m.player.SetMediaTitle(formatMediaTitle(msg.Track))
			var err error
			if msg.Stream.File != "" {
				err = m.player.LoadFile(msg.Stream.File)
			} else {
				err = m.player.LoadURL(msg.Stream.URL, msg.Stream.Headers)
			}
			if err != nil {
				if msg.Stream.File == "" && msg.Track.VideoID != "" && m.bufferedToken != m.queue.Token {
					m.bufferedToken = m.queue.Token
					m.resolving = true
					m.setToast("Retrying playback via local buffer...", false)
					cmds = append(cmds, m.cmdBufferAndPlay(m.queue.Token, msg.Track))
					break
				}
				m.resolving = false
				m.setToast("Audio error: "+err.Error(), true)
				break
			}
		}
		m.resolving = false

	case radioLoadedMsg:
		m.loadingCount = max(0, m.loadingCount-1)
		if msg.Token != m.queue.Token {
			break
		}
		advance := msg.Advance || m.autoplayAdvance
		m.autoplayAdvance = false
		if msg.Err != nil {
			if advance || msg.Manual {
				m.resolving = false
				m.setToast("Radio failed: "+msg.Err.Error(), true)
			}
			break
		}
		added := m.queue.AppendAutoplay(msg.Items)
		if msg.Manual && added > 0 {
			m.setToast(fmt.Sprintf("Radio started (%d tracks)", added), false)
		}
		if advance {
			m.resolving = false
			if advanced, _ := m.queue.Next(false, queue.RepeatOff); advanced {
				cmds = append(cmds, m.startCurrentPlayback())
			} else if m.player != nil {
				_ = m.player.SetPaused(true)
			}
		}

	case lyricsLoadedMsg:
		if msg.Token == m.lyricsToken && msg.Err == nil {
			m.lyrics = msg.Result
			m.refreshLyricsViewport()
		}

	case artLoadedMsg:
		if msg.Img != nil && m.art != nil {
			m.art.SetImage(msg.TrackID, msg.Img)
		}

	case MPRISActionMsg:
		if cmd := m.handleMPRISAction(msg.Action); cmd != nil {
			cmds = append(cmds, cmd)
		}

	case tea.KeyMsg:
		cmd := m.handleKey(msg)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	}

	m.syncLayoutDimensions()
	m.syncMPRIS()
	return m, tea.Batch(cmds...)
}

func (m *Model) handleKey(msg tea.KeyMsg) tea.Cmd {
	key := msg.String()
	if key == "ctrl+c" {
		return tea.Quit
	}

	if m.showHelp {
		if key == "?" || key == "esc" || key == "q" {
			m.showHelp = false
		}
		return nil
	}

	if m.showSettings {
		return m.handleSettingsKey(key)
	}

	// Search text input focus handling
	if m.searchInput.Focused() {
		switch key {
		case "esc":
			m.searchInput.Blur()
			return nil
		case "enter":
			q := strings.TrimSpace(m.searchInput.Value())
			m.searchInput.Blur()
			if q == "" {
				return nil
			}
			m.tab = TabSearch
			m.focusQueue = false
			m.loadingCount++
			if strings.HasPrefix(q, "https://") || strings.HasPrefix(q, "http://") {
				return m.cmdOpenLink(q)
			}
			return m.cmdSearch(q, searchFilters[m.searchFilter])
		case "tab":
			m.searchFilter = (m.searchFilter + 1) % len(searchFilters)
			if q := strings.TrimSpace(m.searchInput.Value()); q != "" {
				m.loadingCount++
				return m.cmdSearch(q, searchFilters[m.searchFilter])
			}
			return nil
		default:
			var cmd tea.Cmd
			m.searchInput, cmd = m.searchInput.Update(msg)
			return cmd
		}
	}

	switch key {
	case "q":
		return tea.Quit
	case "?":
		m.showHelp = true
		return nil
	case "o", "0":
		m.openSettings()
		return nil
	case "v":
		m.playerOnly = !m.playerOnly
		return nil
	case "/":
		m.playerOnly = false
		m.tab = TabSearch
		m.focusQueue = false
		m.inCollection = false
		m.searchInput.Focus()
		return textinput.Blink
	case "1":
		return m.switchTab(TabHome, false)
	case "2":
		return m.switchTab(TabSearch, m.searchInput.Value() == "")
	case "3":
		m.inCollection = false
		return m.switchTab(TabLibrary, false)
	case "4":
		return m.switchTab(TabLyrics, false)
	case "5":
		if m.wideLayout() {
			m.focusQueue = !m.focusQueue
			return nil
		}
		return m.switchTab(TabQueue, false)
	case "tab":
		return m.toggleFocusQueue()
	case "f":
		if m.tab == TabSearch && !m.inCollection {
			m.searchFilter = (m.searchFilter + 1) % len(searchFilters)
			if q := strings.TrimSpace(m.searchQuery); q != "" {
				m.loadingCount++
				return m.cmdSearch(q, searchFilters[m.searchFilter])
			}
		}
		return nil
	case "[":
		if m.tab == TabLibrary && !m.inCollection {
			m.libTab = (m.libTab + 3) % 4
			m.cursor = 0
			m.scroll = 0
		}
		return nil
	case "]":
		if m.tab == TabLibrary && !m.inCollection {
			m.libTab = (m.libTab + 1) % 4
			m.cursor = 0
			m.scroll = 0
		}
		return nil
	case "esc", "backspace":
		if m.playerOnly {
			m.playerOnly = false
			return nil
		}
		if m.inCollection {
			m.popCollection()
			return nil
		}
	case " ":
		m.togglePause()
		return nil
	case "n":
		return m.advanceNext()
	case "p":
		return m.previousTrack()
	case "left", ",":
		m.seekBy(-5)
		return nil
	case "right", ".":
		m.seekBy(5)
		return nil
	case "+", "=":
		m.changeVolume(5)
		return nil
	case "-", "_":
		m.changeVolume(-5)
		return nil
	case "m":
		m.toggleMute()
		return nil
	case "a":
		return m.toggleAutoplay()
	case "s":
		m.toggleShuffle()
		return nil
	case "r":
		return m.cycleRepeat()
	}

	// Queue-focused navigation & actions
	if !m.playerOnly && (m.focusQueue || m.tab == TabQueue) {
		switch key {
		case "up", "k":
			if m.queueCursor > 0 {
				m.queueCursor--
			}
		case "down", "j":
			if m.queueCursor+1 < m.queue.Len() {
				m.queueCursor++
			}
		case "enter":
			if m.queue.PlayAt(m.queueCursor) {
				return m.startCurrentPlayback()
			}
		case "d", "delete":
			if m.queueCursor >= 0 && m.queueCursor < m.queue.Len() {
				removedCur := m.queue.Remove(m.queueCursor)
				if m.queueCursor >= m.queue.Len() && m.queueCursor > 0 {
					m.queueCursor--
				}
				if removedCur {
					if m.queue.Len() == 0 {
						if m.player != nil {
							_ = m.player.Stop()
						}
					} else {
						return m.startCurrentPlayback()
					}
				}
				return m.maybePrefetchAutoplay()
			}
		case "K":
			if m.queue.Move(m.queueCursor, m.queueCursor-1) {
				m.queueCursor--
			}
		case "J":
			if m.queue.Move(m.queueCursor, m.queueCursor+1) {
				m.queueCursor++
			}
		case "c":
			m.queue.Clear()
			m.queueCursor = 0
			if m.player != nil {
				_ = m.player.Stop()
			}
			m.setToast("Queue cleared", false)
		}
		return nil
	}

	// Lyrics viewport scroll
	if m.tab == TabLyrics || m.playerOnly {
		switch key {
		case "up", "k":
			m.scrollLyrics(-1)
		case "down", "j":
			m.scrollLyrics(1)
		case "pgup":
			m.scrollLyrics(-8)
		case "pgdown":
			m.scrollLyrics(8)
		case "c", "enter":
			m.lyricsFollow = true
			m.setToast("Lyrics auto-follow on", false)
		}
		return nil
	}

	// Main list navigation & actions
	switch key {
	case "up", "k":
		m.moveMainCursor(-1)
	case "down", "j":
		m.moveMainCursor(1)
	case "pgup":
		m.moveMainCursor(-8)
	case "pgdown":
		m.moveMainCursor(8)
	case "enter":
		if item, idx, list, ok := m.selectedMainItem(); ok {
			return m.activateTrack(item, idx, list)
		}
	case "e":
		return m.enqueueSelected(false)
	case "N":
		return m.enqueueSelected(true)
	case "R":
		target, _, _, ok := m.selectedMainItem()
		if !ok || !target.Playable() {
			target, ok = m.queue.Current()
		}
		if ok && target.VideoID != "" {
			if m.queue.PlaySingle(target) {
				m.autoplayToken = m.queue.Token
				m.loadingCount++
				return tea.Batch(m.startCurrentPlayback(), m.cmdRadio(m.queue.Token, target, false, true))
			}
		}
	case "L":
		m.toggleLikeCurrentOrSelected()
	}
	return nil
}

func (m *Model) switchTab(t Tab, focusSearch bool) tea.Cmd {
	m.searchInput.Blur()
	m.playerOnly = false
	m.tab = t
	m.focusQueue = t == TabQueue
	switch t {
	case TabHome:
		m.clampMainCursor()
		if len(m.homeSections) == 0 {
			m.loadingCount++
			return m.cmdHome()
		}
	case TabSearch:
		m.clampMainCursor()
		if focusSearch {
			m.inCollection = false
			m.searchInput.Focus()
			return textinput.Blink
		}
	case TabLibrary:
		m.clampMainCursor()
	case TabLyrics:
		m.refreshLyricsViewport()
	}
	return nil
}

func (m *Model) toggleFocusQueue() tea.Cmd {
	if m.wideLayout() {
		m.focusQueue = !m.focusQueue
		return nil
	}
	next := (m.tab + 1) % 5
	return m.switchTab(next, false)
}

func (m *Model) popCollection() {
	if !m.inCollection {
		return
	}
	if len(m.navStack) > 0 {
		top := m.navStack[len(m.navStack)-1]
		m.navStack = m.navStack[:len(m.navStack)-1]
		m.collectionTitle = top.Title
		m.collectionItems = top.Items
		m.cursor = top.Cursor
		if len(top.Items) == 0 {
			m.inCollection = false
		}
	} else {
		m.inCollection = false
		m.cursor = 0
	}
	m.clampMainCursor()
}

func (m *Model) togglePause() {
	if m.player != nil && m.queue.Len() > 0 {
		_ = m.player.TogglePause()
	}
}

func (m *Model) previousTrack() tea.Cmd {
	seekStart, moved := m.queue.Previous(m.status.Position)
	if seekStart && m.player != nil {
		_ = m.player.SeekTo(0)
		m.status.Position = 0
		m.mpris.EmitSeeked(0)
	} else if moved {
		return m.startCurrentPlayback()
	}
	return nil
}

func (m *Model) seekBy(delta float64) {
	if m.player == nil {
		return
	}
	_ = m.player.Seek(delta)
	pos := maxF(0, m.status.Position+delta)
	if m.status.Duration > 0 && pos > m.status.Duration {
		pos = m.status.Duration
	}
	m.status.Position = pos
	m.mpris.EmitSeeked(pos)
}

func (m *Model) seekTo(pos float64) {
	if m.player == nil || m.queue.Len() == 0 {
		return
	}
	pos = maxF(0, pos)
	if dur := m.effectiveDuration(); dur > 0 && pos > dur {
		pos = dur
	}
	_ = m.player.SeekTo(pos)
	m.status.Position = pos
	m.mpris.EmitSeeked(pos)
}

func (m Model) effectiveDuration() float64 {
	if m.status.Duration > 0 {
		return m.status.Duration
	}
	if cur, ok := m.queue.Current(); ok && cur.Seconds > 0 {
		return float64(cur.Seconds)
	}
	return 0
}

func (m *Model) changeVolume(delta float64) {
	m.muted = false
	m.volume = minF(100, maxF(0, m.volume+delta))
	if m.player != nil {
		_ = m.player.SetVolume(m.volume)
	}
}

func (m *Model) toggleMute() {
	if m.muted {
		m.muted = false
		m.volume = m.prevVolume
	} else {
		m.muted = true
		m.prevVolume = m.volume
		m.volume = 0
	}
	if m.player != nil {
		_ = m.player.SetVolume(m.volume)
	}
}

func (m *Model) toggleAutoplay() tea.Cmd {
	m.autoplay = !m.autoplay
	if !m.autoplay {
		m.autoplayAdvance = false
		m.autoplayToken = 0
		m.queue.TrimAutoplay()
		m.setToast("Autoplay off", false)
		return nil
	}
	m.setToast("Autoplay on", false)
	return m.maybePrefetchAutoplay()
}

func (m *Model) toggleShuffle() {
	m.shuffle = !m.shuffle
	m.setToast(fmt.Sprintf("Shuffle %s", map[bool]string{true: "on", false: "off"}[m.shuffle]), false)
}

func (m *Model) cycleRepeat() tea.Cmd {
	m.repeat = (m.repeat + 1) % 3
	m.setToast("Repeat: "+m.repeat.String(), false)
	return m.maybePrefetchAutoplay()
}

func (m *Model) enqueueSelected(playNext bool) tea.Cmd {
	item, _, _, ok := m.selectedMainItem()
	if !ok || !item.Playable() {
		return nil
	}
	if m.queue.Enqueue(item, playNext) {
		msg := "Added to queue: " + item.Title
		if playNext {
			msg = "Playing next: " + item.Title
		}
		m.setToast(msg, false)
		if m.queue.Len() == 1 {
			return m.startCurrentPlayback()
		}
	}
	return nil
}

func (m *Model) toggleLikeCurrentOrSelected() {
	if !m.focusQueue && m.tab != TabQueue && m.tab != TabLyrics {
		if item, _, _, ok := m.selectedMainItem(); ok && item.Playable() {
			m.toggleLike(item)
			return
		}
	}
	if cur, ok := m.queue.Current(); ok {
		m.toggleLike(cur)
	}
}

func (m *Model) handleMouse(msg tea.MouseMsg) tea.Cmd {
	if msg.Action != tea.MouseActionPress {
		return nil
	}

	if m.showHelp {
		if msg.Button == tea.MouseButtonLeft {
			m.showHelp = false
		}
		return nil
	}

	if m.showSettings {
		return m.handleSettingsMouse(msg)
	}

	if m.playerOnly {
		return m.handlePlayerOnlyMouse(msg)
	}

	subBar, subZones := m.subBarLayout()
	lm := m.computeLayout(subBar)

	// Mouse wheel scrolls whichever region the pointer is over.
	if msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown {
		delta := -1
		if msg.Button == tea.MouseButtonWheelDown {
			delta = 1
		}
		if msg.Y >= lm.playerY && msg.Y < lm.playerY+4 {
			if delta < 0 {
				m.changeVolume(5)
			} else {
				m.changeVolume(-5)
			}
			return nil
		}
		if msg.Y >= lm.bodyY && msg.Y < lm.bodyY+lm.paneOuterH {
			if (m.wideLayout() && msg.X >= lm.mainOuterW+1) || (!m.wideLayout() && m.tab == TabQueue) {
				next := m.queueCursor + delta
				if next >= 0 && next < m.queue.Len() {
					m.queueCursor = next
				}
				return nil
			}
			if m.tab == TabLyrics {
				m.scrollLyrics(delta * 2)
				return nil
			}
			m.moveMainCursor(delta)
		}
		return nil
	}

	if msg.Button != tea.MouseButtonLeft {
		return nil
	}

	// 1. Header bar clicks (tabs, logo, / Search, ? Help, q Quit)
	if msg.Y == 0 {
		m.searchInput.Blur()
		_, hdrZones := m.headerLayout()
		switch id := hitX(hdrZones, msg.X); {
		case id == "logo":
			m.inCollection = false
			return m.switchTab(TabHome, false)
		case id == "right:search":
			return m.switchTab(TabSearch, true)
		case id == "right:player":
			m.playerOnly = true
			return nil
		case id == "right:settings":
			m.openSettings()
			return nil
		case id == "right:help":
			m.showHelp = true
			return nil
		case id == "right:quit":
			return tea.Quit
		case strings.HasPrefix(id, "tab:"):
			idx := 0
			fmt.Sscanf(strings.TrimPrefix(id, "tab:"), "%d", &idx)
			t := Tab(idx)
			return m.switchTab(t, t == TabSearch && (m.tab == TabSearch || m.searchInput.Value() == ""))
		}
		return nil
	}

	// 2. Sub-bar clicks (Search box, filter chips, Library sub-tabs)
	if lm.subBarH > 0 && msg.Y >= 1 && msg.Y < 1+lm.subBarH {
		switch id := hitRect(subZones, msg.X, msg.Y); {
		case id == "search-box":
			m.focusQueue = false
			m.searchInput.Focus()
			return textinput.Blink
		case strings.HasPrefix(id, "filter:"):
			m.searchInput.Blur()
			idx := 0
			fmt.Sscanf(strings.TrimPrefix(id, "filter:"), "%d", &idx)
			if idx >= 0 && idx < len(searchFilters) {
				m.searchFilter = idx
				q := strings.TrimSpace(m.searchInput.Value())
				if q == "" {
					q = strings.TrimSpace(m.searchQuery)
				}
				if q != "" {
					m.searchQuery = q
					m.loadingCount++
					if strings.HasPrefix(q, "https://") || strings.HasPrefix(q, "http://") {
						return m.cmdOpenLink(q)
					}
					return m.cmdSearch(q, searchFilters[m.searchFilter])
				}
			}
			return nil
		case strings.HasPrefix(id, "lib:"):
			m.searchInput.Blur()
			idx := 0
			fmt.Sscanf(strings.TrimPrefix(id, "lib:"), "%d", &idx)
			if idx >= 0 && idx < 4 {
				m.libTab = LibTab(idx)
				m.cursor = 0
				m.scroll = 0
				m.clampMainCursor()
			}
			return nil
		}
		m.searchInput.Blur()
		return nil
	}

	// Clicking anywhere below the search bar blurs text input.
	m.searchInput.Blur()

	// 3. Body panes (Main/Lyrics left or full, Queue right or full)
	if msg.Y >= lm.bodyY && msg.Y < lm.bodyY+lm.paneOuterH {
		relY := msg.Y - (lm.bodyY + 1)
		if relY < 0 || relY >= lm.paneInnerH {
			return nil
		}
		inQueue := (m.wideLayout() && msg.X >= lm.mainOuterW+1) || (!m.wideLayout() && m.tab == TabQueue)
		if inQueue {
			if m.wideLayout() {
				m.focusQueue = true
			}
			innerX0 := 2
			innerW := max(16, lm.w-4)
			if m.wideLayout() {
				innerX0 = lm.mainOuterW + 3
				innerW = max(16, lm.queueOuterW-4)
			}
			return m.handleQueuePaneClick(msg.X-innerX0, relY, innerW, lm.paneInnerH)
		}
		m.focusQueue = false
		innerW := max(16, lm.mainOuterW-4)
		if !m.wideLayout() {
			innerW = max(16, lm.w-4)
		}
		return m.handleMainPaneClick(msg.X-2, relY, innerW, lm.paneInnerH)
	}

	// 4. Bottom Player Card
	if msg.Y >= lm.playerY && msg.Y < lm.playerY+4 {
		return m.handlePlayerCardClick(msg.X, msg.Y-lm.playerY)
	}

	// 5. Bottom Keybind Footer
	if lm.footerH > 0 && msg.Y == lm.footerY {
		_, fZones := m.footerLayout()
		switch hitX(fZones, msg.X) {
		case "play":
			m.togglePause()
		case "next":
			return m.advanceNext()
		case "prev":
			return m.previousTrack()
		case "seek-back":
			m.seekBy(-5)
		case "seek-fwd":
			m.seekBy(5)
		case "vol-down":
			m.changeVolume(-5)
		case "vol-up":
			m.changeVolume(5)
		case "like":
			m.toggleLikeCurrentOrSelected()
		case "focus":
			return m.toggleFocusQueue()
		}
	}
	return nil
}

func (m *Model) handleMainPaneClick(relX, relY, w, h int) tea.Cmd {
	if m.tab == TabLyrics {
		headLines, _, footerReserve, start, end, _ := m.lyricsWindow(w, h)
		if relY == 0 && relX >= w/2 {
			m.lyricsFollow = !m.lyricsFollow
			msg := "Lyrics auto-follow on"
			if !m.lyricsFollow {
				msg = "Lyrics auto-follow off"
			}
			m.setToast(msg, false)
			return nil
		}
		if footerReserve > 0 && relY == h-1 {
			m.lyricsFollow = !m.lyricsFollow
			msg := "Lyrics auto-follow on"
			if !m.lyricsFollow {
				msg = "Lyrics auto-follow off"
			}
			m.setToast(msg, false)
			return nil
		}
		if len(m.lyrics.Lines) > 0 && relY >= headLines && relY < headLines+(end-start) {
			idx := start + (relY - headLines)
			if idx >= 0 && idx < len(m.lyrics.Lines) {
				targetSec := float64(m.lyrics.Lines[idx].Start) / 1000.0
				m.lyricsFollow = true
				m.seekTo(targetSec)
			}
		}
		return nil
	}

	if relY == 0 && m.inCollection {
		m.popCollection()
		return nil
	}

	rows := m.mainRows()
	headLines, _, footerReserve, start, end := m.mainListWindow(len(rows), h)
	if footerReserve > 0 && relY == h-1 {
		_, hintZones := m.mainHintLayout(w)
		switch hitX(hintZones, relX) {
		case "play":
			if item, idx, list, ok := m.selectedMainItem(); ok {
				return m.activateTrack(item, idx, list)
			}
		case "queue":
			return m.enqueueSelected(false)
		case "next":
			return m.enqueueSelected(true)
		case "like":
			m.toggleLikeCurrentOrSelected()
		case "back":
			m.popCollection()
		}
		return nil
	}

	if relY >= headLines && relY < headLines+(end-start) {
		idx := start + (relY - headLines)
		if idx >= 0 && idx < len(rows) {
			if rows[idx].Header {
				if idx+1 < len(rows) && !rows[idx+1].Header {
					m.cursor = idx + 1
				}
				return nil
			}
			m.cursor = idx
			if item, tIdx, list, ok := m.selectedMainItem(); ok {
				return m.activateTrack(item, tIdx, list)
			}
		}
	}
	return nil
}

func (m *Model) handleQueuePaneClick(relX, relY, w, h int) tea.Cmd {
	headLines, _, footerReserve, start, end, twoLine, queueHeadY := m.queueListWindow(w, h)
	if queueHeadY > 0 && relY < queueHeadY {
		return m.switchTab(TabLyrics, false)
	}
	if relY == queueHeadY && relX >= max(10, w-20) {
		return m.toggleAutoplay()
	}
	if footerReserve > 0 && relY == h-1 {
		if relX < w/2 {
			return m.toggleFocusQueue()
		}
		if m.queue.PlayAt(m.queueCursor) {
			return m.startCurrentPlayback()
		}
		return nil
	}
	if m.queue.Len() == 0 {
		return nil
	}
	if twoLine {
		if relY >= headLines && relY < headLines+2*(end-start) {
			idx := start + (relY-headLines)/2
			if idx >= 0 && idx < m.queue.Len() {
				m.queueCursor = idx
				if m.queue.PlayAt(idx) {
					return m.startCurrentPlayback()
				}
			}
		}
		return nil
	}
	if relY >= headLines && relY < headLines+(end-start) {
		idx := start + (relY - headLines)
		if idx >= 0 && idx < m.queue.Len() {
			m.queueCursor = idx
			if m.queue.PlayAt(idx) {
				return m.startCurrentPlayback()
			}
		}
	}
	return nil
}

func (m *Model) openSettings() {
	m.searchInput.Blur()
	m.showSettings = true
	m.settingsTab = 0
	m.settingsCursor = m.themeIdx
}

func (m *Model) persistSettings() {
	if m.themeIdx < 0 || m.themeIdx >= len(Themes) {
		return
	}
	showArt := m.artMode != ArtOff
	_ = saveUserSettings(userSettings{
		ThemeID: Themes[m.themeIdx].ID,
		Quality: m.quality,
		ArtMode: string(m.artMode),
		ShowArt: &showArt,
	})
}

func (m *Model) applyThemeByIndex(idx int, persist bool) {
	if idx < 0 || idx >= len(Themes) {
		return
	}
	th := Themes[idx]
	m.themeIdx = idx
	m.styles = NewStylesForTheme(th)
	m.spinner.Style = lipgloss.NewStyle().Foreground(th.Accent)
	m.progress.FullColor = string(th.Accent)
	m.progress.EmptyColor = string(th.Border)
	m.searchInput.PromptStyle = lipgloss.NewStyle().Foreground(th.Accent)
	m.searchInput.TextStyle = lipgloss.NewStyle().Foreground(th.Text)
	m.searchInput.PlaceholderStyle = lipgloss.NewStyle().Foreground(th.Muted)
	if persist {
		m.persistSettings()
	}
}

func (m Model) settingsTotalRows() int {
	if m.settingsTab == 1 {
		// Album Art + View Mode + Quality + Autoplay + Shuffle + Repeat
		return 6
	}
	return len(Themes)
}

func (m *Model) switchSettingsTab(tab int) {
	if tab != 0 && tab != 1 {
		return
	}
	m.settingsTab = tab
	if tab == 0 {
		m.settingsCursor = m.themeIdx
	} else {
		m.settingsCursor = 0
	}
}

func (m Model) settingsMetrics() (boxX0, boxY0, modalW, modalH, avail, start, end int) {
	w := max(24, m.width)
	h := max(12, m.height)
	modalW = min(66, max(36, w-6))
	modalH = min(22, max(11, h-4))
	boxX0 = max(0, (w-modalW)/2)
	boxY0 = max(0, (h-modalH)/2)
	// top border (1) + header (1) + tab bar (1) + divider (1) + footer hint (1) + bottom border (1)
	avail = max(1, modalH-6)
	total := m.settingsTotalRows()
	if m.settingsCursor >= avail {
		start = m.settingsCursor - avail + 1
	}
	end = min(total, start+avail)
	return
}

func (m *Model) handleSettingsKey(key string) tea.Cmd {
	total := m.settingsTotalRows()
	switch key {
	case "esc", "o", "0", "q":
		m.showSettings = false
		return nil
	case "1":
		m.switchSettingsTab(0)
		return nil
	case "2":
		m.switchSettingsTab(1)
		return nil
	case "tab":
		m.switchSettingsTab((m.settingsTab + 1) % 2)
		return nil
	case "left", "h":
		if m.settingsTab == 0 {
			m.switchSettingsTab(1)
			return nil
		}
		return m.activateSettingsRow(m.settingsCursor)
	case "right", "l":
		if m.settingsTab == 0 {
			m.switchSettingsTab(1)
			return nil
		}
		return m.activateSettingsRow(m.settingsCursor)
	case "up", "k":
		if m.settingsCursor > 0 {
			m.settingsCursor--
			if m.settingsTab == 0 {
				m.applyThemeByIndex(m.settingsCursor, true)
			}
		}
		return nil
	case "down", "j":
		if m.settingsCursor+1 < total {
			m.settingsCursor++
			if m.settingsTab == 0 {
				m.applyThemeByIndex(m.settingsCursor, true)
			}
		}
		return nil
	case "enter", " ":
		return m.activateSettingsRow(m.settingsCursor)
	}
	return nil
}

func (m *Model) handleSettingsMouse(msg tea.MouseMsg) tea.Cmd {
	boxX0, boxY0, modalW, modalH, _, start, end := m.settingsMetrics()
	total := m.settingsTotalRows()

	if msg.Button == tea.MouseButtonWheelUp {
		if m.settingsCursor > 0 {
			m.settingsCursor--
			if m.settingsTab == 0 {
				m.applyThemeByIndex(m.settingsCursor, true)
			}
		}
		return nil
	}
	if msg.Button == tea.MouseButtonWheelDown {
		if m.settingsCursor+1 < total {
			m.settingsCursor++
			if m.settingsTab == 0 {
				m.applyThemeByIndex(m.settingsCursor, true)
			}
		}
		return nil
	}
	if msg.Button != tea.MouseButtonLeft {
		return nil
	}

	// Clicking outside modal closes Settings
	if msg.X < boxX0 || msg.X >= boxX0+modalW || msg.Y < boxY0 || msg.Y >= boxY0+modalH {
		m.showSettings = false
		return nil
	}
	// Clicking top-right [× Close]
	if msg.Y == boxY0+1 && msg.X >= boxX0+modalW-12 {
		m.showSettings = false
		return nil
	}
	// Clicking tab bar row (boxY0 + 2): "1 Themes" vs "2 General"
	if msg.Y == boxY0+2 {
		innerX := boxX0 + 2
		if msg.X >= innerX && msg.X < innerX+11 {
			m.switchSettingsTab(0)
		} else if msg.X >= innerX+12 && msg.X < innerX+24 {
			m.switchSettingsTab(1)
		}
		return nil
	}
	listY0 := boxY0 + 4
	if msg.Y >= listY0 && msg.Y < listY0+(end-start) {
		idx := start + (msg.Y - listY0)
		m.settingsCursor = idx
		return m.activateSettingsRow(idx)
	}
	return nil
}

func (m *Model) activateSettingsRow(idx int) tea.Cmd {
	if m.settingsTab == 0 {
		if idx >= 0 && idx < len(Themes) {
			m.applyThemeByIndex(idx, true)
			m.setToast("Theme: "+Themes[idx].Name, false)
		}
		return nil
	}
	switch idx {
	case 0:
		m.artMode = m.artMode.Next()
		m.persistSettings()
		m.setToast("Album Art: "+m.artMode.Label(), false)
		if m.artMode != ArtOff {
			if cur, ok := m.queue.Current(); ok {
				return m.cmdFetchArt(m.queue.Token, cur)
			}
		}
	case 1:
		m.playerOnly = !m.playerOnly
		if m.playerOnly {
			m.setToast("View: Player Only", false)
		} else {
			m.setToast("View: Full UI", false)
		}
	case 2:
		if m.quality == "standard" {
			m.quality = "saver"
		} else {
			m.quality = "standard"
		}
		m.persistSettings()
		m.setToast("Quality: "+m.quality, false)
	case 3:
		return m.toggleAutoplay()
	case 4:
		m.toggleShuffle()
	case 5:
		return m.cycleRepeat()
	}
	return nil
}

func bgSpan(s string, bg lipgloss.Color) string {
	if s == "" {
		return ""
	}
	if bg == "" {
		return s
	}
	return lipgloss.NewStyle().Background(bg).Render(s)
}

func (m Model) renderLyricBody(w, avail int) (lines []string, start, end, active int) {
	_, hasCur := m.queue.Current()
	th := m.styles.Theme
	active = -1

	if len(m.lyrics.Lines) > 0 {
		posMs := int64(m.status.Position * 1000)
		active = catalog.ActiveLyricIndex(m.lyrics.Lines, posMs)
		if m.lyricsFollow {
			if active >= 0 {
				start = active - avail/2
			}
		} else {
			start = m.lyricsScroll
		}
		maxStart := max(0, len(m.lyrics.Lines)-avail)
		if start < 0 {
			start = 0
		}
		if start > maxStart {
			start = maxStart
		}
		end = min(len(m.lyrics.Lines), start+avail)

		for i := start; i < end; i++ {
			text := strings.TrimSpace(m.lyrics.Lines[i].Text)
			if text == "" {
				text = "· · ·"
			}
			clipped := truncate(text, max(4, w-7))
			if i == active {
				activeStr := lipgloss.NewStyle().Foreground(th.Accent).Background(th.HighlightBg).Bold(true).Render("▶  " + clipped)
				lines = append(lines, highlightLine(activeStr, w, th))
			} else if active >= 0 && i < active {
				lines = append(lines, bgSpan("   ", th.Bg)+m.styles.Muted.Render("·  "+clipped))
			} else {
				lines = append(lines, bgSpan("   ", th.Bg)+m.styles.Muted.Render("·  ")+m.styles.Row.Render(clipped))
			}
		}
		return
	}

	if strings.TrimSpace(m.lyrics.Lyrics) != "" {
		rawLines := strings.Split(strings.TrimSpace(m.lyrics.Lyrics), "\n")
		maxStart := max(0, len(rawLines)-avail)
		start = m.lyricsScroll
		if start < 0 {
			start = 0
		}
		if start > maxStart {
			start = maxStart
		}
		end = min(len(rawLines), start+avail)
		for i := start; i < end; i++ {
			clipped := truncate(strings.TrimSpace(rawLines[i]), max(4, w-7))
			lines = append(lines, bgSpan("   ", th.Bg)+m.styles.Muted.Render("·  ")+m.styles.Row.Render(clipped))
		}
		return
	}

	msg := "Play a song to view lyrics."
	if hasCur && m.resolving {
		msg = "Loading lyrics…"
	} else if hasCur {
		msg = "No lyrics available for this track."
	}
	lines = append(lines, m.styles.Muted.Render(truncate(msg, max(8, w))))
	return
}

func (m Model) playerOnlyLayout() (rendered string, zones []rectZone, barY, barX0, barW, splitX int) {
	w := max(24, m.width)
	h := max(12, m.height)
	th := m.styles.Theme
	innerW := max(16, w-4)
	innerH := max(8, h-2)

	cur, ok := m.queue.Current()
	title := "Nothing playing"
	artist := "Resonac · press / to search or v for full UI"
	album := ""
	if ok {
		title = cur.Title
		if cur.Artist != "" {
			artist = cur.Artist
		} else {
			artist = "Resona"
		}
		if cur.Album != "" && !strings.EqualFold(strings.TrimSpace(cur.Album), strings.TrimSpace(cur.Title)) {
			album = cur.Album
		}
	}

	kickerText := "NOW PLAYING / RESONA"
	if innerW < 42 {
		kickerText = "NOW PLAYING"
	}
	kicker := lipgloss.NewStyle().Foreground(th.Accent).Background(th.Bg).Bold(true).Render(kickerText)

	type topBtn struct {
		id    string
		label string
	}
	tBtns := []topBtn{
		{id: "lyrics", label: "[4] Lyrics"},
		{id: "exit", label: "[v] Full UI"},
		{id: "settings", label: "[o] Settings"},
		{id: "help", label: "[?] Help"},
	}
	if innerW < 68 {
		tBtns = []topBtn{
			{id: "lyrics", label: "[4]"},
			{id: "exit", label: "[v]"},
			{id: "settings", label: "[o]"},
			{id: "help", label: "[?]"},
		}
	}
	var rightParts []string
	for _, b := range tBtns {
		rightParts = append(rightParts, m.styles.Muted.Render(b.label))
	}
	rightStr := strings.Join(rightParts, bgSpan("  ", th.Bg))
	topGap := max(1, innerW-ansi.StringWidth(kicker)-ansi.StringWidth(rightStr))
	topLine := kicker
	if innerW >= ansi.StringWidth(kicker)+ansi.StringWidth(rightStr)+2 {
		topLine = kicker + bgSpan(strings.Repeat(" ", topGap), th.Bg) + rightStr
		rx := 2 + ansi.StringWidth(kicker) + topGap
		for _, b := range tBtns {
			bw := ansi.StringWidth(b.label)
			zones = append(zones, rectZone{id: b.id, y: 1, x0: rx, x1: rx + bw})
			rx += bw + 2
		}
	}

	lines := make([]string, 0, innerH)
	lines = append(lines, topLine)

	barRelY := max(6, innerH-3)
	if innerH < 12 {
		barRelY = max(5, innerH-2)
	}
	hintRelY := innerH - 1
	availHero := barRelY - len(lines)

	// Build reusable badges slice for hero
	var badgeStr strings.Builder
	type bSeg struct {
		id  string
		gap int
		s   string
	}
	var badgeSegs []bSeg
	autoFG := th.Muted
	if m.autoplay {
		autoFG = th.Accent
	}
	badgeSegs = append(badgeSegs, bSeg{id: "auto", gap: 0, s: lipgloss.NewStyle().Foreground(autoFG).Background(th.Bg).Render("[AUTO]")})
	if m.shuffle {
		badgeSegs = append(badgeSegs, bSeg{id: "shuf", gap: 1, s: lipgloss.NewStyle().Foreground(th.Accent).Background(th.Bg).Render("[SHUF]")})
	}
	if ok {
		likeChar := "♡ Like"
		likeFG := th.Muted
		if m.isLiked(cur.ID) {
			likeChar = "♥ Liked"
			likeFG = th.Liked
		}
		badgeSegs = append(badgeSegs, bSeg{id: "like", gap: 2, s: lipgloss.NewStyle().Foreground(likeFG).Background(th.Bg).Render(likeChar)})
	}
	badgeSegs = append(badgeSegs, bSeg{id: "vol", gap: 2, s: m.styles.Muted.Render(fmt.Sprintf("VOL %.0f%%", m.volume))})
	for _, bs := range badgeSegs {
		if bs.gap > 0 {
			badgeStr.WriteString(bgSpan(strings.Repeat(" ", bs.gap), th.Bg))
		}
		badgeStr.WriteString(bs.s)
	}

	if innerW >= 80 && availHero >= 10 {
		// Wide Player-Only layout: Left cover + metadata, Right live synchronized lyrics!
		leftW := min(max(38, (innerW*44)/100), innerW-34)
		sepW := 3
		rightW := max(24, innerW-leftW-sepW)
		splitX = 2 + leftW

		leftLines := make([]string, availHero)
		heroStart := 0
		if m.artMode != ArtOff && availHero >= 8 {
			sideBySideHero := leftW >= 42 && availHero >= 8
			if sideBySideHero {
				artRows := min(12, min(availHero-2, max(6, (leftW-20)/2)))
				artCols := squareArtCols(artRows)
				if artCols > leftW-16 {
					artRows = max(5, int(math.Floor(float64(leftW-16)/2.18)))
					artCols = squareArtCols(artRows)
				}
				trackID := cur.ID
				if !ok {
					trackID = "__idle__"
				}
				artLines := m.art.Render(trackID, m.artMode, artCols, artRows, th, th.Bg)
				padAbove := max(1, (availHero-artRows)/2)
				infoW := max(10, leftW-artCols-3)
				padTop := max(0, (artRows-5)/2)
				metaRows := make([]string, artRows)
				rowTitle := padTop
				rowArtist := padTop + 1
				rowAlbum := padTop + 2
				rowBadges := padTop + 3
				if album == "" {
					rowBadges = padTop + 2
				}
				if rowTitle < artRows {
					metaRows[rowTitle] = lipgloss.NewStyle().Foreground(th.Text).Background(th.Bg).Bold(true).Render(truncate(title, infoW))
				}
				if rowArtist < artRows {
					metaRows[rowArtist] = m.styles.Muted.Render(truncate(artist, infoW))
				}
				if album != "" && rowAlbum < artRows {
					metaRows[rowAlbum] = m.styles.Muted.Render(truncate(album, infoW))
				}
				if rowBadges < artRows {
					metaRows[rowBadges] = truncate(badgeStr.String(), infoW)
					bx := 2 + artCols + 3
					for _, bs := range badgeSegs {
						bx += bs.gap
						bw := ansi.StringWidth(bs.s)
						if bx+bw <= 2+leftW {
							zones = append(zones, rectZone{id: bs.id, y: 2 + padAbove + rowBadges, x0: bx, x1: bx + bw})
						}
						bx += bw
					}
				}
				for r := 0; r < artRows; r++ {
					rowY := 2 + padAbove + r
					zones = append(zones, rectZone{id: "lyrics", y: rowY, x0: 2, x1: 2 + artCols})
					leftLines[padAbove+r] = artLines[r] + bgSpan("   ", th.Bg) + metaRows[r]
				}
				heroStart = padAbove + artRows
			} else {
				// Stacked centered cover above metadata inside narrower left col
				artRows := min(10, max(6, availHero-6))
				artCols := squareArtCols(artRows)
				if artCols > leftW-2 {
					artRows = max(4, int(math.Floor(float64(leftW-2)/2.18)))
					artCols = squareArtCols(artRows)
				}
				trackID := cur.ID
				if !ok {
					trackID = "__idle__"
				}
				artLines := m.art.Render(trackID, m.artMode, artCols, artRows, th, th.Bg)
				blockH := artRows + 4
				if album != "" {
					blockH++
				}
				padAbove := max(1, (availHero-blockH)/2)
				for r := 0; r < artRows && padAbove+r < availHero; r++ {
					zones = append(zones, rectZone{id: "lyrics", y: 2 + padAbove + r, x0: 2, x1: 2 + artCols})
					leftLines[padAbove+r] = artLines[r]
				}
				yMeta := padAbove + artRows + 1
				if yMeta < availHero {
					leftLines[yMeta] = lipgloss.NewStyle().Foreground(th.Text).Background(th.Bg).Bold(true).Render(truncate(title, leftW))
					yMeta++
				}
				if yMeta < availHero {
					leftLines[yMeta] = m.styles.Muted.Render(truncate(artist, leftW))
					yMeta++
				}
				if album != "" && yMeta < availHero {
					leftLines[yMeta] = m.styles.Muted.Render(truncate(album, leftW))
					yMeta++
				}
				if yMeta < availHero {
					leftLines[yMeta] = truncate(badgeStr.String(), leftW)
					bx := 2
					for _, bs := range badgeSegs {
						bx += bs.gap
						bw := ansi.StringWidth(bs.s)
						if bx+bw <= 2+leftW {
							zones = append(zones, rectZone{id: bs.id, y: 2 + yMeta, x0: bx, x1: bx + bw})
						}
						bx += bw
					}
				}
				heroStart = yMeta
			}
		} else {
			padAbove := max(1, (availHero-4)/2)
			leftLines[padAbove] = lipgloss.NewStyle().Foreground(th.Text).Background(th.Bg).Bold(true).Render(truncate(title, leftW))
			if padAbove+1 < availHero {
				leftLines[padAbove+1] = m.styles.Muted.Render(truncate(artist, leftW))
			}
			if padAbove+2 < availHero {
				leftLines[padAbove+2] = truncate(badgeStr.String(), leftW)
			}
			heroStart = padAbove + 3
		}
		_ = heroStart

		// Right Column: Synchronized Lyrics panel utilizing the full open space
		rightLines := make([]string, availHero)
		lyrHead := lipgloss.NewStyle().Foreground(th.Accent).Background(th.Bg).Bold(true).Render("LYRICS")
		lyrBadge := ""
		if len(m.lyrics.Lines) > 0 {
			if m.lyricsFollow {
				lyrBadge = lipgloss.NewStyle().Foreground(th.Accent).Background(th.Bg).Render("● SYNCED")
			} else {
				lyrBadge = m.styles.Muted.Render("● PAUSED")
			}
		} else if strings.TrimSpace(m.lyrics.Lyrics) != "" {
			lyrBadge = m.styles.Muted.Render("● LYRICS")
		}
		rHeadLine := lyrHead
		if lyrBadge != "" && rightW > ansi.StringWidth(lyrHead)+ansi.StringWidth(lyrBadge)+1 {
			rHeadLine += bgSpan(strings.Repeat(" ", rightW-ansi.StringWidth(lyrHead)-ansi.StringWidth(lyrBadge)), th.Bg) + lyrBadge
			zones = append(zones, rectZone{id: "toggle-follow", y: 2, x0: 2 + leftW + sepW + rightW - ansi.StringWidth(lyrBadge) - 1, x1: 2 + innerW})
		}
		rightLines[0] = rHeadLine
		if availHero >= 3 {
			rightLines[1] = lipgloss.NewStyle().Foreground(th.Border).Background(th.Bg).Render(strings.Repeat("─", rightW))
		}

		footerRes := 0
		if availHero >= 7 {
			footerRes = 1
		}
		lyricStartY := 2
		lyricAvail := max(1, availHero-lyricStartY-footerRes)
		bodyLines, startIdx, endIdx, _ := m.renderLyricBody(rightW, lyricAvail)
		for idx, bl := range bodyLines {
			r := lyricStartY + idx
			if r >= availHero-footerRes {
				break
			}
			rightLines[r] = bl
			if len(m.lyrics.Lines) > 0 && startIdx+idx < endIdx {
				zones = append(zones, rectZone{
					id: fmt.Sprintf("seek-lyric:%d", startIdx+idx),
					y:  2 + r,
					x0: 2 + leftW + sepW,
					x1: 2 + innerW,
				})
			}
		}
		if footerRes > 0 {
			hint := "↑ ↓ Scroll   Click line to seek   c Auto-scroll"
			if !m.lyricsFollow {
				hint = "↑ ↓ Scroll   Click line to seek   c Resume sync"
			}
			rightLines[availHero-1] = m.styles.Muted.Render(truncate(hint, rightW))
			zones = append(zones, rectZone{id: "toggle-follow", y: 2 + availHero - 1, x0: 2 + leftW + sepW, x1: 2 + innerW})
		}

		sepColNum := 3 + leftW + 1
		sepPos := fmt.Sprintf("\x1b[%dG", sepColNum)
		borderBar := lipgloss.NewStyle().Foreground(th.Border).Background(th.Bg).Render("│")
		sepCol := bgSpan(" ", th.Bg) + sepPos + borderBar + bgSpan(" ", th.Bg)
		rtlGuard := lipgloss.NewStyle().Foreground(th.Bg).Background(th.Bg).Render("ˑ")
		for r := 0; r < availHero; r++ {
			l := truncate(leftLines[r], leftW)
			lw := safeTermWidth(l)
			if lw < leftW {
				l += bgSpan(strings.Repeat(" ", leftW-lw), th.Bg)
			}
			rr := truncate(rightLines[r], rightW)
			rw := safeTermWidth(rr)
			if rw < rightW {
				rr += bgSpan(strings.Repeat(" ", rightW-rw), th.Bg)
			}
			midSep := sepCol
			if containsRTL(rr) {
				// Anchor LTR immediately before right-column RTL lyric so left art/title never reverses
				midSep = bgSpan(" ", th.Bg) + sepPos + borderBar + rtlGuard
			}
			lines = append(lines, l+midSep+rr)
		}
	} else {
		// Narrow Player-Only layout: stacked hero + compact active lyric snippet
		if m.artMode != ArtOff && availHero >= 8 && innerW >= 42 {
			artRows := min(8, availHero-4)
			if artRows < 5 {
				artRows = 5
			}
			artCols := squareArtCols(artRows)
			trackID := cur.ID
			if !ok {
				trackID = "__idle__"
			}
			artLines := m.art.Render(trackID, m.artMode, artCols, artRows, th, th.Bg)
			infoW := max(10, innerW-artCols-3)
			padTop := max(0, (artRows-4)/2)
			metaRows := make([]string, artRows)
			if padTop < artRows {
				metaRows[padTop] = lipgloss.NewStyle().Foreground(th.Text).Background(th.Bg).Bold(true).Render(truncate(title, infoW))
			}
			if padTop+1 < artRows {
				metaRows[padTop+1] = m.styles.Muted.Render(truncate(artist, infoW))
			}
			if padTop+2 < artRows {
				metaRows[padTop+2] = truncate(badgeStr.String(), infoW)
			}
			lines = append(lines, "")
			heroBaseY := 1 + len(lines)
			for r := 0; r < artRows; r++ {
				zones = append(zones, rectZone{id: "lyrics", y: heroBaseY + r, x0: 2, x1: 2 + artCols})
				lines = append(lines, artLines[r]+bgSpan("   ", th.Bg)+metaRows[r])
			}
		} else {
			lines = append(lines, "", lipgloss.NewStyle().Foreground(th.Text).Background(th.Bg).Bold(true).Render(truncate(title, innerW)))
			lines = append(lines, m.styles.Muted.Render(truncate(artist, innerW)))
		}
		remLines := barRelY - len(lines)
		if remLines >= 4 && (len(m.lyrics.Lines) > 0 || strings.TrimSpace(m.lyrics.Lyrics) != "") {
			lines = append(lines, "")
			snippetAvail := min(3, remLines-2)
			snipLines, startIdx, endIdx, _ := m.renderLyricBody(innerW, snippetAvail)
			for idx, sl := range snipLines {
				if len(m.lyrics.Lines) > 0 && startIdx+idx < endIdx {
					zones = append(zones, rectZone{
						id: fmt.Sprintf("seek-lyric:%d", startIdx+idx),
						y:  1 + len(lines),
						x0: 2,
						x1: 2 + innerW,
					})
				}
				lines = append(lines, sl)
			}
		}
	}

	for len(lines) < barRelY {
		lines = append(lines, "")
	}

	// Transport + Progress Bar row
	pillGlyph := " ▶ "
	if !ok {
		pillGlyph = " ■ "
	} else if m.status.Playing {
		pillGlyph = " ⏸ "
	}
	playPill := lipgloss.NewStyle().Foreground(th.OnAccent).Background(th.Accent).Bold(true).Render(pillGlyph)
	pillW := ansi.StringWidth(playPill)

	pos := int(m.status.Position)
	dur := int(m.status.Duration)
	if dur == 0 && ok {
		dur = cur.Seconds
	}
	ratio := 0.0
	if dur > 0 {
		ratio = m.status.Position / float64(dur)
		if ratio < 0 {
			ratio = 0
		}
		if ratio > 1 {
			ratio = 1
		}
	}
	posStr := catalog.FormatDuration(pos)
	durStr := catalog.FormatDuration(dur)

	barW = max(8, innerW-pillW-2-len(posStr)-2-2-len(durStr))
	barY = 1 + barRelY
	barX0 = 2 + pillW + 2 + len(posStr) + 2
	zones = append(zones, rectZone{id: "play", y: barY, x0: 2, x1: 2 + pillW})

	barLine := playPill +
		bgSpan("  ", th.Bg) +
		lipgloss.NewStyle().Foreground(th.Text).Background(th.Bg).Render(posStr) +
		bgSpan("  ", th.Bg) +
		renderTrackBar(barW, ratio, th, th.Bg) +
		bgSpan("  ", th.Bg) +
		m.styles.Muted.Render(durStr)
	lines = append(lines, barLine)

	for len(lines) < hintRelY {
		lines = append(lines, "")
	}

	// Bottom clickable hints
	type hBtn struct {
		id    string
		label string
	}
	hBtns := []hBtn{
		{id: "play", label: "[SPACE] play / pause"},
		{id: "next", label: "[n] next"},
		{id: "prev", label: "[p] prev"},
		{id: "seek-back", label: "[←]"},
		{id: "seek-fwd", label: "[→] seek"},
		{id: "lyrics", label: "[4] lyrics"},
		{id: "settings", label: "[o] settings"},
		{id: "exit", label: "[v] full view"},
	}
	var hb strings.Builder
	curX := 2
	for i, b := range hBtns {
		sep := "   "
		if i == 0 {
			sep = ""
		} else if b.id == "seek-fwd" {
			sep = " "
		}
		bw := ansi.StringWidth(b.label)
		if (curX-2)+len(sep)+bw > innerW {
			break
		}
		if sep != "" {
			hb.WriteString(sep)
			curX += len(sep)
		}
		zones = append(zones, rectZone{id: b.id, y: 1 + hintRelY, x0: curX, x1: curX + bw})
		hb.WriteString(b.label)
		curX += bw
	}
	lines = append(lines, m.styles.Muted.Render(hb.String()))

	box := renderRoundedBox(lines, w, h, 1, th.Border, th.Bg)
	for i := range box {
		box[i] += "\x1b[K"
	}
	return strings.Join(box, "\n"), zones, barY, barX0, barW, splitX
}

func (m *Model) handlePlayerOnlyMouse(msg tea.MouseMsg) tea.Cmd {
	if msg.Action != tea.MouseActionPress {
		return nil
	}
	_, zones, barY, barX0, barW, splitX := m.playerOnlyLayout()

	if msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown {
		delta := -2
		if msg.Button == tea.MouseButtonWheelDown {
			delta = 2
		}
		if splitX > 0 && msg.X >= splitX && msg.Y > 1 && msg.Y < barY {
			m.scrollLyrics(delta)
			return nil
		}
		if delta < 0 {
			m.changeVolume(5)
		} else {
			m.changeVolume(-5)
		}
		return nil
	}
	if msg.Button != tea.MouseButtonLeft {
		return nil
	}

	if msg.Y == barY && barW > 0 && msg.X >= barX0 && msg.X < barX0+barW {
		if dur := m.effectiveDuration(); dur > 0 {
			ratio := 0.0
			if barW > 1 {
				ratio = float64(msg.X-barX0) / float64(barW-1)
			}
			m.seekTo(ratio * dur)
		}
		return nil
	}

	switch id := hitRect(zones, msg.X, msg.Y); {
	case id == "play":
		m.togglePause()
	case id == "next":
		return m.advanceNext()
	case id == "prev":
		return m.previousTrack()
	case id == "seek-back":
		m.seekBy(-5)
	case id == "seek-fwd":
		m.seekBy(5)
	case id == "auto":
		return m.toggleAutoplay()
	case id == "shuf":
		m.toggleShuffle()
	case id == "like":
		if cur, ok := m.queue.Current(); ok {
			m.toggleLike(cur)
		}
	case id == "vol":
		m.toggleMute()
	case id == "toggle-follow":
		m.lyricsFollow = !m.lyricsFollow
		if m.lyricsFollow {
			m.setToast("Lyrics auto-follow on", false)
		} else {
			m.setToast("Lyrics auto-follow off", false)
		}
	case strings.HasPrefix(id, "seek-lyric:"):
		idx := 0
		fmt.Sscanf(strings.TrimPrefix(id, "seek-lyric:"), "%d", &idx)
		if idx >= 0 && idx < len(m.lyrics.Lines) {
			m.lyricsFollow = true
			m.seekTo(float64(m.lyrics.Lines[idx].Start) / 1000.0)
		}
	case id == "lyrics":
		m.playerOnly = false
		return m.switchTab(TabLyrics, false)
	case id == "settings":
		m.openSettings()
	case id == "help":
		m.showHelp = true
	case id == "exit":
		m.playerOnly = false
	}
	return nil
}

func (m *Model) handlePlayerCardClick(x, relY int) tea.Cmd {
	_, topZones, barX0, barW := m.playerLayout()
	switch relY {
	case 1:
		switch hitX(topZones, x) {
		case "now":
			return m.switchTab(TabLyrics, false)
		case "prev":
			return m.previousTrack()
		case "play":
			m.togglePause()
		case "next":
			return m.advanceNext()
		case "vol":
			m.toggleMute()
		case "auto":
			return m.toggleAutoplay()
		case "shuf":
			m.toggleShuffle()
		case "rep":
			return m.cycleRepeat()
		case "like":
			if cur, ok := m.queue.Current(); ok {
				m.toggleLike(cur)
			}
		}
	case 2:
		if dur := m.effectiveDuration(); dur > 0 && barW > 0 && x >= barX0 && x < barX0+barW {
			ratio := 0.0
			if barW > 1 {
				ratio = float64(x-barX0) / float64(barW-1)
			}
			m.seekTo(ratio * dur)
		} else if x >= 2 && x < barX0 {
			return m.switchTab(TabLyrics, false)
		}
	}
	return nil
}

func (m *Model) scrollLyrics(delta int) {
	m.lyricsFollow = false
	m.lyricsScroll = max(0, m.lyricsScroll+delta)
}

func (m *Model) refreshLyricsViewport() {
	if len(m.lyrics.Lines) > 0 && m.lyricsFollow {
		posMs := int64(m.status.Position * 1000)
		active := catalog.ActiveLyricIndex(m.lyrics.Lines, posMs)
		if active >= 0 {
			m.lyricsScroll = max(0, active-max(2, m.paneInnerHeight()-2)/2)
		}
	}
}

func (m Model) mainPaneOuterWidth() int {
	if m.wideLayout() {
		return max(48, (m.width*62)/100)
	}
	return max(24, m.width)
}

func (m Model) mainPaneInnerWidth() int {
	return max(16, m.mainPaneOuterWidth()-4)
}

func (m Model) subBarHeightHint() int {
	if m.tab == TabSearch && !m.inCollection {
		if m.height < 22 {
			return 2
		}
		return 4
	}
	if m.tab == TabLibrary && !m.inCollection {
		return 1
	}
	return 0
}

func (m Model) footerHeightHint() int {
	if m.height >= 18 {
		return 1
	}
	return 0
}

func (m Model) paneInnerHeight() int {
	// header (1) + subBar + borders (2) + playerCard (4) + footerHint (0 or 1)
	h := m.height - 7 - m.subBarHeightHint() - m.footerHeightHint()
	if h < 4 {
		h = 4
	}
	return h
}

func clampLines(lines []string, h int) string {
	if h <= 0 {
		return ""
	}
	if len(lines) > h {
		lines = lines[:h]
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

type xZone struct {
	id string
	x0 int
	x1 int
}

type rectZone struct {
	id string
	y  int
	x0 int
	x1 int
}

func hitX(zones []xZone, x int) string {
	for _, z := range zones {
		if x >= z.x0 && x < z.x1 {
			return z.id
		}
	}
	return ""
}

func hitRect(zones []rectZone, x, y int) string {
	for _, z := range zones {
		if y == z.y && x >= z.x0 && x < z.x1 {
			return z.id
		}
	}
	return ""
}

type layoutMetrics struct {
	w          int
	h          int
	subBarH    int
	footerH    int
	bodyY      int
	paneOuterH int
	paneInnerH int
	playerY    int
	footerY    int
	mainOuterW int
	queueOuterW int
}

func (m Model) computeLayout(subBar string) layoutMetrics {
	w := max(24, m.width)
	h := max(12, m.height)
	subBarH := 0
	if subBar != "" {
		subBarH = lipgloss.Height(subBar)
	}
	footerH := m.footerHeightHint()
	paneOuterH := max(5, h-1-subBarH-4-footerH)
	paneInnerH := max(3, paneOuterH-2)
	bodyY := 1 + subBarH
	playerY := bodyY + paneOuterH
	footerY := playerY + 4
	mainOuterW := m.mainPaneOuterWidth()
	queueOuterW := max(28, w-mainOuterW-1)
	return layoutMetrics{
		w:           w,
		h:           h,
		subBarH:     subBarH,
		footerH:     footerH,
		bodyY:       bodyY,
		paneOuterH:  paneOuterH,
		paneInnerH:  paneInnerH,
		playerY:     playerY,
		footerY:     footerY,
		mainOuterW:  mainOuterW,
		queueOuterW: queueOuterW,
	}
}

func (m Model) View() string {
	w := max(24, m.width)
	h := max(12, m.height)
	th := m.styles.Theme

	if m.showHelp {
		lines := []string{
			m.styles.Accent.Render("RESONA CLI · KEYBINDINGS"),
			"",
			"Navigation         1 Home · 2 Search · 3 Library · 4 Lyrics · 5/Tab Focus Queue",
			"Lists              ↑/↓ or j/k move · Enter play/open · Esc/Backspace back",
			"Search             / focus search · Tab/f cycle filter (songs/albums/artists/playlists)",
			"Queue              e add to queue (before Autoplay) · N play next · d remove · K/J move · c clear",
			"Playback           Space play/pause · n next · p prev · ←/→ seek ±5s · +/- volume · m mute",
			"Lyrics             ↑/↓ scroll · c re-center auto-follow · click line to seek",
			"Modes & Settings   a Autoplay · s Shuffle · r Repeat · R Radio · L Like · v Player · o/0 Settings",
			"                   q Quit",
			"",
			m.styles.Muted.Render("Press ? / Esc or click anywhere to close"),
		}
		maxHelpW := max(20, w-8)
		for i, line := range lines {
			if lipgloss.Width(line) > maxHelpW {
				lines[i] = truncate(line, maxHelpW)
			}
		}
		help := strings.Join(lines, "\n")
		out := lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, m.styles.HelpBox.Render(help), lipgloss.WithWhitespaceBackground(th.Bg))
		if supportsKittyGraphics() {
			return kittyDeleteArtEscape + out
		}
		return out
	}

	if m.showSettings {
		out := m.renderSettingsView()
		if supportsKittyGraphics() {
			return kittyDeleteArtEscape + out
		}
		return out
	}

	if m.playerOnly {
		s, _, _, _, _, _ := m.playerOnlyLayout()
		if supportsKittyGraphics() && !strings.Contains(s, "\x1b_Ga=T") {
			return kittyDeleteArtEscape + s
		}
		return s
	}

	header, _ := m.headerLayout()
	subBar, _ := m.subBarLayout()
	lm := m.computeLayout(subBar)
	playerBar, _, _, _ := m.playerLayout()
	footerBar := ""
	if lm.footerH > 0 {
		footerBar, _ = m.footerLayout()
	}

	var body string
	if m.wideLayout() {
		mainInnerW := max(16, lm.mainOuterW-4)
		queueInnerW := max(16, lm.queueOuterW-4)

		mainLines := strings.Split(m.renderMainPane(mainInnerW, lm.paneInnerH), "\n")
		queueLines := strings.Split(m.renderQueuePane(queueInnerW, lm.paneInnerH), "\n")

		mainBorder := th.Border
		if !m.focusQueue {
			mainBorder = th.Accent
		}
		queueBorder := th.Border
		if m.focusQueue {
			queueBorder = th.Accent
		}

		leftBox := renderRoundedBox(mainLines, lm.mainOuterW, lm.paneOuterH, 1, mainBorder, th.Bg)
		rightBox := renderRoundedBox(queueLines, lm.queueOuterW, lm.paneOuterH, lm.mainOuterW+2, queueBorder, th.Bg)
		body = joinSideBySide(leftBox, rightBox, lm.mainOuterW)
	} else {
		paneOuterW := lm.w
		paneInnerW := max(16, paneOuterW-4)
		var content string
		if m.tab == TabQueue {
			content = m.renderQueuePane(paneInnerW, lm.paneInnerH)
		} else {
			content = m.renderMainPane(paneInnerW, lm.paneInnerH)
		}
		boxLines := renderRoundedBox(strings.Split(content, "\n"), paneOuterW, lm.paneOuterH, 1, th.Accent, th.Bg)
		for i := range boxLines {
			boxLines[i] += "\x1b[K"
		}
		body = strings.Join(boxLines, "\n")
	}

	parts := []string{header}
	if subBar != "" {
		parts = append(parts, subBar)
	}
	parts = append(parts, body, playerBar)
	if footerBar != "" {
		parts = append(parts, footerBar)
	}
	out := strings.Join(parts, "\n")
	if supportsKittyGraphics() && !strings.Contains(out, "\x1b_Ga=T") {
		return kittyDeleteArtEscape + out
	}
	return out
}

func (m Model) renderSettingsView() string {
	w := max(24, m.width)
	h := max(12, m.height)
	th := m.styles.Theme
	boxX0, boxY0, modalW, modalH, _, start, end := m.settingsMetrics()
	innerW := max(16, modalW-4)

	surf := func(fg lipgloss.Color, bold bool, s string) string {
		st := lipgloss.NewStyle().Foreground(fg).Background(th.Surface)
		if bold {
			st = st.Bold(true)
		}
		return st.Render(s)
	}
	surfBg := func(n int) string {
		if n <= 0 {
			return ""
		}
		return lipgloss.NewStyle().Background(th.Surface).Render(strings.Repeat(" ", n))
	}

	headLeft := surf(th.Accent, true, "⚙  SETTINGS")
	headRight := surf(th.Muted, false, "[× Close]")
	headGap := max(1, innerW-ansi.StringWidth(headLeft)-ansi.StringWidth(headRight))
	headLine := headLeft + surfBg(headGap) + headRight

	tabThemes := m.styles.TabInactive.Render("1 Themes")
	tabGeneral := m.styles.TabInactive.Render("2 General")
	if m.settingsTab == 0 {
		tabThemes = m.styles.TabActive.Render("1 Themes")
	} else {
		tabGeneral = m.styles.TabActive.Render("2 General")
	}
	tabLine := tabThemes + surfBg(1) + tabGeneral + surfBg(max(0, innerW-ansi.StringWidth(tabThemes)-1-ansi.StringWidth(tabGeneral)))
	divider := surf(th.Border, false, strings.Repeat("─", innerW))

	content := []string{headLine, tabLine, divider}

	for i := start; i < end; i++ {
		selected := i == m.settingsCursor
		if m.settingsTab == 0 {
			t := Themes[i]
			active := i == m.themeIdx
			bullet := "○ "
			if active {
				bullet = "● "
			}
			rowBg := th.Surface
			nameFG := th.Text
			bulletFG := th.Muted
			if active {
				bulletFG = th.Accent
			}
			if selected {
				rowBg = th.HighlightBg
				nameFG = th.Accent
				bulletFG = th.Accent
			}
			sp := lipgloss.NewStyle().Background(rowBg).Render(" ")
			swatches := lipgloss.NewStyle().Foreground(t.Bg).Background(rowBg).Render("██") + sp +
				lipgloss.NewStyle().Foreground(t.Surface).Background(rowBg).Render("██") + sp +
				lipgloss.NewStyle().Foreground(t.Accent).Background(rowBg).Render("██") + sp +
				lipgloss.NewStyle().Foreground(t.Text).Background(rowBg).Render("██")
			swatchW := ansi.StringWidth(swatches)
			availName := max(6, innerW-4-swatchW-2)
			nameStr := truncate(t.Name, availName)
			leftPart := lipgloss.NewStyle().Foreground(bulletFG).Background(rowBg).Bold(active || selected).Render(bullet) +
				lipgloss.NewStyle().Foreground(nameFG).Background(rowBg).Bold(active || selected).Render(nameStr)
			gapW := max(1, innerW-2-ansi.StringWidth(leftPart)-swatchW)
			rowInner := leftPart + lipgloss.NewStyle().Background(rowBg).Render(strings.Repeat(" ", gapW)) + swatches
			if selected {
				content = append(content, highlightLine(rowInner, innerW, th))
			} else {
				content = append(content, surfBg(2)+rowInner)
			}
		} else {
			label := ""
			val := ""
			switch i {
			case 0:
				label = "Album Art"
				val = m.artMode.Label()
			case 1:
				label = "View Mode"
				if m.playerOnly {
					val = "Player Only"
				} else {
					val = "Full UI"
				}
			case 2:
				label = "Audio Quality"
				val = m.quality
			case 3:
				label = "Autoplay Recommendations"
				if m.autoplay {
					val = "On"
				} else {
					val = "Off"
				}
			case 4:
				label = "Shuffle"
				if m.shuffle {
					val = "On"
				} else {
					val = "Off"
				}
			case 5:
				label = "Repeat Mode"
				val = m.repeat.String()
			}
			rowBg := th.Surface
			fg := th.Text
			if selected {
				rowBg = th.HighlightBg
				fg = th.Accent
			}
			leftPart := lipgloss.NewStyle().Foreground(fg).Background(rowBg).Bold(selected).Render(truncate(label, max(6, innerW-14)))
			valPart := lipgloss.NewStyle().Foreground(th.Accent).Background(rowBg).Bold(true).Render(val)
			gapW := max(1, innerW-2-ansi.StringWidth(leftPart)-ansi.StringWidth(valPart))
			rowInner := leftPart + lipgloss.NewStyle().Background(rowBg).Render(strings.Repeat(" ", gapW)) + valPart
			if selected {
				content = append(content, highlightLine(rowInner, innerW, th))
			} else {
				content = append(content, surfBg(2)+rowInner)
			}
		}
	}

	for len(content) < modalH-3 {
		content = append(content, surfBg(innerW))
	}
	hintText := truncate("Tab / ← → Switch tab   ↑ ↓ Move   Enter Toggle   Esc Close", innerW)
	content = append(content, surf(th.Muted, false, hintText)+surfBg(max(0, innerW-ansi.StringWidth(hintText))))

	box := renderRoundedBox(content, modalW, modalH, boxX0+1, th.Accent, th.Surface)
	fullBlank := bgSpan(strings.Repeat(" ", w), th.Bg)
	leftPad := bgSpan(strings.Repeat(" ", boxX0), th.Bg)
	rightPad := bgSpan(strings.Repeat(" ", max(0, w-boxX0-modalW)), th.Bg)

	var out []string
	for y := 0; y < boxY0; y++ {
		out = append(out, fullBlank)
	}
	for _, ln := range box {
		out = append(out, leftPad+ln+rightPad)
	}
	for len(out) < h {
		out = append(out, fullBlank)
	}
	return strings.Join(out, "\n")
}

func wrapInlineTokensWithZones(tokens []string, ids []string, startY, startX, maxWidth int) (string, []rectZone) {
	if len(tokens) == 0 {
		return "", nil
	}
	var rows []string
	var zones []rectZone
	cur := ""
	curX := startX
	curY := startY
	for i, tok := range tokens {
		tw := lipgloss.Width(tok)
		if cur == "" {
			cur = tok
			zones = append(zones, rectZone{id: ids[i], y: curY, x0: curX, x1: curX + tw})
			curX += tw
			continue
		}
		if lipgloss.Width(cur)+1+tw <= maxWidth || maxWidth <= 0 {
			cur += " " + tok
			curX++
			zones = append(zones, rectZone{id: ids[i], y: curY, x0: curX, x1: curX + tw})
			curX += tw
		} else {
			rows = append(rows, cur)
			curY++
			cur = tok
			curX = startX
			zones = append(zones, rectZone{id: ids[i], y: curY, x0: curX, x1: curX + tw})
			curX += tw
		}
	}
	if cur != "" {
		rows = append(rows, cur)
	}
	return strings.Join(rows, "\n"), zones
}

func (m Model) subBarLayout() (string, []rectZone) {
	w := max(24, m.width)
	th := m.styles.Theme
	switch m.tab {
	case TabSearch:
		if m.inCollection {
			return "", nil
		}
		var chips []string
		var ids []string
		for i, f := range searchFilters {
			label := strings.ToUpper(f[:1]) + f[1:]
			if i == m.searchFilter {
				chips = append(chips, m.styles.ChipActive.Render(label))
			} else {
				chips = append(chips, m.styles.ChipInactive.Render(label))
			}
			ids = append(ids, fmt.Sprintf("filter:%d", i))
		}
		searchBox := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(func() lipgloss.Color {
				if m.searchInput.Focused() {
					return th.Accent
				}
				return th.Border
			}()).
			Background(th.Bg).
			Padding(0, 1).
			Width(max(20, w-2)).
			Render(m.searchInput.View())
		boxH := lipgloss.Height(searchBox)
		var zones []rectZone
		for row := 1; row <= boxH; row++ {
			zones = append(zones, rectZone{id: "search-box", y: row, x0: 0, x1: w})
		}
		chipRowStr, chipZones := wrapInlineTokensWithZones(chips, ids, 1+boxH, 1, max(20, w-2))
		zones = append(zones, chipZones...)
		return searchBox + "\n" + bgSpan(" ", th.Bg) + chipRowStr, zones
	case TabLibrary:
		if m.inCollection {
			return "", nil
		}
		labels := []string{"Liked", "History", "Playlists", "Local files"}
		var chips []string
		var ids []string
		for i, l := range labels {
			if LibTab(i) == m.libTab {
				chips = append(chips, m.styles.TabActive.Render(l))
			} else {
				chips = append(chips, m.styles.TabInactive.Render(l))
			}
			ids = append(ids, fmt.Sprintf("lib:%d", i))
		}
		row, zones := wrapInlineTokensWithZones(chips, ids, 1, 1, max(20, w-2))
		hint := m.styles.Muted.Render("[ / ] switch")
		if lipgloss.Width(row)+2+lipgloss.Width(hint) <= w-2 {
			row += bgSpan("  ", th.Bg) + hint
		}
		return bgSpan(" ", th.Bg) + row, zones
	}
	return "", nil
}

func (m Model) renderSubBar() string {
	s, _ := m.subBarLayout()
	return s
}

func containsRTL(s string) bool {
	for _, r := range s {
		if (r >= 0x0590 && r <= 0x08FF) || (r >= 0xFB1D && r <= 0xFDFF) || (r >= 0xFE70 && r <= 0xFEFF) {
			return true
		}
	}
	return false
}

func renderRoundedBox(content []string, outerW, outerH, startCol1Based int, borderColor, fillBg lipgloss.Color) []string {
	if outerW < 6 {
		outerW = 6
	}
	if outerH < 3 {
		outerH = 3
	}
	innerW := outerW - 4
	innerH := outerH - 2

	effFill := fillBg
	if effFill == "" {
		effFill = Themes[0].Bg
	}

	bStyle := lipgloss.NewStyle().Foreground(borderColor)
	padStyle := lipgloss.NewStyle()
	if fillBg != "" {
		bStyle = bStyle.Background(fillBg)
		padStyle = padStyle.Background(fillBg)
	}
	// Spacing U+02D1 has BidiClass=L and blends invisibly into effFill so VTE FriBidi
	// keeps LTR paragraph direction and isolates RTL Urdu/Arabic lyrics inside the panel.
	rtlGuard := lipgloss.NewStyle().Foreground(effFill).Background(effFill).Render("ˑ")

	top := bStyle.Render("╭" + strings.Repeat("─", outerW-2) + "╮")
	bot := bStyle.Render("╰" + strings.Repeat("─", outerW-2) + "╯")
	leftB := bStyle.Render("│")
	rightB := bStyle.Render("│")
	padL := padStyle.Render(" ")
	closeCol := startCol1Based + outerW - 1

	rows := make([]string, 0, outerH)
	rows = append(rows, top)
	for i := 0; i < innerH; i++ {
		raw := ""
		if i < len(content) {
			raw = content[i]
		}
		raw = truncate(raw, innerW)
		visW := safeTermWidth(raw)
		rem := max(0, innerW-visW)
		leftPad := padL
		rightPad := padStyle.Render(strings.Repeat(" ", rem+1))
		if containsRTL(raw) {
			leftPad = rtlGuard
			rightPad = padStyle.Render(strings.Repeat(" ", rem)) + rtlGuard
		}
		// Reset SGR and jump cursor to exact column so HarfBuzz/Indic glyphs never shift │.
		line := leftB + leftPad + raw + rightPad + "\x1b[0m" + fmt.Sprintf("\x1b[%dG", closeCol) + rightB
		rows = append(rows, line)
	}
	rows = append(rows, bot)
	return rows
}

func joinSideBySide(left, right []string, mainOuterW int) string {
	n := max(len(left), len(right))
	out := make([]string, 0, n)
	rightCol := mainOuterW + 2
	sep := " \x1b[0m\x1b[K" + fmt.Sprintf("\x1b[%dG", rightCol)
	for i := 0; i < n; i++ {
		l := ""
		if i < len(left) {
			l = left[i]
		}
		r := ""
		if i < len(right) {
			r = right[i]
		}
		out = append(out, l+sep+r)
	}
	return strings.Join(out, "\n")
}

func highlightLine(styledContent string, innerW int, th Theme) string {
	if innerW <= 3 {
		return styledContent
	}
	visW := safeTermWidth(styledContent)
	if visW > innerW-2 {
		styledContent = truncate(styledContent, innerW-2)
		visW = safeTermWidth(styledContent)
	}
	rem := max(0, innerW-2-visW)
	bar := lipgloss.NewStyle().Foreground(th.Accent).Background(th.HighlightBg).Render("▎")
	space := lipgloss.NewStyle().Background(th.HighlightBg).Render(" ")
	tail := lipgloss.NewStyle().Background(th.HighlightBg).Render(strings.Repeat(" ", rem))
	return bar + space + styledContent + tail
}

func renderTrackBar(width int, ratio float64, th Theme, bg lipgloss.Color) string {
	if width <= 0 {
		return ""
	}
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(ratio * float64(width))
	if ratio > 0 && filled == 0 {
		filled = 1
	}
	if filled > width {
		filled = width
	}
	empty := width - filled
	fStyle := lipgloss.NewStyle().Foreground(th.Accent)
	eStyle := lipgloss.NewStyle().Foreground(th.Border)
	if bg != "" {
		fStyle = fStyle.Background(bg)
		eStyle = eStyle.Background(bg)
	}
	return fStyle.Render(strings.Repeat("━", filled)) + eStyle.Render(strings.Repeat("─", empty))
}

func (m Model) headerLayout() (string, []xZone) {
	w := max(24, m.width)
	th := m.styles.Theme
	compact := w < 80
	logo := m.styles.LogoBadge.Render("♫ RESONA")
	if w < 60 {
		logo = m.styles.LogoBadge.Render("RESONA")
	}

	type navTab struct {
		tab   Tab
		label string
	}
	var tabs []navTab
	if compact {
		tabs = []navTab{
			{TabHome, "1 Home"},
			{TabSearch, "2 Search"},
			{TabLibrary, "3 Lib"},
			{TabLyrics, "4 Lyric"},
		}
		if !m.wideLayout() {
			tabs = append(tabs, navTab{TabQueue, fmt.Sprintf("5 Q(%d)", max(0, m.queue.Len()-m.queue.Index-1))})
		}
	} else {
		tabs = []navTab{
			{TabHome, "1 Home"},
			{TabSearch, "2 Search"},
			{TabLibrary, "3 Library"},
			{TabLyrics, "4 Lyrics"},
		}
		if !m.wideLayout() {
			tabs = append(tabs, navTab{TabQueue, fmt.Sprintf("5 Queue (%d)", max(0, m.queue.Len()-m.queue.Index-1))})
		}
	}

	surfSpace := lipgloss.NewStyle().Background(th.Surface).Render(" ")
	var zones []xZone
	curX := 1 // HeaderBar left Padding(0, 1)
	logoW := lipgloss.Width(logo)
	zones = append(zones, xZone{id: "logo", x0: curX, x1: curX + logoW})
	curX += logoW + 1

	var pills []string
	for _, t := range tabs {
		var rendered string
		if m.tab == t.tab && !m.focusQueue {
			rendered = m.styles.TabActive.Render(t.label)
		} else {
			rendered = m.styles.TabInactive.Render(t.label)
		}
		pw := lipgloss.Width(rendered)
		zones = append(zones, xZone{id: fmt.Sprintf("tab:%d", t.tab), x0: curX, x1: curX + pw})
		curX += pw + 1
		pills = append(pills, rendered)
	}

	left := logo + surfSpace + strings.Join(pills, surfSpace)
	availRight := w - 2 - lipgloss.Width(left) - 1

	surfMuted := lipgloss.NewStyle().Foreground(th.Muted).Background(th.Surface)
	surfAccent := lipgloss.NewStyle().Foreground(th.Accent).Background(th.Surface).Bold(true)
	surfErr := lipgloss.NewStyle().Foreground(th.Error).Background(th.Surface).Bold(true)

	type rightBtn struct {
		id   string
		text string
	}
	var rightBtns []rightBtn
	var right string
	switch {
	case m.toastText != "":
		msg := truncate(m.toastText, max(8, availRight-2))
		if m.toastErr {
			right = surfErr.Render(msg)
		} else {
			right = surfAccent.Render(msg)
		}
	case m.loadingCount > 0 || m.resolving:
		if availRight >= 12 {
			right = m.spinner.View() + surfSpace + surfAccent.Render("Loading…")
		} else if availRight >= 2 {
			right = m.spinner.View()
		}
	case availRight >= 48:
		rightBtns = []rightBtn{
			{id: "right:search", text: "/ Search"},
			{id: "right:player", text: "v Player"},
			{id: "right:settings", text: "o Settings"},
			{id: "right:help", text: "? Help"},
			{id: "right:quit", text: "q Quit"},
		}
	case availRight >= 38:
		rightBtns = []rightBtn{
			{id: "right:search", text: "/ Search"},
			{id: "right:settings", text: "o Settings"},
			{id: "right:help", text: "? Help"},
			{id: "right:quit", text: "q Quit"},
		}
	case availRight >= 24:
		rightBtns = []rightBtn{
			{id: "right:settings", text: "o Theme"},
			{id: "right:help", text: "? Help"},
			{id: "right:quit", text: "q Quit"},
		}
	case availRight >= 12:
		rightBtns = []rightBtn{
			{id: "right:settings", text: "o"},
			{id: "right:help", text: "?"},
			{id: "right:quit", text: "q"},
		}
	}

	if len(rightBtns) > 0 {
		var renderedBtns []string
		for _, b := range rightBtns {
			renderedBtns = append(renderedBtns, surfMuted.Render(b.text))
		}
		right = strings.Join(renderedBtns, surfSpace+surfSpace)
	}

	if lipgloss.Width(right) > max(0, availRight) {
		right = ""
		rightBtns = nil
	}
	gap := max(1, w-2-lipgloss.Width(left)-lipgloss.Width(right))
	line := left + lipgloss.NewStyle().Background(th.Surface).Render(strings.Repeat(" ", gap)) + right
	if len(rightBtns) > 0 {
		rx := 1 + lipgloss.Width(left) + gap
		for _, b := range rightBtns {
			bw := lipgloss.Width(b.text)
			zones = append(zones, xZone{id: b.id, x0: rx, x1: rx + bw})
			rx += bw + 2
		}
	}
	if right == "" {
		line = left
	}
	return m.styles.HeaderBar.Width(w).Render(line), zones
}

func (m Model) renderHeader() string {
	s, _ := m.headerLayout()
	return s
}

func (m Model) lyricsArtSize(w, h int) (cols, rows int, show, showcase bool) {
	if m.artMode == ArtOff || h < 13 || w < 38 {
		return 0, 0, false, false
	}
	if _, hasCur := m.queue.Current(); !hasCur {
		return 0, 0, false, false
	}
	hasLyrics := len(m.lyrics.Lines) > 0 || strings.TrimSpace(m.lyrics.Lyrics) != ""
	if !hasLyrics && h >= 18 && w >= 46 {
		rows = min(10, max(6, (h-7)/2))
		cols = squareArtCols(rows)
		return cols, rows, true, true
	}
	rows = 7
	if h >= 19 && w >= 54 {
		rows = 8
	}
	if h >= 24 && w >= 66 {
		rows = 9
	}
	cols = squareArtCols(rows)
	return cols, rows, true, false
}

func (m Model) lyricsWindow(w, h int) (headLines, avail, footerReserve, start, end, activeIdx int) {
	cur, hasCur := m.queue.Current()
	_, artRows, showArt, showcase := m.lyricsArtSize(w, h)
	if showArt && !showcase {
		headLines = artRows + 1 // art hero rows + divider
	} else {
		headLines = 1
		if hasCur && h >= 7 {
			headLines++
			if cur.Artist != "" && h >= 8 {
				headLines++
			}
		}
		if h >= 5 {
			headLines++
		}
	}
	if h >= 9 {
		footerReserve = 1
	}
	avail = max(1, h-headLines-footerReserve)
	if !showArt && avail >= 8 {
		headLines++
		avail--
	}

	activeIdx = -1
	if len(m.lyrics.Lines) > 0 {
		posMs := int64(m.status.Position * 1000)
		activeIdx = catalog.ActiveLyricIndex(m.lyrics.Lines, posMs)
		if m.lyricsFollow {
			if activeIdx >= 0 {
				start = activeIdx - avail/2
			}
		} else {
			start = m.lyricsScroll
		}
		maxStart := max(0, len(m.lyrics.Lines)-avail)
		if start < 0 {
			start = 0
		}
		if start > maxStart {
			start = maxStart
		}
		end = min(len(m.lyrics.Lines), start+avail)
		return
	}
	if strings.TrimSpace(m.lyrics.Lyrics) != "" {
		rawLines := strings.Split(strings.TrimSpace(m.lyrics.Lyrics), "\n")
		maxStart := max(0, len(rawLines)-avail)
		start = m.lyricsScroll
		if start < 0 {
			start = 0
		}
		if start > maxStart {
			start = maxStart
		}
		end = min(len(rawLines), start+avail)
	}
	return
}

func (m *Model) renderLyricsPane(w, h int) string {
	cur, hasCur := m.queue.Current()
	th := m.styles.Theme

	kickerText := "LYRICS / NOW PLAYING"
	if w < 36 {
		kickerText = "LYRICS"
	}
	kicker := lipgloss.NewStyle().Foreground(th.Accent).Background(th.Bg).Bold(true).Render(kickerText)

	badge := ""
	if len(m.lyrics.Lines) > 0 {
		if m.lyricsFollow {
			badge = lipgloss.NewStyle().Foreground(th.Accent).Background(th.Bg).Render("● SYNCED")
		} else {
			badge = m.styles.Muted.Render("● PAUSED")
		}
	} else if strings.TrimSpace(m.lyrics.Lyrics) != "" {
		badge = m.styles.Muted.Render("● LYRICS")
	}

	artCols, artRows, showArt, showcase := m.lyricsArtSize(w, h)
	var lines []string

	if showArt && !showcase {
		artLines := m.art.Render(cur.ID, m.artMode, artCols, artRows, th, th.Bg)
		infoW := max(12, w-artCols-2)
		topLine := lipgloss.NewStyle().Foreground(th.Accent).Background(th.Bg).Bold(true).Render(truncate(kickerText, max(6, infoW-ansi.StringWidth(badge)-1)))
		if badge != "" && infoW > ansi.StringWidth(topLine)+ansi.StringWidth(badge)+1 {
			topLine += bgSpan(strings.Repeat(" ", infoW-ansi.StringWidth(topLine)-ansi.StringWidth(badge)), th.Bg) + badge
		}
		meta := []string{topLine}
		meta = append(meta, lipgloss.NewStyle().Foreground(th.Text).Background(th.Bg).Bold(true).Render(truncate(cur.Title, infoW)))
		if cur.Artist != "" {
			meta = append(meta, m.styles.Muted.Render(truncate(cur.Artist, infoW)))
		}
		if cur.Album != "" && !strings.EqualFold(strings.TrimSpace(cur.Album), strings.TrimSpace(cur.Title)) {
			meta = append(meta, m.styles.Muted.Render(truncate(cur.Album, infoW)))
		}
		statusBits := []string{}
		if dur := cur.Seconds; dur > 0 {
			statusBits = append(statusBits, catalog.FormatDuration(dur))
		}
		if m.isLiked(cur.ID) {
			statusBits = append(statusBits, "♥ Liked")
		}
		if len(statusBits) > 0 {
			meta = append(meta, m.styles.Muted.Render(truncate(strings.Join(statusBits, " · "), infoW)))
		}
		for r := 0; r < artRows; r++ {
			info := ""
			if r < len(meta) {
				info = meta[r]
			}
			lines = append(lines, artLines[r]+bgSpan("  ", th.Bg)+info)
		}
		lines = append(lines, lipgloss.NewStyle().Foreground(th.Border).Background(th.Bg).Render(strings.Repeat("─", max(8, w))))
	} else {
		topLine := kicker
		if badge != "" && w > lipgloss.Width(kicker)+lipgloss.Width(badge)+1 {
			topLine += bgSpan(strings.Repeat(" ", w-lipgloss.Width(kicker)-lipgloss.Width(badge)), th.Bg) + badge
		}
		lines = []string{topLine}
		if hasCur && h >= 7 {
			lines = append(lines, lipgloss.NewStyle().Foreground(th.Text).Background(th.Bg).Bold(true).Render(truncate(cur.Title, max(8, w))))
			if cur.Artist != "" && h >= 8 {
				lines = append(lines, m.styles.Muted.Render(truncate(cur.Artist, max(8, w))))
			}
		}
		if h >= 5 {
			lines = append(lines, lipgloss.NewStyle().Foreground(th.Border).Background(th.Bg).Render(strings.Repeat("─", max(8, w))))
		}
	}

	_, avail, footerReserve, start, end, active := m.lyricsWindow(w, h)
	if !showArt && len(lines) < h-footerReserve && avail+len(lines)+footerReserve < h {
		lines = append(lines, "")
	}

	if len(m.lyrics.Lines) > 0 {
		m.lyricsScroll = start
		for i := start; i < end; i++ {
			text := strings.TrimSpace(m.lyrics.Lines[i].Text)
			if text == "" {
				text = "· · ·"
			}
			clipped := truncate(text, max(4, w-7))
			if i == active {
				activeStr := lipgloss.NewStyle().Foreground(th.Accent).Background(th.HighlightBg).Bold(true).Render("▶  " + clipped)
				lines = append(lines, highlightLine(activeStr, w, th))
			} else if active >= 0 && i < active {
				lines = append(lines, bgSpan("   ", th.Bg)+m.styles.Muted.Render("·  "+clipped))
			} else {
				lines = append(lines, bgSpan("   ", th.Bg)+m.styles.Muted.Render("·  ")+m.styles.Row.Render(clipped))
			}
		}
	} else if strings.TrimSpace(m.lyrics.Lyrics) != "" {
		rawLines := strings.Split(strings.TrimSpace(m.lyrics.Lyrics), "\n")
		m.lyricsScroll = start
		for i := start; i < end; i++ {
			clipped := truncate(strings.TrimSpace(rawLines[i]), max(4, w-7))
			lines = append(lines, bgSpan("   ", th.Bg)+m.styles.Muted.Render("·  ")+m.styles.Row.Render(clipped))
		}
	} else {
		if showArt && showcase {
			artLines := m.art.Render(cur.ID, m.artMode, artCols, artRows, th, th.Bg)
			padLeft := bgSpan(strings.Repeat(" ", max(0, (w-artCols)/2)), th.Bg)
			lines = append(lines, "")
			for _, al := range artLines {
				lines = append(lines, padLeft+al)
			}
			lines = append(lines, "")
		}
		msg := "Play a song to view synchronized lyrics."
		if hasCur && m.resolving {
			msg = "Loading lyrics…"
		} else if hasCur {
			msg = "No lyrics available for this track."
		}
		if showArt && showcase {
			msgPad := bgSpan(strings.Repeat(" ", max(0, (w-ansi.StringWidth(msg))/2)), th.Bg)
			lines = append(lines, msgPad+m.styles.Muted.Render(truncate(msg, max(8, w))))
		} else {
			lines = append(lines, m.styles.Muted.Render(truncate(msg, max(8, w))))
		}
	}

	if footerReserve > 0 {
		for len(lines) < h-1 {
			lines = append(lines, "")
		}
		hint := "↑ ↓ Scroll lyrics   c Auto-scroll"
		if !m.lyricsFollow {
			hint = "↑ ↓ Scroll lyrics   c Resume sync"
		}
		lines = append(lines, m.styles.Muted.Render(truncate(hint, max(8, w))))
	}
	return clampLines(lines, h)
}

func (m Model) mainListWindow(rowCount, h int) (headLines, avail, footerReserve, start, end int) {
	headLines = 1
	if h >= 5 {
		headLines = 2
	}
	if h >= 9 {
		footerReserve = 1
	}
	avail = max(1, h-headLines-footerReserve)
	if m.cursor >= avail {
		start = m.cursor - avail + 1
	}
	end = min(rowCount, start+avail)
	return
}

func (m Model) mainHintLayout(w int) (string, []xZone) {
	type hintBtn struct {
		id    string
		label string
	}
	btns := []hintBtn{
		{id: "play", label: "Enter Play"},
		{id: "queue", label: "e Queue"},
		{id: "next", label: "N Play next"},
		{id: "like", label: "L Like"},
	}
	if m.inCollection {
		btns = []hintBtn{
			{id: "play", label: "Enter Play"},
			{id: "back", label: "Esc Back"},
			{id: "queue", label: "e Queue"},
			{id: "like", label: "L Like"},
		}
	}
	prefix := "↑ ↓ Move"
	var parts []string
	var zones []xZone
	curX := 0
	if w >= 56 {
		parts = append(parts, prefix)
		curX = ansi.StringWidth(prefix)
	}
	for _, b := range btns {
		bw := ansi.StringWidth(b.label)
		sep := ""
		if curX > 0 {
			sep = "   "
		}
		if curX+len(sep)+bw > w {
			break
		}
		if sep != "" {
			curX += len(sep)
		}
		zones = append(zones, xZone{id: b.id, x0: curX, x1: curX + bw})
		parts = append(parts, b.label)
		curX += bw
	}
	return m.styles.Muted.Render(strings.Join(parts, "   ")), zones
}

func (m *Model) renderMainPane(w, h int) string {
	if m.tab == TabLyrics {
		return m.renderLyricsPane(w, h)
	}

	th := m.styles.Theme
	rows := m.mainRows()
	heading := "DISCOVER"
	switch {
	case m.inCollection:
		heading = "← " + m.collectionTitle
	case m.tab == TabSearch:
		if m.searchQuery != "" {
			heading = "SEARCH · " + m.searchQuery
		} else {
			heading = "SEARCH"
		}
	case m.tab == TabLibrary:
		libNames := []string{"LIKED SONGS", "RECENTLY PLAYED", "PLAYLISTS", "LOCAL FILES"}
		idx := int(m.libTab)
		if idx >= 0 && idx < len(libNames) {
			heading = "LIBRARY · " + libNames[idx]
		} else {
			heading = "LIBRARY"
		}
	}

	trackCount := 0
	for _, r := range rows {
		if !r.Header {
			trackCount++
		}
	}
	rightMeta := ""
	if trackCount > 0 {
		rightMeta = m.styles.Muted.Render(fmt.Sprintf("%d items", trackCount))
	}
	headLeft := lipgloss.NewStyle().Foreground(th.Accent).Background(th.Bg).Bold(true).Render(truncate(heading, max(8, w-lipgloss.Width(rightMeta)-2)))
	headLine := headLeft
	if rightMeta != "" && w > lipgloss.Width(headLeft)+lipgloss.Width(rightMeta)+1 {
		headLine += bgSpan(strings.Repeat(" ", w-lipgloss.Width(headLeft)-lipgloss.Width(rightMeta)), th.Bg) + rightMeta
	}

	lines := []string{headLine}
	if h >= 5 {
		lines = append(lines, lipgloss.NewStyle().Foreground(th.Border).Background(th.Bg).Render(strings.Repeat("─", max(8, w))))
	}

	_, _, footerReserve, start, end := m.mainListWindow(len(rows), h)

	if len(rows) == 0 {
		msg := "No items"
		if m.loadingCount > 0 {
			msg = "Loading…"
		} else if m.tab == TabSearch && m.searchQuery == "" {
			msg = "Press / and type a song, artist, or YouTube URL"
		}
		lines = append(lines, m.styles.Muted.Render(truncate(msg, max(8, w))))
		if footerReserve > 0 {
			for len(lines) < h-1 {
				lines = append(lines, "")
			}
			hintLine, _ := m.mainHintLayout(w)
			lines = append(lines, hintLine)
		}
		return clampLines(lines, h)
	}

	cur, hasCur := m.queue.Current()

	for i := start; i < end; i++ {
		r := rows[i]
		if r.Header {
			lines = append(lines, bgSpan("  ", th.Bg)+lipgloss.NewStyle().Foreground(th.Accent).Background(th.Bg).Bold(true).Render(truncate(r.Label, max(8, w-2))))
			continue
		}
		t := r.Track
		selected := i == m.cursor && !m.focusQueue
		playing := hasCur && cur.ID == t.ID && t.ID != ""

		prefix := "  "
		if selected || playing {
			prefix = "▶ "
		}
		liked := ""
		if m.isLiked(t.ID) {
			liked = " ♥"
		}
		meta := t.Artist
		if meta == "" && t.Kind != "" {
			meta = strings.ToUpper(t.Kind[:1]) + t.Kind[1:]
		}
		dur := t.Duration
		if dur == "" && t.Seconds > 0 {
			dur = catalog.FormatDuration(t.Seconds)
		}

		bodyW := max(8, w-2)
		reserved := ansi.StringWidth(liked)
		if dur != "" {
			reserved += len(dur) + 2
		}

		label := prefix + t.Title
		if meta != "" {
			label += " · " + meta
		}
		clipped := truncate(label, max(6, bodyW-reserved))

		if selected {
			hiTitle := lipgloss.NewStyle().Foreground(th.Accent).Background(th.HighlightBg).Bold(true).Render(truncate(prefix+t.Title, max(6, bodyW-reserved)))
			hiMeta := ""
			remTitle := max(0, bodyW-reserved-safeTermWidth(hiTitle))
			if meta != "" && remTitle > 5 {
				hiMeta = lipgloss.NewStyle().Foreground(th.Muted).Background(th.HighlightBg).Render(truncate(" · "+meta, remTitle))
			}
			hiLiked := ""
			if liked != "" {
				hiLiked = lipgloss.NewStyle().Foreground(th.Liked).Background(th.HighlightBg).Render(liked)
			}
			leftSeg := hiTitle + hiMeta + hiLiked
			if dur != "" {
				if containsRTL(label) {
					leftSeg += lipgloss.NewStyle().Foreground(th.HighlightBg).Background(th.HighlightBg).Render("ˑ")
				}
				gap := max(1, bodyW-safeTermWidth(leftSeg)-len(dur))
				leftSeg += lipgloss.NewStyle().Background(th.HighlightBg).Render(strings.Repeat(" ", gap)) +
					lipgloss.NewStyle().Foreground(th.Muted).Background(th.HighlightBg).Render(dur)
			}
			lines = append(lines, highlightLine(leftSeg, w, th))
		} else if playing {
			leftSeg := m.styles.Accent.Render(clipped)
			if liked != "" {
				leftSeg += m.styles.Liked.Render(liked)
			}
			if dur != "" {
				if containsRTL(clipped) {
					leftSeg += lipgloss.NewStyle().Foreground(th.Bg).Background(th.Bg).Render("ˑ")
				}
				gap := max(1, bodyW-safeTermWidth(leftSeg)-len(dur))
				leftSeg += bgSpan(strings.Repeat(" ", gap), th.Bg) + m.styles.Muted.Render(dur)
			}
			lines = append(lines, bgSpan("  ", th.Bg)+leftSeg)
		} else {
			baseTitle := truncate(prefix+t.Title, max(6, bodyW-reserved))
			leftSeg := m.styles.Row.Render(baseTitle)
			remTitle := max(0, bodyW-reserved-safeTermWidth(baseTitle))
			if meta != "" && remTitle > 5 {
				leftSeg += m.styles.Muted.Render(truncate(" · "+meta, remTitle))
			}
			if liked != "" {
				leftSeg += m.styles.Liked.Render(liked)
			}
			if dur != "" {
				if containsRTL(label) {
					leftSeg += lipgloss.NewStyle().Foreground(th.Bg).Background(th.Bg).Render("ˑ")
				}
				gap := max(1, bodyW-safeTermWidth(leftSeg)-len(dur))
				leftSeg += bgSpan(strings.Repeat(" ", gap), th.Bg) + m.styles.Muted.Render(dur)
			}
			lines = append(lines, bgSpan("  ", th.Bg)+leftSeg)
		}
	}

	if footerReserve > 0 {
		for len(lines) < h-1 {
			lines = append(lines, "")
		}
		hintLine, _ := m.mainHintLayout(w)
		lines = append(lines, hintLine)
	}
	return clampLines(lines, h)
}

func (m Model) queueArtSize(w, h int) (cols, rows int, show bool) {
	if m.artMode == ArtOff || m.tab == TabLyrics || h < 20 || w < 32 {
		return 0, 0, false
	}
	if _, hasCur := m.queue.Current(); !hasCur {
		return 0, 0, false
	}
	return squareArtCols(5), 5, true
}

func (m Model) queueListWindow(w, h int) (headLines, avail, footerReserve, start, end int, twoLine bool, queueHeadY int) {
	_, artRows, showArt := m.queueArtSize(w, h)
	if showArt {
		queueHeadY = artRows + 1 // artRows + divider
		headLines = queueHeadY + 2
	} else {
		queueHeadY = 0
		headLines = 1
		if h >= 5 {
			headLines = 2
		}
	}
	if h >= 9 {
		footerReserve = 1
	}
	avail = max(1, h-headLines-footerReserve)
	focusIdx := m.queue.Index
	if m.focusQueue || m.tab == TabQueue {
		focusIdx = m.queueCursor
	}
	if avail >= 10 {
		twoLine = true
		maxItems := max(1, avail/2)
		if focusIdx >= maxItems {
			start = focusIdx - maxItems + 1
		}
		end = min(m.queue.Len(), start+maxItems)
		return
	}
	if focusIdx >= avail {
		start = focusIdx - avail + 1
	}
	end = min(m.queue.Len(), start+avail)
	return
}

func (m *Model) renderQueuePane(w, h int) string {
	th := m.styles.Theme
	cur, hasCur := m.queue.Current()
	artCols, artRows, showArt := m.queueArtSize(w, h)

	var lines []string
	if showArt && hasCur {
		artLines := m.art.Render(cur.ID, m.artMode, artCols, artRows, th, th.Bg)
		infoW := max(8, w-artCols-2)
		meta := []string{
			lipgloss.NewStyle().Foreground(th.Accent).Background(th.Bg).Bold(true).Render(truncate("NOW PLAYING", infoW)),
			lipgloss.NewStyle().Foreground(th.Text).Background(th.Bg).Bold(true).Render(truncate(cur.Title, infoW)),
			m.styles.Muted.Render(truncate(cur.Artist, infoW)),
		}
		durStr := ""
		if cur.Seconds > 0 {
			durStr = catalog.FormatDuration(cur.Seconds)
		}
		if cur.Album != "" && !strings.EqualFold(strings.TrimSpace(cur.Album), strings.TrimSpace(cur.Title)) {
			meta = append(meta, m.styles.Muted.Render(truncate(cur.Album, infoW)))
		} else if durStr != "" {
			meta = append(meta, m.styles.Muted.Render(durStr))
		}
		if m.isLiked(cur.ID) {
			meta = append(meta, lipgloss.NewStyle().Foreground(th.Liked).Background(th.Bg).Render("♥ Liked"))
		}
		for r := 0; r < artRows; r++ {
			info := ""
			if r < len(meta) {
				info = meta[r]
			}
			lines = append(lines, artLines[r]+bgSpan("  ", th.Bg)+info)
		}
		lines = append(lines, lipgloss.NewStyle().Foreground(th.Border).Background(th.Bg).Render(strings.Repeat("─", max(8, w))))
	}

	title := lipgloss.NewStyle().Foreground(th.Text).Background(th.Bg).Bold(true).Render("PLAY QUEUE")
	rightBadge := ""
	if m.autoplay {
		if w >= 30 {
			rightBadge = m.styles.Accent.Render("Autoplay") + m.styles.Muted.Render(" · UP NEXT")
		} else {
			rightBadge = m.styles.Accent.Render("Autoplay")
		}
	} else if w >= 22 {
		rightBadge = m.styles.Muted.Render("UP NEXT")
	}

	headLine := title
	if rightBadge != "" && w > lipgloss.Width(title)+lipgloss.Width(rightBadge)+1 {
		headLine += bgSpan(strings.Repeat(" ", w-lipgloss.Width(title)-lipgloss.Width(rightBadge)), th.Bg) + rightBadge
	} else if rightBadge != "" && m.autoplay {
		headLine = title + bgSpan(" ", th.Bg) + m.styles.Accent.Render("Autoplay")
	}

	lines = append(lines, headLine)
	if h >= 5 {
		lines = append(lines, lipgloss.NewStyle().Foreground(th.Border).Background(th.Bg).Render(strings.Repeat("─", max(8, w))))
	}

	_, _, footerReserve, start, end, twoLine, _ := m.queueListWindow(w, h)

	if m.queue.Len() == 0 {
		lines = append(lines, m.styles.Muted.Render(truncate("Queue is empty", max(8, w))))
		if footerReserve > 0 {
			for len(lines) < h-1 {
				lines = append(lines, "")
			}
			lines = append(lines, m.styles.Muted.Render(truncate("Tab Switch focus   Enter Play", max(8, w))))
		}
		return clampLines(lines, h)
	}

	if twoLine {
		for i := start; i < end; i++ {
			it := m.queue.Items[i]
			playing := i == m.queue.Index
			selected := (m.focusQueue || m.tab == TabQueue) && i == m.queueCursor
			cardHighlight := selected || (!(m.focusQueue || m.tab == TabQueue) && playing)

			num := fmt.Sprintf("%02d", i+1)
			if playing {
				num = "▶ "
			}
			artist := it.Artist
			if artist == "" {
				if it.QueueOrigin == queue.OriginAutoplay {
					artist = "Autoplay"
				} else {
					artist = "Resona"
				}
			}

			textW := max(4, w-7)
			clippedTitle := truncate(it.Title, textW)
			clippedArtist := truncate(artist, textW)

			if cardHighlight {
				numFg := th.Muted
				titleFg := th.Text
				if playing || selected {
					numFg = th.Accent
					titleFg = th.Accent
				}
				line1 := lipgloss.NewStyle().Foreground(numFg).Background(th.HighlightBg).Bold(true).Render(num) +
					lipgloss.NewStyle().Background(th.HighlightBg).Render("  ") +
					lipgloss.NewStyle().Foreground(titleFg).Background(th.HighlightBg).Bold(true).Render(clippedTitle)
				line2 := lipgloss.NewStyle().Foreground(th.Muted).Background(th.HighlightBg).Render("    " + clippedArtist)
				lines = append(lines, highlightLine(line1, w, th), highlightLine(line2, w, th))
			} else {
				numStr := m.styles.Muted.Render(num)
				if playing {
					numStr = m.styles.Accent.Render(num)
				}
				line1 := bgSpan("  ", th.Bg) + numStr + bgSpan("  ", th.Bg) + m.styles.Row.Render(clippedTitle)
				line2 := bgSpan("      ", th.Bg) + m.styles.Muted.Render(clippedArtist)
				lines = append(lines, line1, line2)
			}
		}
	} else {
		for i := start; i < end; i++ {
			it := m.queue.Items[i]
			playing := i == m.queue.Index
			selected := (m.focusQueue || m.tab == TabQueue) && i == m.queueCursor
			mark := fmt.Sprintf("%02d ", i+1)
			if playing {
				mark = "▶  "
			}
			label := truncate(mark+it.Title+" · "+it.Artist, max(6, w-2))
			if selected || (!(m.focusQueue || m.tab == TabQueue) && playing) {
				lines = append(lines, highlightLine(lipgloss.NewStyle().Foreground(th.Accent).Background(th.HighlightBg).Bold(true).Render(label), w, th))
			} else if playing {
				lines = append(lines, bgSpan("  ", th.Bg)+m.styles.Accent.Render(label))
			} else {
				lines = append(lines, bgSpan("  ", th.Bg)+m.styles.Row.Render(label))
			}
		}
	}

	if footerReserve > 0 {
		for len(lines) < h-1 {
			lines = append(lines, "")
		}
		lines = append(lines, m.styles.Muted.Render(truncate("Tab Switch focus   Enter Play", max(8, w))))
	}
	return clampLines(lines, h)
}

func (m Model) playerLayout() (string, []xZone, int, int) {
	outerW := max(24, m.width)
	innerW := max(16, outerW-4)
	th := m.styles.Theme

	surf := func(fg lipgloss.Color, bold bool, s string) string {
		st := lipgloss.NewStyle().Foreground(fg).Background(th.Surface)
		if bold {
			st = st.Bold(true)
		}
		return st.Render(s)
	}
	surfBg := func(n int) string {
		if n <= 0 {
			return ""
		}
		return lipgloss.NewStyle().Background(th.Surface).Render(strings.Repeat(" ", n))
	}

	cur, ok := m.queue.Current()
	title := "Nothing playing"
	artist := ""
	if ok {
		title = cur.Title
		artist = cur.Artist
	}
	stateGlyph := "■"
	if m.resolving {
		stateGlyph = m.spinner.View()
	} else if !ok {
		stateGlyph = "■"
	} else if m.status.Playing {
		stateGlyph = "▶"
	} else if m.status.Paused {
		stateGlyph = "⏸"
	}

	pos := int(m.status.Position)
	dur := int(m.status.Duration)
	if dur == 0 && ok {
		dur = cur.Seconds
	}
	ratio := 0.0
	if dur > 0 {
		ratio = m.status.Position / float64(dur)
		if ratio < 0 {
			ratio = 0
		}
		if ratio > 1 {
			ratio = 1
		}
	}

	type seg struct {
		id  string
		gap int
		str string
	}
	var modeSegs []seg
	volLabel := fmt.Sprintf("VOL %3.0f%%", m.volume)
	if m.muted {
		volLabel = "VOL MUTE"
	}
	modeSegs = append(modeSegs, seg{id: "vol", gap: 0, str: surf(th.Muted, false, volLabel)})
	if outerW >= 62 {
		autoLabel := "[AUTO]"
		autoFG := th.Muted
		if m.autoplay {
			autoFG = th.Accent
		}
		modeSegs = append(modeSegs, seg{id: "auto", gap: 2, str: surf(autoFG, false, autoLabel)})
		if m.shuffle {
			modeSegs = append(modeSegs, seg{id: "shuf", gap: 1, str: surf(th.Accent, false, "[SHUF]")})
		}
		if m.repeat != queue.RepeatOff {
			modeSegs = append(modeSegs, seg{id: "rep", gap: 1, str: surf(th.Accent, false, "[REP:"+m.repeat.String()+"]")})
		}
	}
	if ok && m.isLiked(cur.ID) {
		modeSegs = append(modeSegs, seg{id: "like", gap: 1, str: surf(th.Liked, false, "♥")})
	} else if ok && outerW >= 72 {
		modeSegs = append(modeSegs, seg{id: "like", gap: 1, str: surf(th.Muted, false, "♡")})
	}

	var modesBuilder strings.Builder
	for _, s := range modeSegs {
		modesBuilder.WriteString(surfBg(s.gap))
		modesBuilder.WriteString(s.str)
	}
	modes := modesBuilder.String()

	center := ""
	var centerSegs []seg
	if innerW >= 80 {
		playCtr := "■"
		if ok {
			if m.status.Playing {
				playCtr = "▶"
			} else {
				playCtr = "⏸"
			}
		}
		centerSegs = []seg{
			{id: "prev", gap: 0, str: surf(th.Muted, false, "|<")},
			{id: "play", gap: 3, str: surf(th.Text, true, playCtr)},
			{id: "next", gap: 3, str: surf(th.Muted, false, ">|")},
		}
		var cb strings.Builder
		for _, s := range centerSegs {
			cb.WriteString(surfBg(s.gap))
			cb.WriteString(s.str)
		}
		center = cb.String()
	}

	modesW := ansi.StringWidth(modes)
	centerW := ansi.StringWidth(center)
	leftMax := innerW - modesW - 2
	if centerW > 0 {
		leftMax = max(10, (innerW-centerW)/2-2)
	}
	titleFG := th.Muted
	if ok {
		titleFG = th.Accent
	}
	leftStr := surf(titleFG, ok, truncate(stateGlyph+"  "+title, max(8, leftMax)))
	leftW := ansi.StringWidth(leftStr)

	var zones []xZone
	xOff := 2 // '│' + ' '
	zones = append(zones, xZone{id: "now", x0: xOff, x1: xOff + leftW})

	var topLine string
	if centerW > 0 {
		centerPos := max(leftW+2, (innerW-centerW)/2)
		gapL := max(1, centerPos-leftW)
		gapR := max(1, innerW-leftW-gapL-centerW-modesW)
		topLine = leftStr + surfBg(gapL) + center + surfBg(gapR) + modes

		cx := xOff + leftW + gapL
		for _, s := range centerSegs {
			cx += s.gap
			sw := ansi.StringWidth(s.str)
			zones = append(zones, xZone{id: s.id, x0: cx, x1: cx + sw})
			cx += sw
		}
		mx := xOff + leftW + gapL + centerW + gapR
		for _, s := range modeSegs {
			mx += s.gap
			sw := ansi.StringWidth(s.str)
			zones = append(zones, xZone{id: s.id, x0: mx, x1: mx + sw})
			mx += sw
		}
	} else {
		gap := max(1, innerW-leftW-modesW)
		topLine = leftStr + surfBg(gap) + modes
		mx := xOff + leftW + gap
		for _, s := range modeSegs {
			mx += s.gap
			sw := ansi.StringWidth(s.str)
			zones = append(zones, xZone{id: s.id, x0: mx, x1: mx + sw})
			mx += sw
		}
	}

	posStr := catalog.FormatDuration(pos)
	durStr := catalog.FormatDuration(dur)
	artistSeg := ""
	artistW := 0
	if artist != "" && innerW >= 64 {
		clippedArtist := truncate(artist, min(26, innerW/4))
		artistSeg = surf(th.Muted, false, clippedArtist) + surfBg(3)
		artistW = safeTermWidth(artistSeg)
	}
	barW := max(8, innerW-artistW-len(posStr)-len(durStr)-4)
	barX0 := 2 + artistW + len(posStr) + 2
	botLine := artistSeg +
		surf(th.Muted, false, posStr) +
		surfBg(2) +
		renderTrackBar(barW, ratio, th, th.Surface) +
		surfBg(2) +
		surf(th.Muted, false, durStr)

	box := renderRoundedBox([]string{topLine, botLine}, outerW, 4, 1, th.Border, th.Surface)
	for i := range box {
		box[i] += "\x1b[K"
	}
	return strings.Join(box, "\n"), zones, barX0, barW
}

func (m Model) renderPlayerBar() string {
	s, _, _, _ := m.playerLayout()
	return s
}

func (m Model) footerLayout() (string, []xZone) {
	w := max(24, m.width)
	type fBtn struct {
		id    string
		label string
	}
	var btns []fBtn
	if w < 86 {
		btns = []fBtn{
			{id: "play", label: "SPACE Play/Pause"},
			{id: "prev", label: "p Prev"},
			{id: "next", label: "n Next"},
			{id: "seek-back", label: "←"},
			{id: "seek-fwd", label: "→ Seek"},
			{id: "vol-down", label: "-"},
			{id: "vol-up", label: "+ Vol"},
			{id: "focus", label: "Tab Focus"},
		}
	} else {
		btns = []fBtn{
			{id: "play", label: "SPACE Play/Pause"},
			{id: "next", label: "n Next"},
			{id: "prev", label: "p Previous"},
			{id: "seek-back", label: "←"},
			{id: "seek-fwd", label: "→ Seek"},
			{id: "vol-down", label: "-"},
			{id: "vol-up", label: "+ Volume"},
			{id: "like", label: "L Favorite"},
			{id: "focus", label: "Tab Focus"},
		}
	}

	var zones []xZone
	var out strings.Builder
	out.WriteString(" ")
	curX := 1
	maxX := max(8, w-1)
	for i, b := range btns {
		sep := "   "
		if i == 0 {
			sep = ""
		} else if b.id == "seek-fwd" || b.id == "vol-up" {
			sep = " "
		}
		lw := ansi.StringWidth(b.label)
		if curX+len(sep)+lw > maxX {
			break
		}
		if sep != "" {
			out.WriteString(sep)
			curX += len(sep)
		}
		zones = append(zones, xZone{id: b.id, x0: curX, x1: curX + lw})
		out.WriteString(b.label)
		curX += lw
	}
	return m.styles.Muted.Render(out.String()), zones
}

func (m Model) renderFooterBar() string {
	s, _ := m.footerLayout()
	return s
}

func (m Model) cmdHome() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), catalog.DefaultTimeout())
		defer cancel()
		sections, err := m.client.Home(ctx)
		return homeLoadedMsg{Sections: sections, Err: err}
	}
}

func (m Model) cmdSearch(query, filter string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), catalog.DefaultTimeout())
		defer cancel()
		items, err := m.client.Search(ctx, query, filter, 30)
		return searchLoadedMsg{Query: query, Filter: filter, Items: items, Err: err}
	}
}

func (m Model) cmdOpenAlbum(item catalog.Track) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), catalog.DefaultTimeout())
		defer cancel()
		id := item.BrowseID
		if id == "" {
			id = item.ID
		}
		resp, err := m.client.Album(ctx, id)
		title := resp.Title
		if title == "" {
			title = item.Title
		}
		return collectionLoadedMsg{Title: title, Items: resp.Items, Err: err, Push: true}
	}
}

func (m Model) cmdOpenPlaylist(item catalog.Track) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), catalog.DefaultTimeout())
		defer cancel()
		id := item.BrowseID
		if id == "" {
			id = item.ID
		}
		resp, err := m.client.Playlist(ctx, id, 100)
		title := resp.Title
		if title == "" {
			title = item.Title
		}
		return collectionLoadedMsg{Title: title, Items: resp.Items, Err: err, Push: true}
	}
}

func (m Model) cmdOpenArtist(item catalog.Track) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), catalog.DefaultTimeout())
		defer cancel()
		id := item.BrowseID
		if id == "" {
			id = item.ArtistID
		}
		if id == "" {
			id = item.ID
		}
		resp, err := m.client.Artist(ctx, id)
		var items []catalog.Track
		for _, s := range resp.Sections {
			items = append(items, s.Items...)
		}
		title := resp.Title
		if title == "" {
			title = item.Title
		}
		return collectionLoadedMsg{Title: title, Items: items, Err: err, Push: true}
	}
}

func (m Model) cmdOpenLink(rawURL string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), catalog.DefaultTimeout())
		defer cancel()
		resp, err := m.client.Link(ctx, rawURL)
		title := resp.Title
		if title == "" {
			title = "YouTube Link"
		}
		return collectionLoadedMsg{Title: title, Items: resp.Items, Err: err, Push: false}
	}
}

func (m Model) cmdResolveAndPlay(token uint64, t catalog.Track) tea.Cmd {
	return func() tea.Msg {
		if t.LocalPath != "" {
			return streamReadyMsg{Token: token, Track: t, Stream: catalog.StreamResult{File: t.LocalPath}}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		res, err := m.client.Resolve(ctx, t.VideoID, m.quality)
		return streamReadyMsg{Token: token, Track: t, Stream: res, Err: err}
	}
}

func (m Model) cmdBufferAndPlay(token uint64, t catalog.Track) tea.Cmd {
	return func() tea.Msg {
		dir := filepath.Join(os.TempDir(), fmt.Sprintf("resona-cli-buffer-%d", os.Getuid()))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return streamReadyMsg{Token: token, Track: t, Err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		res, err := m.client.Buffer(ctx, t.VideoID, dir, m.quality)
		return streamReadyMsg{Token: token, Track: t, Stream: res, Err: err}
	}
}

func (m Model) cmdRadio(token uint64, seed catalog.Track, advance, manual bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), catalog.DefaultTimeout())
		defer cancel()
		items, err := m.client.Radio(ctx, seed)
		return radioLoadedMsg{
			Token:   token,
			SeedID:  seed.ID,
			Items:   items,
			Advance: advance,
			Manual:  manual,
			Err:     err,
		}
	}
}

func (m Model) cmdFetchLyrics(token uint64, t catalog.Track) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := m.client.Lyrics(ctx, t)
		return lyricsLoadedMsg{Token: token, Result: res, Err: err}
	}
}

func (m Model) cmdFetchArt(token uint64, t catalog.Track) tea.Cmd {
	return func() tea.Msg {
		if t.ID == "" {
			return nil
		}
		if m.art != nil && m.art.Image(t.ID) != nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		img := resolveTrackArtImage(ctx, t)
		if img == nil {
			return nil
		}
		return artLoadedMsg{Token: token, TrackID: t.ID, Img: img}
	}
}

func formatMediaTitle(t catalog.Track) string {
	title := strings.TrimSpace(t.Title)
	artist := strings.TrimSpace(t.Artist)
	if title != "" && artist != "" {
		return title + " — " + artist
	}
	return title
}

func (m *Model) syncMPRIS() {
	if m.mpris == nil {
		return
	}
	cur, ok := m.queue.Current()
	hasQueue := m.queue.Len() > 0
	m.mpris.Sync(mpris.Snapshot{
		Token:         m.queue.Token,
		HasTrack:      ok,
		Track:         cur,
		Playing:       m.status.Playing,
		Paused:        m.status.Paused || (ok && !m.status.Playing && m.resolving),
		PositionSec:   m.status.Position,
		DurationSec:   m.status.Duration,
		Volume:        m.volume,
		Speed:         m.status.Speed,
		Shuffle:       m.shuffle,
		Repeat:        m.repeat,
		CanGoNext:     hasQueue,
		CanGoPrevious: hasQueue,
	})
}

func (m *Model) handleMPRISAction(act mpris.Action) tea.Cmd {
	switch act.Kind {
	case mpris.ActionQuit:
		return tea.Quit
	case mpris.ActionPlay:
		if m.player != nil && m.queue.Len() > 0 {
			if m.status.Idle && !m.resolving {
				return m.startCurrentPlayback()
			}
			_ = m.player.SetPaused(false)
			m.status.Paused = false
			m.status.Playing = true
		}
	case mpris.ActionPause:
		if m.player != nil && m.queue.Len() > 0 {
			_ = m.player.SetPaused(true)
			m.status.Playing = false
			m.status.Paused = true
		}
	case mpris.ActionPlayPause:
		if m.player != nil && m.queue.Len() > 0 {
			_ = m.player.TogglePause()
			m.status.Paused = !m.status.Paused
			m.status.Playing = !m.status.Paused && !m.status.Idle
		}
	case mpris.ActionStop:
		if m.player != nil {
			_ = m.player.Stop()
			m.status.Playing = false
			m.status.Paused = false
			m.status.Idle = true
			m.status.Position = 0
		}
	case mpris.ActionNext:
		return m.advanceNext()
	case mpris.ActionPrevious:
		seekStart, moved := m.queue.Previous(m.status.Position)
		if seekStart && m.player != nil {
			_ = m.player.SeekTo(0)
			m.status.Position = 0
			m.mpris.EmitSeeked(0)
		} else if moved {
			return m.startCurrentPlayback()
		}
	case mpris.ActionSeekOffset:
		if m.player != nil && m.queue.Len() > 0 {
			pos := maxF(0, m.status.Position+float64(act.OffsetUs)/1_000_000)
			if m.status.Duration > 0 && pos > m.status.Duration {
				pos = m.status.Duration
			}
			_ = m.player.SeekTo(pos)
			m.status.Position = pos
			m.mpris.EmitSeeked(pos)
		}
	case mpris.ActionSetPosition:
		if m.player != nil && m.queue.Len() > 0 {
			pos := maxF(0, float64(act.PositionUs)/1_000_000)
			if m.status.Duration > 0 && pos > m.status.Duration {
				pos = m.status.Duration
			}
			_ = m.player.SeekTo(pos)
			m.status.Position = pos
			m.mpris.EmitSeeked(pos)
		}
	case mpris.ActionSetShuffle:
		m.shuffle = act.Shuffle
	case mpris.ActionSetLoopStatus:
		switch act.LoopStatus {
		case "Track":
			m.repeat = queue.RepeatTrack
		case "Playlist":
			m.repeat = queue.RepeatQueue
		default:
			m.repeat = queue.RepeatOff
		}
		return m.maybePrefetchAutoplay()
	case mpris.ActionSetVolume:
		vol := minF(100, maxF(0, act.Volume*100))
		m.volume = vol
		m.muted = vol == 0
		if vol > 0 {
			m.prevVolume = vol
		}
		if m.player != nil {
			_ = m.player.SetVolume(vol)
		}
	case mpris.ActionSetRate:
		if m.player != nil {
			_ = m.player.SetSpeed(act.Rate)
		}
	}
	return nil
}

// safeTermWidth returns the worst-case terminal column width across both grapheme-cluster
// terminals (Kitty/Ghostty) and per-codepoint wcwidth terminals (VTE/GNOME Console kgx),
// preventing Devanagari/Indic Mc marks and Virama conjuncts from overflowing line borders.
func safeTermWidth(s string) int {
	w := ansi.StringWidth(s)
	stripped := ansi.Strip(s)
	hasIndicOrCombining := false
	for _, r := range stripped {
		if r >= 0x0900 && r <= 0x1FFF || unicode.Is(unicode.Mc, r) {
			hasIndicOrCombining = true
			break
		}
	}
	if !hasIndicOrCombining {
		return w
	}
	vteW := 0
	for _, r := range stripped {
		if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		rw := ansi.StringWidth(string(r))
		if rw < 1 {
			rw = 1
		}
		vteW += rw
	}
	if vteW > w {
		return vteW
	}
	return w
}

func truncate(s string, maxWidth int) string {
	if maxWidth <= 1 {
		return ""
	}
	if safeTermWidth(s) <= maxWidth {
		return s
	}
	out := ansi.Truncate(s, maxWidth, "…")
	lim := maxWidth
	for lim > 1 && safeTermWidth(out) > maxWidth {
		lim -= max(1, (safeTermWidth(out)-maxWidth+1)/2)
		if lim < 1 {
			lim = 1
		}
		out = ansi.Truncate(s, lim, "…")
	}
	return out
}

// squareArtCols converts a row height into terminal columns calibrated for monospace
// ~2.18:1 cell height-to-width aspect ratio so album art renders as a true 1:1 square.
func squareArtCols(rows int) int {
	if rows <= 0 {
		return 0
	}
	return max(4, int(math.Round(float64(rows)*2.18)))
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
