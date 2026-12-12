//go:build !windows

package player

import (
	"bufio"
	"encoding/json"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func newMockMPV(t *testing.T) (*MPVPlayer, <-chan []any, net.Conn) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "mock.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	commands := make(chan []any, 32)
	srvConnCh := make(chan net.Conn, 1)

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		srvConnCh <- conn
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			var req struct {
				Command   []any `json:"command"`
				RequestID int   `json:"request_id"`
			}
			if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
				continue
			}
			commands <- req.Command

			var data any
			if len(req.Command) >= 2 && req.Command[0] == "get_property" {
				switch req.Command[1] {
				case "idle-active":
					data = false
				case "pause":
					data = false
				case "time-pos":
					data = 12.5
				case "duration":
					data = 180.0
				case "volume":
					data = 80.0
				}
			}
			resp, _ := json.Marshal(map[string]any{
				"request_id": req.RequestID,
				"data":       data,
				"error":      "success",
			})
			_, _ = conn.Write(append(resp, '\n'))
		}
	}()

	cliConn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cliConn.Close() })

	srvConn := <-srvConnCh
	t.Cleanup(func() { _ = srvConn.Close() })

	p := &MPVPlayer{
		conn:   cliConn,
		reader: bufio.NewReader(cliConn),
		volume: 80,
		speed:  1.0,
	}
	return p, commands, srvConn
}

func TestLoadURLUsesArrayHeadersPreservingCommas(t *testing.T) {
	p, commands, _ := newMockMPV(t)

	headers := map[string]string{
		"User-Agent":      "Mozilla/5.0 (Windows NT 10.0; Win64; x64)",
		"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "en-us,en;q=0.5",
		"Sec-Fetch-Mode":  "navigate",
	}
	if err := p.LoadURL("https://example.com/audio.webm", headers); err != nil {
		t.Fatalf("LoadURL failed: %v", err)
	}

	var got [][]any
	for i := 0; i < 4; i++ {
		got = append(got, <-commands)
	}

	if got[0][0] != "set_property" || got[0][1] != "user-agent" || got[0][2] != "Mozilla/5.0 (Windows NT 10.0; Win64; x64)" {
		t.Fatalf("unexpected user-agent command: %#v", got[0])
	}
	if got[1][0] != "set_property" || got[1][1] != "http-header-fields" {
		t.Fatalf("unexpected http-header-fields command: %#v", got[1])
	}
	hdrSlice, ok := got[1][2].([]any)
	if !ok {
		t.Fatalf("expected http-header-fields value to be JSON array, got %T (%#v)", got[1][2], got[1][2])
	}
	wantHeaders := []any{
		"Accept-Language: en-us,en;q=0.5",
		"Accept: text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Sec-Fetch-Mode: navigate",
	}
	if !reflect.DeepEqual(hdrSlice, wantHeaders) {
		t.Fatalf("unexpected header slice:\ngot:  %#v\nwant: %#v", hdrSlice, wantHeaders)
	}
	if got[2][0] != "loadfile" || got[2][1] != "https://example.com/audio.webm" {
		t.Fatalf("unexpected loadfile command: %#v", got[2])
	}
}

func TestEndFileErrorAndEOFSurfacedInStatus(t *testing.T) {
	p, _, srvConn := newMockMPV(t)

	_, _ = srvConn.Write([]byte(`{"event":"end-file","reason":"error","file_error":"loading failed"}` + "\n"))
	st, err := p.Status()
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if !strings.Contains(st.LastError, "loading failed") {
		t.Fatalf("expected LastError to contain 'loading failed', got %q", st.LastError)
	}
	if st.EOF {
		t.Fatalf("did not expect EOF on error end-file")
	}

	// Second status should have cleared LastError and report EOF once eof arrives.
	_, _ = srvConn.Write([]byte(`{"event":"end-file","reason":"eof"}` + "\n"))
	st, err = p.Status()
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if st.LastError != "" || !st.EOF {
		t.Fatalf("expected cleared LastError and EOF=true, got %+v", st)
	}
}
