package mpris

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"resonac/internal/catalog"
	"resonac/internal/queue"
)

func TestDesktopArtURLStripsQueryOnLocalFilesAndFallsBackToYouTube(t *testing.T) {
	local := catalog.Track{
		ID:  "local_1",
		Art: "file:///tmp/resona-cache/art/cover.jpg?v=123:456",
	}
	if got := DesktopArtURL(local); got != "file:///tmp/resona-cache/art/cover.jpg" {
		t.Fatalf("expected stripped local file URI, got %q", got)
	}

	yt := catalog.Track{
		ID:      "0818KaCATWU",
		VideoID: "0818KaCATWU",
	}
	if got := DesktopArtURL(yt); got != "https://i.ytimg.com/vi/0818KaCATWU/hqdefault.jpg" {
		t.Fatalf("expected YouTube fallback thumbnail, got %q", got)
	}

	remote := catalog.Track{
		ID:      "0818KaCATWU",
		VideoID: "0818KaCATWU",
		Art:     "https://yt3.googleusercontent.com/abc=w544-h544-l90-rj",
	}
	if got := DesktopArtURL(remote); got != remote.Art {
		t.Fatalf("expected remote art URL preserved, got %q", got)
	}
}

func TestBuildMetadataPopulatesMPRISFields(t *testing.T) {
	snap := Snapshot{
		Token:    7,
		HasTrack: true,
		Track: catalog.Track{
			ID:      "0818KaCATWU",
			VideoID: "0818KaCATWU",
			Title:   "Heer",
			Artist:  "Ali & Shjr",
			Album:   "Heer",
			Art:     "https://yt3.googleusercontent.com/abc=w544-h544-l90-rj",
			Seconds: 251,
		},
		DurationSec: 250.8,
	}

	meta, _, trackID := BuildMetadata(snap, "")
	if trackID != "/org/mpris/MediaPlayer2/track/7" {
		t.Fatalf("unexpected trackID: %q", trackID)
	}
	if got := meta["xesam:title"].Value(); got != "Heer" {
		t.Fatalf("unexpected xesam:title: %#v", got)
	}
	if got := meta["xesam:album"].Value(); got != "Heer" {
		t.Fatalf("unexpected xesam:album: %#v", got)
	}
	if got := meta["mpris:artUrl"].Value(); got != "https://yt3.googleusercontent.com/abc=w544-h544-l90-rj" {
		t.Fatalf("unexpected mpris:artUrl: %#v", got)
	}
	artists, ok := meta["xesam:artist"].Value().([]string)
	if !ok || len(artists) != 1 || artists[0] != "Ali & Shjr" {
		t.Fatalf("unexpected xesam:artist: %#v", meta["xesam:artist"].Value())
	}
	if lenUs, ok := meta["mpris:length"].Value().(int64); !ok || lenUs != 250800000 {
		t.Fatalf("unexpected mpris:length: %#v", meta["mpris:length"].Value())
	}
	if urlVal := meta["xesam:url"].Value(); urlVal != "https://music.youtube.com/watch?v=0818KaCATWU" {
		t.Fatalf("unexpected xesam:url: %#v", urlVal)
	}
}

func TestDBusMPRISServiceRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon not installed")
	}

	actions := make(chan Action, 4)
	svc, err := New(func(a Action) { actions <- a })
	if err != nil {
		t.Skipf("session D-Bus unavailable in test env: %v", err)
	}
	defer func() { _ = svc.Close() }()

	svc.Sync(Snapshot{
		Token:    3,
		HasTrack: true,
		Track: catalog.Track{
			ID:      "0818KaCATWU",
			VideoID: "0818KaCATWU",
			Title:   "Heer",
			Artist:  "Ali & Shjr",
			Album:   "Heer",
			Art:     "https://yt3.googleusercontent.com/abc=w544-h544-l90-rj",
			Seconds: 251,
		},
		Playing:       false,
		Paused:        true,
		PositionSec:   12,
		DurationSec:   251,
		Volume:        80,
		Speed:         1.0,
		Repeat:        queue.RepeatOff,
		CanGoNext:     true,
		CanGoPrevious: true,
	})

	clientConn, err := dbus.SessionBusPrivate()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = clientConn.Close() }()
	if err := clientConn.Auth(nil); err != nil {
		t.Fatal(err)
	}
	if err := clientConn.Hello(); err != nil {
		t.Fatal(err)
	}

	obj := clientConn.Object(svc.BusName(), objectPath)
	var propsMap map[string]dbus.Variant
	if err := obj.Call("org.freedesktop.DBus.Properties.GetAll", 0, playerIface).Store(&propsMap); err != nil {
		t.Fatalf("GetAll failed: %v", err)
	}
	if status, _ := propsMap["PlaybackStatus"].Value().(string); status != "Paused" {
		t.Fatalf("expected Paused, got %q", status)
	}
	metaMap, ok := propsMap["Metadata"].Value().(map[string]dbus.Variant)
	if !ok {
		t.Fatalf("expected Metadata map, got %T", propsMap["Metadata"].Value())
	}
	if title, _ := metaMap["xesam:title"].Value().(string); title != "Heer" {
		t.Fatalf("expected metadata xesam:title='Heer', got %#v", metaMap["xesam:title"].Value())
	}
	if art, _ := metaMap["mpris:artUrl"].Value().(string); !strings.Contains(art, "yt3.googleusercontent.com") {
		t.Fatalf("expected metadata mpris:artUrl, got %#v", metaMap["mpris:artUrl"].Value())
	}

	if err := obj.Call(playerIface+".Next", 0).Store(); err != nil {
		t.Fatalf("Next call failed: %v", err)
	}
	select {
	case act := <-actions:
		if act.Kind != ActionNext {
			t.Fatalf("expected ActionNext, got %v", act.Kind)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ActionNext dispatch")
	}
}
