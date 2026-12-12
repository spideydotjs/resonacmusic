package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type Track struct {
	ID          string `json:"id"`
	VideoID     string `json:"videoId,omitempty"`
	BrowseID    string `json:"browseId,omitempty"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	ArtistID    string `json:"artistId,omitempty"`
	Album       string `json:"album,omitempty"`
	AlbumID     string `json:"albumId,omitempty"`
	Art         string `json:"art,omitempty"`
	Duration    string `json:"duration,omitempty"`
	Seconds     int    `json:"seconds,omitempty"`
	DiscNumber  int    `json:"discNumber,omitempty"`
	Explicit    bool   `json:"explicit,omitempty"`
	Available   bool   `json:"available"`
	LocalPath   string `json:"localPath,omitempty"`
	Source      string `json:"source,omitempty"`
	QueueOrigin string `json:"_queueOrigin,omitempty"`
}

func (t Track) Playable() bool {
	if t.Kind != "" && t.Kind != "song" && t.Kind != "video" && !strings.HasPrefix(t.ID, "local_") {
		return false
	}
	if t.VideoID != "" {
		return true
	}
	if t.LocalPath != "" && filepath.IsAbs(t.LocalPath) {
		return true
	}
	return false
}

type Section struct {
	Title string  `json:"title"`
	Items []Track `json:"items"`
}

type LyricLine struct {
	Start int64  `json:"start"`
	End   int64  `json:"end"`
	Text  string `json:"text"`
}

type LyricsResult struct {
	Lyrics string      `json:"lyrics"`
	Lines  []LyricLine `json:"lines"`
	Source string      `json:"source"`
	LRC    string      `json:"lrc,omitempty"`
}

type StreamResult struct {
	URL     string            `json:"url"`
	File    string            `json:"file"`
	Headers map[string]string `json:"headers"`
	Seconds float64           `json:"seconds"`
}

type CollectionResponse struct {
	Title    string    `json:"title"`
	Artist   string    `json:"artist"`
	Year     string    `json:"year"`
	Art      string    `json:"art"`
	Items    []Track   `json:"items"`
	Sections []Section `json:"sections"`
	Total    int       `json:"total"`
}

type Playlist struct {
	ID     string  `json:"id"`
	Title  string  `json:"title"`
	Tracks []Track `json:"tracks"`
}

type LibraryData struct {
	Favorites   []Track        `json:"favorites"`
	History     []Track        `json:"history"`
	Playlists   []Playlist     `json:"playlists"`
	LocalTracks []Track        `json:"localTracks"`
	Extra       map[string]any `json:"-"`
}

type Client struct {
	Python string
	Helper string
}

func NewClient() *Client {
	return &Client{
		Python: findPython(),
		Helper: findHelper(),
	}
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func findHelper() string {
	if env := firstEnv("RESONA_HELPER", "SUNG_HELPER"); env != "" {
		return env
	}
	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, "..", "helper", "catalog.py"),
			filepath.Join(dir, "..", "lib", "resona", "catalog.py"),
			filepath.Join(dir, "..", "lib", "sung", "catalog.py"),
			filepath.Join(dir, "helper", "catalog.py"),
		)
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(wd, "helper", "catalog.py"),
			filepath.Join(wd, "..", "helper", "catalog.py"),
		)
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(home, ".local", "lib", "resona", "catalog.py"),
			filepath.Join(home, ".local", "lib", "sung", "catalog.py"),
		)
	}
	for _, c := range candidates {
		if fileExists(c) {
			return c
		}
	}
	return "helper/catalog.py"
}

func findPython() string {
	if env := firstEnv("RESONA_PYTHON", "SUNG_PYTHON"); env != "" {
		return env
	}
	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if runtime.GOOS == "windows" {
			candidates = append(candidates,
				filepath.Join(dir, "runtime", "Scripts", "python.exe"),
				filepath.Join(dir, "..", "runtime", "Scripts", "python.exe"),
			)
		}
		candidates = append(candidates,
			filepath.Join(dir, "..", "runtime", "bin", "python"),
			filepath.Join(dir, "..", "lib", "resona", "runtime", "bin", "python"),
			filepath.Join(dir, "..", "lib", "sung", "runtime", "bin", "python"),
		)
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(wd, "runtime", "bin", "python"),
			filepath.Join(wd, "..", "runtime", "bin", "python"),
		)
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(home, ".local", "lib", "resona", "runtime", "bin", "python"),
			filepath.Join(home, ".local", "lib", "sung", "runtime", "bin", "python"),
		)
	}
	for _, c := range candidates {
		if fileExists(c) {
			return c
		}
	}
	return "python3"
}

func (c *Client) call(ctx context.Context, req map[string]any, out any) error {
	if !fileExists(c.Helper) {
		return fmt.Errorf("catalog helper not found (%s)", c.Helper)
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, c.Python, c.Helper)
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil && stdout.Len() == 0 {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("helper failed: %s", msg)
	}

	var envelope struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	raw := stdout.Bytes()
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("invalid helper response: %w", err)
	}
	if !envelope.OK {
		if envelope.Error == "" {
			envelope.Error = "request failed"
		}
		return errors.New(envelope.Error)
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func (c *Client) Home(ctx context.Context) ([]Section, error) {
	var resp struct {
		Sections []Section `json:"sections"`
	}
	err := c.call(ctx, map[string]any{"op": "home"}, &resp)
	return resp.Sections, err
}

func (c *Client) Search(ctx context.Context, query, filter string, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 30
	}
	var resp struct {
		Items []Track `json:"items"`
	}
	err := c.call(ctx, map[string]any{
		"op":     "search",
		"query":  strings.TrimSpace(query),
		"filter": filter,
		"limit":  limit,
	}, &resp)
	return resp.Items, err
}

func (c *Client) Album(ctx context.Context, id string) (CollectionResponse, error) {
	var resp CollectionResponse
	err := c.call(ctx, map[string]any{"op": "album", "id": id}, &resp)
	return resp, err
}

func (c *Client) Playlist(ctx context.Context, id string, limit int) (CollectionResponse, error) {
	if limit <= 0 {
		limit = 100
	}
	var resp CollectionResponse
	err := c.call(ctx, map[string]any{"op": "playlist", "id": id, "limit": limit}, &resp)
	return resp, err
}

func (c *Client) Artist(ctx context.Context, id string) (CollectionResponse, error) {
	var resp CollectionResponse
	err := c.call(ctx, map[string]any{"op": "artist", "id": id}, &resp)
	return resp, err
}

func (c *Client) Link(ctx context.Context, rawURL string) (CollectionResponse, error) {
	var resp CollectionResponse
	err := c.call(ctx, map[string]any{"op": "link", "url": strings.TrimSpace(rawURL)}, &resp)
	return resp, err
}

func (c *Client) Radio(ctx context.Context, seed Track) ([]Track, error) {
	var resp struct {
		Items []Track `json:"items"`
	}
	err := c.call(ctx, map[string]any{
		"op":     "radio",
		"id":     seed.VideoID,
		"title":  seed.Title,
		"artist": seed.Artist,
	}, &resp)
	return resp.Items, err
}

func (c *Client) Resolve(ctx context.Context, videoID, quality string) (StreamResult, error) {
	var resp StreamResult
	err := c.call(ctx, map[string]any{
		"op":      "resolve",
		"id":      videoID,
		"quality": quality,
	}, &resp)
	return resp, err
}

func (c *Client) Buffer(ctx context.Context, videoID, dir, quality string) (StreamResult, error) {
	var resp StreamResult
	err := c.call(ctx, map[string]any{
		"op":        "buffer",
		"id":        videoID,
		"directory": dir,
		"quality":   quality,
	}, &resp)
	return resp, err
}

func (c *Client) Lyrics(ctx context.Context, track Track) (LyricsResult, error) {
	var resp LyricsResult
	err := c.call(ctx, map[string]any{
		"op":       "lyrics",
		"id":       track.VideoID,
		"title":    track.Title,
		"artist":   track.Artist,
		"album":    track.Album,
		"seconds":  track.Seconds,
		"fallback": true,
	}, &resp)
	if err == nil && len(resp.Lines) == 0 && resp.LRC != "" {
		resp.Lines = ParseLRC(resp.LRC, int64(track.Seconds)*1000)
		if resp.Lyrics == "" {
			var lines []string
			for _, l := range resp.Lines {
				lines = append(lines, l.Text)
			}
			resp.Lyrics = strings.Join(lines, "\n")
		}
	}
	return resp, err
}

var lrcTagRe = regexp.MustCompile(`\[(\d+):(\d{1,2})(?:[.:](\d{1,3}))?\]`)

func ParseLRC(raw string, totalMs int64) []LyricLine {
	var parsed []LyricLine
	for _, line := range strings.Split(raw, "\n") {
		matches := lrcTagRe.FindAllStringSubmatchIndex(line, -1)
		if len(matches) == 0 {
			continue
		}
		lastEnd := matches[len(matches)-1][1]
		text := strings.TrimSpace(line[lastEnd:])
		for _, m := range matches {
			min, _ := strconv.ParseInt(line[m[2]:m[3]], 10, 64)
			sec, _ := strconv.ParseInt(line[m[4]:m[5]], 10, 64)
			var ms int64
			if m[6] >= 0 {
				frac := line[m[6]:m[7]]
				val, _ := strconv.ParseInt(frac, 10, 64)
				switch len(frac) {
				case 1:
					ms = val * 100
				case 2:
					ms = val * 10
				default:
					ms = val
				}
			}
			start := min*60000 + sec*1000 + ms
			parsed = append(parsed, LyricLine{Start: start, Text: text})
		}
	}
	// Sort by start time
	for i := 1; i < len(parsed); i++ {
		for j := i; j > 0 && parsed[j].Start < parsed[j-1].Start; j-- {
			parsed[j], parsed[j-1] = parsed[j-1], parsed[j]
		}
	}
	for i := range parsed {
		if i+1 < len(parsed) {
			parsed[i].End = parsed[i+1].Start
		} else if totalMs > parsed[i].Start {
			parsed[i].End = totalMs
		}
	}
	return parsed
}

func ActiveLyricIndex(lines []LyricLine, posMs int64) int {
	if len(lines) == 0 {
		return -1
	}
	idx := -1
	for i, l := range lines {
		if l.Start <= posMs {
			idx = i
		} else {
			break
		}
	}
	if idx >= 0 && lines[idx].End > 0 && posMs >= lines[idx].End {
		return -1
	}
	return idx
}

func LibraryPath() (string, error) {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	resonaPath := filepath.Join(dataHome, "Resona", "resona", "library.json")
	if fileExists(resonaPath) {
		return resonaPath, nil
	}
	legacy := filepath.Join(dataHome, "Sung", "sung", "library.json")
	if fileExists(legacy) {
		return legacy, nil
	}
	return resonaPath, nil
}

func LoadLibrary() LibraryData {
	var lib LibraryData
	path, err := LibraryPath()
	if err != nil {
		return lib
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return lib
	}
	_ = json.Unmarshal(raw, &lib)
	_ = json.Unmarshal(raw, &lib.Extra)
	return lib
}

func SaveLibrary(lib LibraryData) error {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	target := filepath.Join(dataHome, "Resona", "resona", "library.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	merged := map[string]any{}
	for k, v := range lib.Extra {
		merged[k] = v
	}
	merged["favorites"] = lib.Favorites
	merged["history"] = lib.History
	merged["playlists"] = lib.Playlists
	if lib.LocalTracks != nil {
		merged["localTracks"] = lib.LocalTracks
	}
	encoded, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

func FormatDuration(sec int) string {
	if sec < 0 {
		sec = 0
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

func DefaultTimeout() time.Duration {
	return 25 * time.Second
}
