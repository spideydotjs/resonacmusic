package tui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/lipgloss"
	_ "golang.org/x/image/webp"

	"resonac/internal/catalog"
	"resonac/internal/mpris"
)

type rgb struct {
	r, g, b float64
}

func parseHexColor(c lipgloss.Color) rgb {
	s := strings.TrimPrefix(strings.TrimSpace(string(c)), "#")
	if len(s) != 6 {
		return rgb{30, 30, 46}
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return rgb{30, 30, 46}
	}
	return rgb{
		r: float64((v >> 16) & 0xff),
		g: float64((v >> 8) & 0xff),
		b: float64(v & 0xff),
	}
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

// blendGamma composites fg over bg in linear-light space for smooth anti-aliased edges.
func blendGamma(fg, bg rgb, alpha float64) rgb {
	if alpha <= 0 {
		return bg
	}
	if alpha >= 1 {
		return fg
	}
	const gamma = 2.2
	const invGamma = 1.0 / 2.2
	ch := func(a, b float64) float64 {
		la := math.Pow(a/255.0, gamma)
		lb := math.Pow(b/255.0, gamma)
		return math.Pow(alpha*la+(1-alpha)*lb, invGamma) * 255.0
	}
	return rgb{
		r: ch(fg.r, bg.r),
		g: ch(fg.g, bg.g),
		b: ch(fg.b, bg.b),
	}
}

// sdRoundedBox returns the signed distance to an axis-aligned rounded box centered at origin.
func sdRoundedBox(px, py, halfW, halfH, radius float64) float64 {
	qx := math.Abs(px) - (halfW - radius)
	qy := math.Abs(py) - (halfH - radius)
	outX := math.Max(qx, 0)
	outY := math.Max(qy, 0)
	outside := math.Hypot(outX, outY)
	inside := math.Min(math.Max(qx, qy), 0)
	return outside + inside - radius
}

// squareCropBounds crops landscape thumbnails (such as YouTube 16:9 or 4:3) cleanly to a central square,
// trimming dark horizontal letterbox bars when present.
func squareCropBounds(img image.Image) image.Rectangle {
	b := img.Bounds()
	w := b.Dx()
	h := b.Dy()
	if w <= 0 || h <= 0 {
		return b
	}
	topTrim := 0
	botTrim := 0
	if float64(w)/float64(h) > 1.22 {
		isDarkRow := func(y int) bool {
			var lumSum float64
			samples := 8
			for s := 0; s < samples; s++ {
				x := b.Min.X + (s*w)/samples
				r, g, bl, _ := img.At(x, y).RGBA()
				lum := (0.299*float64(r>>8) + 0.587*float64(g>>8) + 0.114*float64(bl>>8))
				lumSum += lum
			}
			return lumSum/float64(samples) < 18
		}
		maxTrim := h / 6
		for topTrim < maxTrim && isDarkRow(b.Min.Y+topTrim) {
			topTrim++
		}
		for botTrim < maxTrim && isDarkRow(b.Max.Y-1-botTrim) {
			botTrim++
		}
	}
	effH := h - topTrim - botTrim
	side := min(w, effH)
	if side <= 0 {
		side = min(w, h)
		topTrim = 0
	}
	x0 := b.Min.X + (w-side)/2
	y0 := b.Min.Y + topTrim + (effH-side)/2
	return image.Rect(x0, y0, x0+side, y0+side)
}

// sampleSmoothDownscale computes a 4x4 supersampled tent-filtered pixel over the crop rectangle.
func sampleSmoothDownscale(img image.Image, crop image.Rectangle, px, py, outW, outH int) rgb {
	cw := float64(crop.Dx())
	ch := float64(crop.Dy())
	cellW := cw / float64(outW)
	cellH := ch / float64(outH)

	sx0 := float64(crop.Min.X) + float64(px)*cellW
	sy0 := float64(crop.Min.Y) + float64(py)*cellH

	const sub = 4
	var sr, sg, sb float64
	var wSum float64
	for iy := 0; iy < sub; iy++ {
		fy := (float64(iy) + 0.5) / float64(sub)
		sy := sy0 + fy*cellH
		// Clamp inside crop bounds
		iy0 := int(math.Floor(sy))
		if iy0 < crop.Min.Y {
			iy0 = crop.Min.Y
		}
		if iy0 >= crop.Max.Y {
			iy0 = crop.Max.Y - 1
		}
		iy1 := iy0 + 1
		if iy1 >= crop.Max.Y {
			iy1 = crop.Max.Y - 1
		}
		ty := sy - float64(iy0)
		if ty < 0 {
			ty = 0
		}
		if ty > 1 {
			ty = 1
		}

		for ix := 0; ix < sub; ix++ {
			fx := (float64(ix) + 0.5) / float64(sub)
			sx := sx0 + fx*cellW
			ix0 := int(math.Floor(sx))
			if ix0 < crop.Min.X {
				ix0 = crop.Min.X
			}
			if ix0 >= crop.Max.X {
				ix0 = crop.Max.X - 1
			}
			ix1 := ix0 + 1
			if ix1 >= crop.Max.X {
				ix1 = crop.Max.X - 1
			}
			tx := sx - float64(ix0)
			if tx < 0 {
				tx = 0
			}
			if tx > 1 {
				tx = 1
			}

			c00 := img.At(ix0, iy0)
			c10 := img.At(ix1, iy0)
			c01 := img.At(ix0, iy1)
			c11 := img.At(ix1, iy1)
			r00, g00, b00, _ := c00.RGBA()
			r10, g10, b10, _ := c10.RGBA()
			r01, g01, b01, _ := c01.RGBA()
			r11, g11, b11, _ := c11.RGBA()

			bilerp := func(a, b, c, d uint32) float64 {
				top := float64(a>>8)*(1-tx) + float64(b>>8)*tx
				bot := float64(c>>8)*(1-tx) + float64(d>>8)*tx
				return top*(1-ty) + bot*ty
			}
			sr += bilerp(r00, r10, r01, r11)
			sg += bilerp(g00, g10, g01, g11)
			sb += bilerp(b00, b10, b01, b11)
			wSum++
		}
	}
	return rgb{r: sr / wSum, g: sg / wSum, b: sb / wSum}
}

// renderRoundedArt renders smooth rounded-corner TrueColor half-block artwork at exact width cols and height rows.
// When img is nil, it renders a smooth procedural disc cover matching the active theme.
func renderRoundedArt(img image.Image, cols, rows int, th Theme, bgColor lipgloss.Color) []string {
	if cols < 4 || rows < 2 {
		return nil
	}
	pxW := cols
	pxH := rows * 2

	bg := parseHexColor(bgColor)
	surf := parseHexColor(th.Surface)
	hi := parseHexColor(th.HighlightBg)
	accent := parseHexColor(th.Accent)
	borderCol := parseHexColor(th.Border)

	halfW := float64(pxW) / 2.0
	halfH := float64(pxH) / 2.0
	radius := math.Min(float64(min(pxW, pxH))*0.22, 4.2)

	var crop image.Rectangle
	if img != nil {
		crop = squareCropBounds(img)
		if crop.Dx() <= 0 || crop.Dy() <= 0 {
			img = nil
		}
	}

	pixels := make([]rgb, pxW*pxH)
	for py := 0; py < pxH; py++ {
		for px := 0; px < pxW; px++ {
			var src rgb
			if img != nil {
				src = sampleSmoothDownscale(img, crop, px, py, pxW, pxH)
			} else {
				// Smooth procedural vinyl/disc gradient matching the theme
				nx := (float64(px)+0.5-halfW)/halfW
				ny := (float64(py)+0.5-halfH)/halfH
				dist := math.Hypot(nx, ny)
				grad := 0.5 + 0.5*(nx*0.6+ny*0.4)
				src = blendGamma(surf, hi, grad)
				if dist < 0.46 && dist > 0.28 {
					ring := 1.0 - math.Abs(dist-0.37)/0.09
					src = blendGamma(accent, src, 0.72*ring)
				} else if dist <= 0.16 {
					src = blendGamma(bg, accent, 0.85)
				}
			}

			// 4x4 sub-pixel signed-distance-field anti-aliasing for rounded corners + subtle rim sheen.
			cx := float64(px) + 0.5 - halfW
			cy := float64(py) + 0.5 - halfH
			const aa = 4
			covered := 0
			for sy := 0; sy < aa; sy++ {
				oy := (float64(sy)+0.5)/float64(aa) - 0.5
				for sx := 0; sx < aa; sx++ {
					ox := (float64(sx)+0.5)/float64(aa) - 0.5
					if sdRoundedBox(cx+ox, cy+oy, halfW, halfH, radius) <= 0 {
						covered++
					}
				}
			}
			alpha := float64(covered) / float64(aa*aa)
			dCenter := sdRoundedBox(cx, cy, halfW, halfH, radius)
			if alpha > 0 && dCenter > -0.95 {
				rim := math.Max(0, 1.0-math.Abs(dCenter+0.35)/0.65)
				src = blendGamma(borderCol, src, 0.26*rim)
			}
			pixels[py*pxW+px] = blendGamma(src, bg, alpha)
		}
	}

	out := make([]string, 0, rows)
	for ry := 0; ry < rows; ry++ {
		var sb strings.Builder
		for cx := 0; cx < cols; cx++ {
			top := pixels[(2*ry)*pxW+cx]
			bot := pixels[(2*ry+1)*pxW+cx]
			fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm▀",
				clampByte(top.r), clampByte(top.g), clampByte(top.b),
				clampByte(bot.r), clampByte(bot.g), clampByte(bot.b),
			)
		}
		sb.WriteString("\x1b[0m")
		out = append(out, sb.String())
	}
	return out
}

type artLoadedMsg struct {
	Token   uint64
	TrackID string
	Img     image.Image
}

func resolveTrackArtImage(ctx context.Context, t catalog.Track) image.Image {
	artURI := mpris.DesktopArtURL(t)
	if artURI == "" {
		return nil
	}

	var data []byte
	if strings.HasPrefix(artURI, "file://") {
		p := strings.TrimPrefix(artURI, "file://")
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		data = b
	} else {
		cacheDir := artCacheDirTUI()
		cachePath := ""
		if cacheDir != "" {
			sum := sha256.Sum256([]byte(artURI))
			cachePath = filepath.Join(cacheDir, hex.EncodeToString(sum[:])+".jpg")
			if b, err := os.ReadFile(cachePath); err == nil && len(b) > 0 {
				data = b
			}
		}
		if len(data) == 0 {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, artURI, nil)
			if err != nil {
				return nil
			}
			req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Resona)")
			client := &http.Client{Timeout: 6 * time.Second}
			resp, err := client.Do(req)
			if err != nil {
				return nil
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return nil
			}
			b, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024+1))
			if err != nil || len(b) == 0 || len(b) > 4*1024*1024 {
				return nil
			}
			data = b
			if cachePath != "" {
				if err := os.MkdirAll(filepath.Dir(cachePath), 0o700); err == nil {
					tmp := cachePath + ".tmp"
					if err := os.WriteFile(tmp, data, 0o600); err == nil {
						_ = os.Rename(tmp, cachePath)
					}
				}
			}
		}
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return img
}

func artCacheDirTUI() string {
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

type artRenderKey struct {
	trackID string
	cols    int
	rows    int
	themeID string
	bg      lipgloss.Color
}

type artStore struct {
	mu       sync.RWMutex
	imgs     map[string]image.Image
	rendered map[artRenderKey][]string
}

func newArtStore() *artStore {
	return &artStore{
		imgs:     make(map[string]image.Image),
		rendered: make(map[artRenderKey][]string),
	}
}

func (s *artStore) SetImage(trackID string, img image.Image) {
	if s == nil || trackID == "" || img == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.imgs) > 24 {
		s.imgs = make(map[string]image.Image)
	}
	s.imgs[trackID] = img
	for k := range s.rendered {
		if k.trackID == trackID {
			delete(s.rendered, k)
		}
	}
}

func (s *artStore) Image(trackID string) image.Image {
	if s == nil || trackID == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.imgs[trackID]
}

func (s *artStore) Render(trackID string, cols, rows int, th Theme, bg lipgloss.Color) []string {
	key := artRenderKey{trackID: trackID, cols: cols, rows: rows, themeID: th.ID, bg: bg}
	if s != nil {
		s.mu.RLock()
		if cached, ok := s.rendered[key]; ok {
			s.mu.RUnlock()
			return cached
		}
		img := s.imgs[trackID]
		s.mu.RUnlock()

		lines := renderRoundedArt(img, cols, rows, th, bg)
		s.mu.Lock()
		if len(s.rendered) > 48 {
			s.rendered = make(map[artRenderKey][]string)
		}
		s.rendered[key] = lines
		s.mu.Unlock()
		return lines
	}
	return renderRoundedArt(nil, cols, rows, th, bg)
}

// renderSymmetricWaveform draws a centered, mirror-symmetric half-block audio waveform bar strip.
func renderSymmetricWaveform(width, rows int, phase float64, playing bool, th Theme, bg lipgloss.Color) []string {
	if width < 6 || rows < 3 {
		return nil
	}
	if rows%2 == 0 {
		rows--
	}
	mid := rows / 2
	barCount := max(4, (width+1)/2)

	amps := make([]float64, barCount)
	for i := 0; i < barCount; i++ {
		u := float64(i) / float64(max(1, barCount-1))
		swell := 0.50 + 0.50*math.Sin(u*7.4-phase*0.85+0.4)
		pulse := 0.50 + 0.50*math.Sin(u*18.2+phase*2.15)
		fine := 0.50 + 0.50*math.Cos(u*33.0-phase*3.45)
		raw := 0.14 + 0.86*(0.50*swell+0.32*pulse+0.18*fine)
		edge := 0.36 + 0.64*math.Sin(math.Pi*u)
		hNorm := raw * edge
		if !playing {
			hNorm = 0.08 + 0.22*hNorm
		}
		amps[i] = hNorm * (float64(mid) + 0.90)
	}

	barStyle := lipgloss.NewStyle().Foreground(th.Accent).Background(bg)
	spaceStyle := lipgloss.NewStyle().Background(bg)
	trail := max(0, width-(barCount*2-1))

	out := make([]string, 0, rows)
	for r := 0; r < rows; r++ {
		var sb strings.Builder
		for i := 0; i < barCount; i++ {
			amp := amps[i]
			ch := " "
			switch {
			case r == mid:
				if amp >= 0.48 {
					ch = "█"
				} else {
					ch = "▪"
				}
			case r < mid:
				dist := float64(mid - r)
				if amp >= dist+0.82 {
					ch = "█"
				} else if amp >= dist+0.18 {
					ch = "▄"
				}
			default:
				dist := float64(r - mid)
				if amp >= dist+0.82 {
					ch = "█"
				} else if amp >= dist+0.18 {
					ch = "▀"
				}
			}
			if ch == " " {
				sb.WriteString(spaceStyle.Render(" "))
			} else {
				sb.WriteString(barStyle.Render(ch))
			}
			if i+1 < barCount {
				sb.WriteString(spaceStyle.Render(" "))
			}
		}
		if trail > 0 {
			sb.WriteString(spaceStyle.Render(strings.Repeat(" ", trail)))
		}
		out = append(out, sb.String())
	}
	return out
}

// Placeholder helper for unused color.Color import check
var _ = color.RGBA{}
