package mpris

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"

	"resonac/internal/catalog"
	"resonac/internal/queue"
)

const (
	objectPath  = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	rootIface   = "org.mpris.MediaPlayer2"
	playerIface = "org.mpris.MediaPlayer2.Player"
)

type ActionKind int

const (
	ActionPlay ActionKind = iota
	ActionPause
	ActionPlayPause
	ActionStop
	ActionNext
	ActionPrevious
	ActionSeekOffset
	ActionSetPosition
	ActionSetShuffle
	ActionSetLoopStatus
	ActionSetVolume
	ActionSetRate
	ActionQuit
)

type Action struct {
	Kind       ActionKind
	TrackID    dbus.ObjectPath
	OffsetUs   int64
	PositionUs int64
	Shuffle    bool
	LoopStatus string
	Volume     float64
	Rate       float64
}

type Snapshot struct {
	Token         uint64
	HasTrack      bool
	Track         catalog.Track
	Playing       bool
	Paused        bool
	PositionSec   float64
	DurationSec   float64
	Volume        float64
	Speed         float64
	Shuffle       bool
	Repeat        queue.RepeatMode
	CanGoNext     bool
	CanGoPrevious bool
}

type Service struct {
	mu             sync.Mutex
	conn           *dbus.Conn
	busName        string
	props          *prop.Properties
	dispatch       func(Action)
	closed         bool
	hasLast        bool
	lastStatus     string
	lastLoop       string
	lastRate       float64
	lastShuffle    bool
	lastVolume     float64
	lastCanNext    bool
	lastCanPrev    bool
	lastCanPlay    bool
	lastCanPause   bool
	lastCanSeek    bool
	lastPosUs      int64
	lastMetaSig    string
	currentTrackID dbus.ObjectPath
	currentToken   uint64
	announcedToken uint64
	notifID        uint32
	notifGen       uint64
	cacheDir       string
}

func New(dispatch func(Action)) (*Service, error) {
	conn, err := dbus.SessionBusPrivate()
	if err != nil {
		return nil, err
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return newWithConn(conn, dispatch)
}

func newWithConn(conn *dbus.Conn, dispatch func(Action)) (*Service, error) {
	s := &Service{
		conn:           conn,
		dispatch:       dispatch,
		currentTrackID: dbus.ObjectPath("/org/mpris/MediaPlayer2/NoTrack"),
		cacheDir:       artCacheDir(),
	}

	rootObj := &rootAdaptor{s: s}
	playerObj := &playerAdaptor{s: s}
	if err := conn.Export(rootObj, objectPath, rootIface); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Export(playerObj, objectPath, playerIface); err != nil {
		_ = conn.Close()
		return nil, err
	}

	propsSpec := prop.Map{
		rootIface: {
			"CanQuit":             {Value: true, Emit: prop.EmitConst},
			"CanRaise":            {Value: false, Emit: prop.EmitConst},
			"HasTrackList":        {Value: false, Emit: prop.EmitConst},
			"Identity":            {Value: "Resona", Emit: prop.EmitConst},
			"DesktopEntry":        {Value: "resona", Emit: prop.EmitConst},
			"SupportedUriSchemes": {Value: []string{"http", "https", "file"}, Emit: prop.EmitConst},
			"SupportedMimeTypes":  {Value: []string{"audio/mpeg", "audio/flac", "audio/ogg", "audio/mp4", "audio/webm"}, Emit: prop.EmitConst},
		},
		playerIface: {
			"PlaybackStatus": {Value: "Stopped", Emit: prop.EmitTrue},
			"LoopStatus": {
				Value:    "None",
				Writable: true,
				Emit:     prop.EmitTrue,
				Callback: func(c *prop.Change) *dbus.Error {
					val, ok := c.Value.(string)
					if !ok || (val != "None" && val != "Playlist" && val != "Track") {
						return dbus.MakeFailedError(fmt.Errorf("invalid LoopStatus: %v", c.Value))
					}
					s.sendAction(Action{Kind: ActionSetLoopStatus, LoopStatus: val})
					return nil
				},
			},
			"Rate": {
				Value:    1.0,
				Writable: true,
				Emit:     prop.EmitTrue,
				Callback: func(c *prop.Change) *dbus.Error {
					val, ok := c.Value.(float64)
					if !ok || val < 0.5 || val > 2.0 {
						return dbus.MakeFailedError(fmt.Errorf("invalid Rate: %v", c.Value))
					}
					s.sendAction(Action{Kind: ActionSetRate, Rate: val})
					return nil
				},
			},
			"Shuffle": {
				Value:    false,
				Writable: true,
				Emit:     prop.EmitTrue,
				Callback: func(c *prop.Change) *dbus.Error {
					val, ok := c.Value.(bool)
					if !ok {
						return dbus.MakeFailedError(fmt.Errorf("invalid Shuffle: %v", c.Value))
					}
					s.sendAction(Action{Kind: ActionSetShuffle, Shuffle: val})
					return nil
				},
			},
			"Metadata":    {Value: map[string]dbus.Variant{}, Emit: prop.EmitTrue},
			"Volume": {
				Value:    0.8,
				Writable: true,
				Emit:     prop.EmitTrue,
				Callback: func(c *prop.Change) *dbus.Error {
					val, ok := c.Value.(float64)
					if !ok {
						return dbus.MakeFailedError(fmt.Errorf("invalid Volume: %v", c.Value))
					}
					if val < 0 {
						val = 0
					}
					if val > 1 {
						val = 1
					}
					s.sendAction(Action{Kind: ActionSetVolume, Volume: val})
					return nil
				},
			},
			"Position":      {Value: int64(0), Emit: prop.EmitFalse},
			"MinimumRate":   {Value: 0.5, Emit: prop.EmitConst},
			"MaximumRate":   {Value: 2.0, Emit: prop.EmitConst},
			"CanGoNext":     {Value: false, Emit: prop.EmitTrue},
			"CanGoPrevious": {Value: false, Emit: prop.EmitTrue},
			"CanPlay":       {Value: false, Emit: prop.EmitTrue},
			"CanPause":      {Value: false, Emit: prop.EmitTrue},
			"CanSeek":       {Value: false, Emit: prop.EmitTrue},
			"CanControl":    {Value: true, Emit: prop.EmitConst},
		},
	}

	props, err := prop.Export(conn, objectPath, propsSpec)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	s.props = props

	node := &introspect.Node{
		Name: string(objectPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name:       rootIface,
				Methods:    introspect.Methods(rootObj),
				Properties: props.Introspection(rootIface),
			},
			{
				Name:       playerIface,
				Methods:    introspect.Methods(playerObj),
				Properties: props.Introspection(playerIface),
				Signals: []introspect.Signal{
					{
						Name: "Seeked",
						Args: []introspect.Arg{{Name: "Position", Type: "x"}},
					},
				},
			},
		},
	}
	if err := conn.Export(introspect.NewIntrospectable(node), objectPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		_ = conn.Close()
		return nil, err
	}

	busName := "org.mpris.MediaPlayer2.resonac"
	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		busName = fmt.Sprintf("org.mpris.MediaPlayer2.resonac.instance%d", os.Getpid())
		reply, err = conn.RequestName(busName, dbus.NameFlagDoNotQueue)
		if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
			_ = conn.Close()
			if err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("failed to acquire MPRIS D-Bus name")
		}
	}
	s.busName = busName
	return s, nil
}

func (s *Service) BusName() string {
	if s == nil {
		return ""
	}
	return s.busName
}

func (s *Service) SetDispatch(fn func(Action)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.dispatch = fn
	s.mu.Unlock()
}

func (s *Service) sendAction(act Action) {
	if s == nil {
		return
	}
	s.mu.Lock()
	fn := s.dispatch
	closed := s.closed
	s.mu.Unlock()
	if fn != nil && !closed {
		fn(act)
	}
}

func (s *Service) Sync(snap Snapshot) {
	if s == nil {
		return
	}

	status := "Stopped"
	if snap.HasTrack {
		if snap.Playing {
			status = "Playing"
		} else if snap.Paused {
			status = "Paused"
		}
	}

	loopStatus := "None"
	switch snap.Repeat {
	case queue.RepeatQueue:
		loopStatus = "Playlist"
	case queue.RepeatTrack:
		loopStatus = "Track"
	}

	rate := snap.Speed
	if rate <= 0 {
		rate = 1.0
	}
	vol := snap.Volume / 100.0
	if vol < 0 {
		vol = 0
	}
	if vol > 1 {
		vol = 1
	}

	canSeek := snap.HasTrack && (snap.DurationSec > 0 || snap.Track.Seconds > 0)
	posUs := int64(snap.PositionSec * 1_000_000)
	if posUs < 0 {
		posUs = 0
	}

	meta, metaSig, trackID := BuildMetadata(snap, "")

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.currentTrackID = trackID
	s.currentToken = snap.Token
	first := !s.hasLast
	s.hasLast = true

	if first || s.lastStatus != status {
		s.lastStatus = status
		s.props.SetMust(playerIface, "PlaybackStatus", status)
	}
	if first || s.lastLoop != loopStatus {
		s.lastLoop = loopStatus
		s.props.SetMust(playerIface, "LoopStatus", loopStatus)
	}
	if first || s.lastRate != rate {
		s.lastRate = rate
		s.props.SetMust(playerIface, "Rate", rate)
	}
	if first || s.lastShuffle != snap.Shuffle {
		s.lastShuffle = snap.Shuffle
		s.props.SetMust(playerIface, "Shuffle", snap.Shuffle)
	}
	if first || s.lastVolume != vol {
		s.lastVolume = vol
		s.props.SetMust(playerIface, "Volume", vol)
	}
	if first || s.lastCanNext != snap.CanGoNext {
		s.lastCanNext = snap.CanGoNext
		s.props.SetMust(playerIface, "CanGoNext", snap.CanGoNext)
	}
	if first || s.lastCanPrev != snap.CanGoPrevious {
		s.lastCanPrev = snap.CanGoPrevious
		s.props.SetMust(playerIface, "CanGoPrevious", snap.CanGoPrevious)
	}
	if first || s.lastCanPlay != snap.HasTrack {
		s.lastCanPlay = snap.HasTrack
		s.props.SetMust(playerIface, "CanPlay", snap.HasTrack)
	}
	if first || s.lastCanPause != snap.HasTrack {
		s.lastCanPause = snap.HasTrack
		s.props.SetMust(playerIface, "CanPause", snap.HasTrack)
	}
	if first || s.lastCanSeek != canSeek {
		s.lastCanSeek = canSeek
		s.props.SetMust(playerIface, "CanSeek", canSeek)
	}
	if first || s.lastMetaSig != metaSig {
		s.lastMetaSig = metaSig
		s.props.SetMust(playerIface, "Metadata", meta)
	}
	if first || abs64(posUs-s.lastPosUs) >= 250_000 || posUs == 0 && s.lastPosUs != 0 {
		s.lastPosUs = posUs
		s.props.SetMust(playerIface, "Position", posUs)
	}

	shouldNotify := snap.HasTrack && snap.Playing && snap.Token != 0 && s.announcedToken != snap.Token
	if shouldNotify {
		s.announcedToken = snap.Token
		s.notifGen++
	}
	gen := s.notifGen
	s.mu.Unlock()

	if shouldNotify {
		go s.notifyTrack(snap.Token, gen, snap.Track)
	}
}

func (s *Service) EmitSeeked(posSec float64) {
	if s == nil {
		return
	}
	posUs := int64(posSec * 1_000_000)
	if posUs < 0 {
		posUs = 0
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.lastPosUs = posUs
	s.props.SetMust(playerIface, "Position", posUs)
	conn := s.conn
	s.mu.Unlock()
	if conn != nil {
		_ = conn.Emit(objectPath, playerIface+".Seeked", posUs)
	}
}

func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	id := s.notifID
	s.notifID = 0
	s.notifGen++
	conn := s.conn
	busName := s.busName
	s.mu.Unlock()

	if conn != nil {
		if id != 0 {
			obj := conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
			_ = obj.Call("org.freedesktop.Notifications.CloseNotification", 0, id).Store()
		}
		if busName != "" {
			_, _ = conn.ReleaseName(busName)
		}
		return conn.Close()
	}
	return nil
}

func (s *Service) notifyTrack(token, gen uint64, t catalog.Track) {
	if strings.TrimSpace(t.Title) == "" {
		return
	}
	artURL := DesktopArtURL(t)
	imagePath := ""
	if strings.HasPrefix(artURL, "file://") {
		if u, err := url.Parse(artURL); err == nil {
			imagePath = u.Path
		}
	} else if strings.HasPrefix(artURL, "https://") {
		if localPath := s.cacheRemoteArt(artURL); localPath != "" {
			imagePath = localPath
		}
	}

	s.mu.Lock()
	if s.closed || s.notifGen != gen || s.conn == nil {
		s.mu.Unlock()
		return
	}
	conn := s.conn
	replaceID := s.notifID
	s.mu.Unlock()

	hints := map[string]dbus.Variant{
		"desktop-entry":  dbus.MakeVariant("resona"),
		"category":       dbus.MakeVariant("music"),
		"transient":      dbus.MakeVariant(true),
		"suppress-sound": dbus.MakeVariant(true),
		"urgency":        dbus.MakeVariant(byte(0)),
	}
	if imagePath != "" {
		hints["image-path"] = dbus.MakeVariant(imagePath)
	}

	obj := conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
	var newID uint32
	call := obj.Call(
		"org.freedesktop.Notifications.Notify",
		0,
		"Resona",
		replaceID,
		"resona",
		truncateString(t.Title, 200),
		html.EscapeString(truncateString(t.Artist, 200)),
		[]string{},
		hints,
		int32(5000),
	)
	if err := call.Store(&newID); err == nil && newID != 0 {
		s.mu.Lock()
		if !s.closed && s.notifGen == gen {
			s.notifID = newID
		} else {
			_ = obj.Call("org.freedesktop.Notifications.CloseNotification", 0, newID).Store()
		}
		s.mu.Unlock()
	}
}

func BuildMetadata(snap Snapshot, artOverride string) (map[string]dbus.Variant, string, dbus.ObjectPath) {
	if !snap.HasTrack {
		noTrack := dbus.ObjectPath("/org/mpris/MediaPlayer2/NoTrack")
		return map[string]dbus.Variant{}, "empty", noTrack
	}

	trackID := dbus.ObjectPath(fmt.Sprintf("/org/mpris/MediaPlayer2/track/%d", snap.Token))
	durSec := snap.DurationSec
	if durSec <= 0 && snap.Track.Seconds > 0 {
		durSec = float64(snap.Track.Seconds)
	}
	lengthUs := int64(durSec * 1_000_000)
	if lengthUs < 0 {
		lengthUs = 0
	}

	meta := map[string]dbus.Variant{
		"mpris:trackid": dbus.MakeVariant(trackID),
		"mpris:length":  dbus.MakeVariant(lengthUs),
	}
	if title := strings.TrimSpace(snap.Track.Title); title != "" {
		meta["xesam:title"] = dbus.MakeVariant(title)
	}
	if artist := strings.TrimSpace(snap.Track.Artist); artist != "" {
		meta["xesam:artist"] = dbus.MakeVariant([]string{artist})
	}
	if album := strings.TrimSpace(snap.Track.Album); album != "" {
		meta["xesam:album"] = dbus.MakeVariant(album)
	}

	artURL := artOverride
	if artURL == "" {
		artURL = DesktopArtURL(snap.Track)
	}
	if artURL != "" {
		meta["mpris:artUrl"] = dbus.MakeVariant(artURL)
	}

	if snap.Track.LocalPath != "" {
		meta["xesam:url"] = dbus.MakeVariant((&url.URL{Scheme: "file", Path: snap.Track.LocalPath}).String())
	} else if snap.Track.VideoID != "" {
		meta["xesam:url"] = dbus.MakeVariant("https://music.youtube.com/watch?v=" + snap.Track.VideoID)
	}

	sig := fmt.Sprintf("%s|%d|%s|%s|%s|%s|%v",
		trackID, lengthUs, snap.Track.Title, snap.Track.Artist, snap.Track.Album, artURL, snap.Track.LocalPath)
	return meta, sig, trackID
}

// DesktopArtURL normalizes local file URIs by stripping query fragments (required by
// shells such as Noctalia 5.2) and falls back to YouTube thumbnail URLs when needed.
func DesktopArtURL(t catalog.Track) string {
	raw := strings.TrimSpace(t.Art)
	if raw != "" {
		if strings.HasPrefix(raw, "file://") {
			if u, err := url.Parse(raw); err == nil && u.Path != "" {
				return (&url.URL{Scheme: "file", Path: u.Path}).String()
			}
		}
		if strings.HasPrefix(raw, "/") {
			return (&url.URL{Scheme: "file", Path: raw}).String()
		}
		return raw
	}
	if t.VideoID != "" {
		return "https://i.ytimg.com/vi/" + t.VideoID + "/hqdefault.jpg"
	}
	return ""
}

func (s *Service) cacheRemoteArt(rawURL string) string {
	if s.cacheDir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(rawURL))
	name := hex.EncodeToString(sum[:]) + ".jpg"
	target := filepath.Join(s.cacheDir, name)
	if info, err := os.Stat(target); err == nil && info.Size() > 0 {
		return target
	}
	if err := os.MkdirAll(s.cacheDir, 0o700); err != nil {
		return ""
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(rawURL)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024+1))
	if err != nil || len(body) == 0 || len(body) > 4*1024*1024 {
		return ""
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return ""
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return ""
	}
	pruneCache(s.cacheDir, 64)
	return target
}

func pruneCache(dir string, maxFiles int) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= maxFiles {
		return
	}
	type fileAge struct {
		path string
		mod  time.Time
	}
	var files []fileAge
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		if info, err := e.Info(); err == nil {
			files = append(files, fileAge{path: filepath.Join(dir, e.Name()), mod: info.ModTime()})
		}
	}
	if len(files) <= maxFiles {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	for i := 0; i < len(files)-maxFiles; i++ {
		_ = os.Remove(files[i].path)
	}
}

func artCacheDir() string {
	cacheHome := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME"))
	if cacheHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		cacheHome = filepath.Join(home, ".cache")
	}
	return filepath.Join(cacheHome, "Resona", "resonac-art")
}

func truncateString(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

type rootAdaptor struct {
	s *Service
}

func (r *rootAdaptor) Raise() *dbus.Error {
	return nil
}

func (r *rootAdaptor) Quit() *dbus.Error {
	r.s.sendAction(Action{Kind: ActionQuit})
	return nil
}

type playerAdaptor struct {
	s *Service
}

func (p *playerAdaptor) Next() *dbus.Error {
	p.s.sendAction(Action{Kind: ActionNext})
	return nil
}

func (p *playerAdaptor) Previous() *dbus.Error {
	p.s.sendAction(Action{Kind: ActionPrevious})
	return nil
}

func (p *playerAdaptor) Pause() *dbus.Error {
	p.s.sendAction(Action{Kind: ActionPause})
	return nil
}

func (p *playerAdaptor) PlayPause() *dbus.Error {
	p.s.sendAction(Action{Kind: ActionPlayPause})
	return nil
}

func (p *playerAdaptor) Stop() *dbus.Error {
	p.s.sendAction(Action{Kind: ActionStop})
	return nil
}

func (p *playerAdaptor) Play() *dbus.Error {
	p.s.sendAction(Action{Kind: ActionPlay})
	return nil
}

func (p *playerAdaptor) Seek(offsetUs int64) *dbus.Error {
	p.s.sendAction(Action{Kind: ActionSeekOffset, OffsetUs: offsetUs})
	return nil
}

func (p *playerAdaptor) SetPosition(trackID dbus.ObjectPath, positionUs int64) *dbus.Error {
	p.s.mu.Lock()
	expected := p.s.currentTrackID
	p.s.mu.Unlock()
	if trackID != expected || positionUs < 0 {
		return nil
	}
	p.s.sendAction(Action{Kind: ActionSetPosition, TrackID: trackID, PositionUs: positionUs})
	return nil
}

func (p *playerAdaptor) OpenUri(_ string) *dbus.Error {
	return nil
}
