package player

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Status struct {
	Playing   bool
	Paused    bool
	Idle      bool
	Position  float64
	Duration  float64
	Volume    float64
	Speed     float64
	EOF       bool
	LastError string
}

type Player interface {
	LoadFile(path string) error
	LoadURL(url string, headers map[string]string) error
	SetMediaTitle(title string) error
	TogglePause() error
	SetPaused(paused bool) error
	Stop() error
	Seek(deltaSec float64) error
	SeekTo(posSec float64) error
	SetVolume(percent float64) error
	SetSpeed(speed float64) error
	Status() (Status, error)
	Close() error
}

type MPVPlayer struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	tmpDir  string
	sock    string
	conn    net.Conn
	reader  *bufio.Reader
	nextID  int
	volume  float64
	speed   float64
	lastEOF   bool
	lastError string
}

func NewMPV() (*MPVPlayer, error) {
	mpvBin, err := exec.LookPath("mpv")
	if err != nil {
		return nil, errors.New("mpv is required for CLI audio playback (install mpv)")
	}
	tmpDir, err := os.MkdirTemp("", "resona-mpv-*")
	if err != nil {
		return nil, err
	}
	sock := filepath.Join(tmpDir, "ipc.sock")
	cmd := exec.Command(mpvBin,
		"--no-config",
		"--load-scripts=no",
		"--keep-open=no",
		"--no-video",
		"--idle=yes",
		"--really-quiet",
		"--no-terminal",
		"--audio-display=no",
		"--audio-client-name=Resona",
		"--ytdl=no",
		"--input-ipc-server="+sock,
	)
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("failed to start mpv: %w", err)
	}

	p := &MPVPlayer{
		cmd:    cmd,
		tmpDir: tmpDir,
		sock:   sock,
		volume: 80,
		speed:  1.0,
	}

	var conn net.Conn
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c, err := net.DialTimeout("unix", sock, 150*time.Millisecond)
		if err == nil {
			conn = c
			break
		}
		time.Sleep(35 * time.Millisecond)
	}
	if conn == nil {
		_ = p.Close()
		return nil, errors.New("timed out connecting to mpv IPC socket")
	}
	p.conn = conn
	p.reader = bufio.NewReader(conn)
	_, _ = p.command("set_property", "volume", p.volume)
	return p, nil
}

func (p *MPVPlayer) command(args ...any) (any, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn == nil {
		return nil, errors.New("mpv connection closed")
	}
	p.nextID++
	reqID := p.nextID
	payload, err := json.Marshal(map[string]any{
		"command":    args,
		"request_id": reqID,
	})
	if err != nil {
		return nil, err
	}
	payload = append(payload, '\n')
	_ = p.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	if _, err := p.conn.Write(payload); err != nil {
		return nil, err
	}
	_ = p.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		line, err := p.reader.ReadBytes('\n')
		if err != nil {
			return nil, err
		}
		var msg struct {
			RequestID int    `json:"request_id"`
			Data      any    `json:"data"`
			Error     string `json:"error"`
			Event     string `json:"event"`
			Reason    string `json:"reason"`
			FileError string `json:"file_error"`
		}
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		if msg.Event == "end-file" {
			switch msg.Reason {
			case "eof":
				p.lastEOF = true
			case "error":
				errText := strings.TrimSpace(msg.FileError)
				if errText == "" {
					errText = "failed to load audio stream"
				}
				p.lastError = errText
			}
		}
		if msg.RequestID == reqID {
			if msg.Error != "" && msg.Error != "success" {
				return msg.Data, errors.New(msg.Error)
			}
			return msg.Data, nil
		}
	}
}

func (p *MPVPlayer) LoadFile(path string) error {
	p.mu.Lock()
	p.lastEOF = false
	p.lastError = ""
	p.mu.Unlock()
	_, _ = p.command("set_property", "http-header-fields", []string{})
	_, _ = p.command("set_property", "user-agent", "")
	if _, err := p.command("loadfile", path, "replace"); err != nil {
		return err
	}
	_, _ = p.command("set_property", "pause", false)
	return nil
}

func (p *MPVPlayer) LoadURL(rawURL string, headers map[string]string) error {
	p.mu.Lock()
	p.lastEOF = false
	p.lastError = ""
	p.mu.Unlock()
	var hdrList []string
	var userAgent string
	for k, v := range headers {
		if k == "" || v == "" {
			continue
		}
		if strings.EqualFold(k, "user-agent") {
			userAgent = v
			continue
		}
		hdrList = append(hdrList, fmt.Sprintf("%s: %s", k, v))
	}
	if _, err := p.command("set_property", "user-agent", userAgent); err != nil {
		return fmt.Errorf("failed to set user-agent: %w", err)
	}
	sort.Strings(hdrList)
	if hdrList == nil {
		hdrList = []string{}
	}
	// Pass as a JSON array so header values with commas (e.g. Accept, Accept-Language) are not split by mpv.
	if _, err := p.command("set_property", "http-header-fields", hdrList); err != nil {
		return fmt.Errorf("failed to set http-header-fields: %w", err)
	}
	if _, err := p.command("loadfile", rawURL, "replace"); err != nil {
		return err
	}
	_, _ = p.command("set_property", "pause", false)
	return nil
}

func (p *MPVPlayer) SetMediaTitle(title string) error {
	_, err := p.command("set_property", "force-media-title", title)
	return err
}

func (p *MPVPlayer) TogglePause() error {
	_, err := p.command("cycle", "pause")
	return err
}

func (p *MPVPlayer) SetPaused(paused bool) error {
	_, err := p.command("set_property", "pause", paused)
	return err
}

func (p *MPVPlayer) Stop() error {
	p.mu.Lock()
	p.lastEOF = false
	p.lastError = ""
	p.mu.Unlock()
	_, _ = p.command("set_property", "force-media-title", "")
	_, err := p.command("stop")
	return err
}

func (p *MPVPlayer) Seek(deltaSec float64) error {
	_, err := p.command("seek", deltaSec, "relative")
	return err
}

func (p *MPVPlayer) SeekTo(posSec float64) error {
	if posSec < 0 {
		posSec = 0
	}
	_, err := p.command("seek", posSec, "absolute")
	return err
}

func (p *MPVPlayer) SetVolume(percent float64) error {
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	p.mu.Lock()
	p.volume = percent
	p.mu.Unlock()
	_, err := p.command("set_property", "volume", percent)
	return err
}

func (p *MPVPlayer) SetSpeed(speed float64) error {
	if speed < 0.5 {
		speed = 0.5
	}
	if speed > 2.0 {
		speed = 2.0
	}
	p.mu.Lock()
	p.speed = speed
	p.mu.Unlock()
	_, err := p.command("set_property", "speed", speed)
	return err
}

func (p *MPVPlayer) Status() (Status, error) {
	idleRaw, err := p.command("get_property", "idle-active")
	if err != nil {
		return Status{}, err
	}
	idle, _ := idleRaw.(bool)
	pauseRaw, _ := p.command("get_property", "pause")
	paused, _ := pauseRaw.(bool)
	posRaw, _ := p.command("get_property", "time-pos")
	pos, _ := posRaw.(float64)
	durRaw, _ := p.command("get_property", "duration")
	dur, _ := durRaw.(float64)
	volRaw, _ := p.command("get_property", "volume")
	vol, ok := volRaw.(float64)
	if !ok {
		p.mu.Lock()
		vol = p.volume
		p.mu.Unlock()
	}

	p.mu.Lock()
	eof := p.lastEOF
	if eof {
		p.lastEOF = false
	}
	lastErr := p.lastError
	if lastErr != "" {
		p.lastError = ""
	}
	spd := p.speed
	p.mu.Unlock()

	return Status{
		Playing:   !idle && !paused,
		Paused:    !idle && paused,
		Idle:      idle,
		Position:  pos,
		Duration:  dur,
		Volume:    vol,
		Speed:     spd,
		EOF:       eof,
		LastError: lastErr,
	}, nil
}

func (p *MPVPlayer) Close() error {
	_, _ = p.command("quit")
	p.mu.Lock()
	if p.conn != nil {
		_ = p.conn.Close()
		p.conn = nil
	}
	p.mu.Unlock()
	if p.cmd != nil && p.cmd.Process != nil {
		done := make(chan error, 1)
		go func() { done <- p.cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(600 * time.Millisecond):
			_ = p.cmd.Process.Kill()
			<-done
		}
	}
	if p.tmpDir != "" {
		_ = os.RemoveAll(p.tmpDir)
	}
	return nil
}
