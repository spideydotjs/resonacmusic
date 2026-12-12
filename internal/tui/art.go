package tui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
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

type ArtMode string

const (
	ArtAuto   ArtMode = "auto"
	ArtSmooth ArtMode = "smooth"
	ArtBlocks ArtMode = "blocks"
	ArtOff    ArtMode = "off"
)

func ParseArtMode(s string) ArtMode {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "smooth":
		return ArtSmooth
	case "blocks":
		return ArtBlocks
	case "off":
		return ArtOff
	default:
		return ArtAuto
	}
}

func (m ArtMode) Next() ArtMode {
	switch m {
	case ArtAuto:
		return ArtSmooth
	case ArtSmooth:
		return ArtBlocks
	case ArtBlocks:
		return ArtOff
	default:
		return ArtAuto
	}
}

func (m ArtMode) Label() string {
	switch m {
	case ArtSmooth:
		return "Smooth Cover"
	case ArtBlocks:
		return "Pixel Blocks"
	case ArtOff:
		return "Off"
	default:
		return "Auto"
	}
}

func supportsKittyGraphics() bool {
	if os.Getenv("RESONA_KITTY_ART") == "0" {
		return false
	}
	if os.Getenv("KITTY_WINDOW_ID") != "" || os.Getenv("GHOSTTY_RESOURCES_DIR") != "" || os.Getenv("WEZTERM_EXECUTABLE") != "" {
		return true
	}
	term := strings.ToLower(os.Getenv("TERM"))
	prog := strings.ToLower(os.Getenv("TERM_PROGRAM"))
	return strings.Contains(term, "kitty") || prog == "ghostty" || prog == "wezterm"
}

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

// extractCoverPalette extracts smooth dark base, rich midtone, and vibrant highlight colors from album artwork.
func extractCoverPalette(img image.Image, th Theme) (baseCol, midCol, glowCol rgb) {
	baseCol = parseHexColor(th.Surface)
	midCol = parseHexColor(th.HighlightBg)
	glowCol = parseHexColor(th.Accent)
	if img == nil {
		return
	}
	crop := squareCropBounds(img)
	if crop.Dx() <= 0 || crop.Dy() <= 0 {
		return
	}

	const grid = 12
	var samples []rgb
	var bestSat float64 = -1
	var bestVibrant rgb
	var sumR, sumG, sumB float64
	var minLum float64 = 999
	var darkest rgb

	for gy := 0; gy < grid; gy++ {
		for gx := 0; gx < grid; gx++ {
			c := sampleSmoothDownscale(img, crop, gx, gy, grid, grid)
			samples = append(samples, c)
			sumR += c.r
			sumG += c.g
			sumB += c.b
			maxC := math.Max(c.r, math.Max(c.g, c.b))
			minC := math.Min(c.r, math.Min(c.g, c.b))
			lum := 0.299*c.r + 0.587*c.g + 0.114*c.b
			sat := (maxC - minC) * (0.4 + 0.6*(lum/255.0))
			if sat > bestSat {
				bestSat = sat
				bestVibrant = c
			}
			if lum < minLum && lum > 14 {
				minLum = lum
				darkest = c
			}
		}
	}
	if len(samples) == 0 {
		return
	}
	n := float64(len(samples))
	avg := rgb{r: sumR / n, g: sumG / n, b: sumB / n}
	if minLum < 999 {
		baseCol = blendGamma(darkest, avg, 0.55)
	} else {
		baseCol = blendGamma(parseHexColor(th.Bg), avg, 0.45)
	}
	midCol = avg
	if bestSat > 18 {
		glowCol = bestVibrant
	} else {
		glowCol = blendGamma(avg, glowCol, 0.50)
	}
	return
}

func encodePixelLines(pixels []rgb, alphas []float64, cols, rows int, bg rgb) []string {
	bgR, bgG, bgB := clampByte(bg.r), clampByte(bg.g), clampByte(bg.b)
	pxW := cols
	out := make([]string, 0, rows)
	for ry := 0; ry < rows; ry++ {
		var sb strings.Builder
		for cx := 0; cx < cols; cx++ {
			tIdx := (2*ry)*pxW + cx
			bIdx := (2*ry+1)*pxW + cx
			topA := alphas[tIdx]
			botA := alphas[bIdx]
			if topA <= 0.02 && botA <= 0.02 {
				fmt.Fprintf(&sb, "\x1b[48;2;%d;%d;%dm ", bgR, bgG, bgB)
				continue
			}
			top := pixels[tIdx]
			bot := pixels[bIdx]
			tr, tg, tb := clampByte(top.r), clampByte(top.g), clampByte(top.b)
			br, bgc, bb := clampByte(bot.r), clampByte(bot.g), clampByte(bot.b)
			if math.Abs(float64(int(tr)-int(br)))+math.Abs(float64(int(tg)-int(bgc)))+math.Abs(float64(int(tb)-int(bb))) <= 9 {
				ar := uint8((int(tr) + int(br)) / 2)
				ag := uint8((int(tg) + int(bgc)) / 2)
				ab := uint8((int(tb) + int(bb)) / 2)
				fmt.Fprintf(&sb, "\x1b[48;2;%d;%d;%dm ", ar, ag, ab)
				continue
			}
			fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm▀", tr, tg, tb, br, bgc, bb)
		}
		sb.WriteString("\x1b[0m")
		out = append(out, sb.String())
	}
	return out
}

func applyRoundedMask(srcPixels []rgb, pxW, pxH int, th Theme, bg rgb) ([]rgb, []float64) {
	halfW := float64(pxW) / 2.0
	halfH := float64(pxH) / 2.0
	radius := math.Min(float64(min(pxW, pxH))*0.23, 5.2)
	borderCol := parseHexColor(th.Border)

	pixels := make([]rgb, pxW*pxH)
	alphas := make([]float64, pxW*pxH)
	for py := 0; py < pxH; py++ {
		for px := 0; px < pxW; px++ {
			src := srcPixels[py*pxW+px]
			cx := float64(px) + 0.5 - halfW
			cy := float64(py) + 0.5 - halfH
			d := sdRoundedBox(cx, cy, halfW-0.15, halfH-0.15, radius)
			alpha := (0.55 - d) / 1.10
			if alpha < 0 {
				alpha = 0
			} else if alpha > 1 {
				alpha = 1
			}
			alpha = alpha * alpha * (3 - 2*alpha)
			if alpha > 0.04 && d > -0.95 {
				rim := math.Max(0, 1.0-math.Abs(d+0.30)/0.65)
				src = blendGamma(borderCol, src, 0.28*rim)
			}
			alphas[py*pxW+px] = alpha
			pixels[py*pxW+px] = blendGamma(src, bg, alpha)
		}
	}
	return pixels, alphas
}

// renderSmoothPaletteCover renders a silky-smooth, zero-mosaic rounded vinyl/sleeve card
// tinted with the real album artwork's extracted dominant and vibrant colors.
func renderSmoothPaletteCover(img image.Image, cols, rows int, th Theme, bgColor lipgloss.Color) []string {
	if cols < 4 || rows < 2 {
		return nil
	}
	pxW := cols
	pxH := rows * 2
	bg := parseHexColor(bgColor)
	baseCol, midCol, glowCol := extractCoverPalette(img, th)

	halfW := float64(pxW) / 2.0
	halfH := float64(pxH) / 2.0

	srcPixels := make([]rgb, pxW*pxH)
	for py := 0; py < pxH; py++ {
		for px := 0; px < pxW; px++ {
			nx := (float64(px) + 0.5 - halfW) / halfW
			ny := (float64(py) + 0.5 - halfH) / halfH
			dist := math.Hypot(nx, ny)
			// Smooth diagonal album sheen
			tGrad := 0.5 + 0.5*(nx*0.55+ny*0.45)
			c := blendGamma(baseCol, midCol, tGrad)
			// Concentric vinyl grooves & accent ring
			if dist < 0.78 && dist > 0.42 {
				groove := 0.5 + 0.5*math.Sin((dist-0.42)*36.0)
				c = blendGamma(c, glowCol, 0.14*groove)
			}
			if dist < 0.42 && dist > 0.26 {
				ring := 1.0 - math.Abs(dist-0.34)/0.08
				c = blendGamma(c, glowCol, 0.78*ring)
			} else if dist <= 0.14 {
				c = blendGamma(bg, glowCol, 0.25)
			}
			srcPixels[py*pxW+px] = c
		}
	}
	pixels, alphas := applyRoundedMask(srcPixels, pxW, pxH, th, bg)
	return encodePixelLines(pixels, alphas, cols, rows, bg)
}

// renderRoundedArt renders smooth rounded-corner TrueColor half-block pixel art.
func renderRoundedArt(img image.Image, cols, rows int, th Theme, bgColor lipgloss.Color) []string {
	if cols < 4 || rows < 2 {
		return nil
	}
	if img == nil {
		return renderSmoothPaletteCover(nil, cols, rows, th, bgColor)
	}
	pxW := cols
	pxH := rows * 2
	bg := parseHexColor(bgColor)
	crop := squareCropBounds(img)
	if crop.Dx() <= 0 || crop.Dy() <= 0 {
		return renderSmoothPaletteCover(nil, cols, rows, th, bgColor)
	}

	srcPixels := make([]rgb, pxW*pxH)
	for py := 0; py < pxH; py++ {
		for px := 0; px < pxW; px++ {
			srcPixels[py*pxW+px] = sampleSmoothDownscale(img, crop, px, py, pxW, pxH)
		}
	}
	pixels, alphas := applyRoundedMask(srcPixels, pxW, pxH, th, bg)
	return encodePixelLines(pixels, alphas, cols, rows, bg)
}

// renderKittyArtPNG renders crisp HD rounded-corner album art via Kitty Graphics Protocol (C=1 overlay).
func renderKittyArtPNG(img image.Image, cols, rows int, th Theme, bgColor lipgloss.Color) []string {
	if img == nil || cols < 4 || rows < 2 {
		return renderSmoothPaletteCover(img, cols, rows, th, bgColor)
	}
	pxW := min(320, max(128, cols*14))
	pxH := pxW
	crop := squareCropBounds(img)
	if crop.Dx() <= 0 || crop.Dy() <= 0 {
		return renderSmoothPaletteCover(nil, cols, rows, th, bgColor)
	}

	rgba := image.NewRGBA(image.Rect(0, 0, pxW, pxH))
	half := float64(pxW) / 2.0
	radius := float64(pxW) * 0.16
	borderCol := parseHexColor(th.Border)

	for py := 0; py < pxH; py++ {
		for px := 0; px < pxW; px++ {
			src := sampleSmoothDownscale(img, crop, px, py, pxW, pxH)
			cx := float64(px) + 0.5 - half
			cy := float64(py) + 0.5 - half
			d := sdRoundedBox(cx, cy, half-0.5, half-0.5, radius)
			alpha := math.Max(0, math.Min(1, 0.55-d))
			if alpha > 0.02 && d > -2.0 {
				rim := math.Max(0, 1.0-math.Abs(d+0.8)/1.4)
				src = blendGamma(borderCol, src, 0.25*rim)
			}
			a := clampByte(alpha * 255.0)
			rgba.SetRGBA(px, py, color.RGBA{
				R: uint8(float64(clampByte(src.r)) * float64(a) / 255.0),
				G: uint8(float64(clampByte(src.g)) * float64(a) / 255.0),
				B: uint8(float64(clampByte(src.b)) * float64(a) / 255.0),
				A: a,
			})
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, rgba); err != nil {
		return renderSmoothPaletteCover(img, cols, rows, th, bgColor)
	}
	b64 := base64.StdEncoding.EncodeToString(buf.Bytes())

	// Build blank canvas rows so layout & borders remain exact width cols and height rows
	bgCell := lipgloss.NewStyle().Background(bgColor).Render(strings.Repeat(" ", cols))
	out := make([]string, rows)
	for i := range out {
		out[i] = bgCell
	}
	// Transmit & display inline at current cursor without advancing cursor (C=1, q=2)
	var esc strings.Builder
	const chunk = 4096
	for off := 0; off < len(b64); off += chunk {
		end := off + chunk
		more := 1
		if end >= len(b64) {
			end = len(b64)
			more = 0
		}
		if off == 0 {
			fmt.Fprintf(&esc, "\x1b_Ga=T,f=100,c=%d,r=%d,C=1,q=2,m=%d;%s\x1b\\", cols, rows, more, b64[off:end])
		} else {
			fmt.Fprintf(&esc, "\x1b_Gm=%d;%s\x1b\\", more, b64[off:end])
		}
	}
	out[0] = esc.String() + out[0]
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
	mode    ArtMode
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

func (s *artStore) Render(trackID string, mode ArtMode, cols, rows int, th Theme, bg lipgloss.Color) []string {
	if mode == ArtOff {
		return nil
	}
	effective := mode
	if effective == ArtAuto {
		if supportsKittyGraphics() && s != nil && s.Image(trackID) != nil {
			effective = ArtMode("kitty")
		} else {
			effective = ArtSmooth
		}
	}
	key := artRenderKey{trackID: trackID, mode: effective, cols: cols, rows: rows, themeID: th.ID, bg: bg}
	if s != nil {
		s.mu.RLock()
		if cached, ok := s.rendered[key]; ok {
			s.mu.RUnlock()
			return cached
		}
		img := s.imgs[trackID]
		s.mu.RUnlock()

		var lines []string
		switch effective {
		case ArtMode("kitty"):
			lines = renderKittyArtPNG(img, cols, rows, th, bg)
		case ArtBlocks:
			lines = renderRoundedArt(img, cols, rows, th, bg)
		default:
			lines = renderSmoothPaletteCover(img, cols, rows, th, bg)
		}
		s.mu.Lock()
		if len(s.rendered) > 48 {
			s.rendered = make(map[artRenderKey][]string)
		}
		s.rendered[key] = lines
		s.mu.Unlock()
		return lines
	}
	return renderSmoothPaletteCover(nil, cols, rows, th, bg)
}
