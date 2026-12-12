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

func supportsOctants() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("RESONA_ART_GLYPHS"))) {
	case "quad", "quadrants", "blocks":
		return false
	case "octant", "octants":
		return true
	}
	if supportsKittyGraphics() {
		return true
	}
	prog := strings.ToLower(os.Getenv("TERM_PROGRAM"))
	term := strings.ToLower(os.Getenv("TERM"))
	if prog == "kgx" || strings.Contains(term, "foot") {
		return true
	}
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("VTE_VERSION"))); err == nil && v >= 8000 {
		return true
	}
	return false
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

// sampleSmoothDownscale computes a 4x4 Gaussian-weighted supersampled pixel over the crop rectangle.
// A slightly wider 1.35x kernel softly anti-aliases high-frequency portrait edges when downscaling to terminal cells.
func sampleSmoothDownscale(img image.Image, crop image.Rectangle, px, py, outW, outH int) rgb {
	cw := float64(crop.Dx())
	ch := float64(crop.Dy())
	cellW := cw / float64(outW)
	cellH := ch / float64(outH)
	span := 1.0
	if cellW > 2.0 || cellH > 2.0 {
		span = 1.35
	}

	cx := float64(crop.Min.X) + (float64(px)+0.5)*cellW
	cy := float64(crop.Min.Y) + (float64(py)+0.5)*cellH
	sx0 := cx - 0.5*cellW*span
	sy0 := cy - 0.5*cellH*span

	const sub = 4
	var sr, sg, sb float64
	var wSum float64
	for iy := 0; iy < sub; iy++ {
		fy := (float64(iy) + 0.5) / float64(sub)
		dy := (fy - 0.5) * 2.0
		sy := sy0 + fy*cellH*span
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
			dx := (fx - 0.5) * 2.0
			sx := sx0 + fx*cellW*span
			wt := 1.0 - 0.35*(dx*dx+dy*dy)*0.5
			if wt < 0.2 {
				wt = 0.2
			}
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
			sr += bilerp(r00, r10, r01, r11) * wt
			sg += bilerp(g00, g10, g01, g11) * wt
			sb += bilerp(b00, b10, b01, b11) * wt
			wSum += wt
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
	radius := math.Min(float64(min(pxW, pxH))*0.10, 1.45)

	pixels := make([]rgb, pxW*pxH)
	alphas := make([]float64, pxW*pxH)
	for py := 0; py < pxH; py++ {
		for px := 0; px < pxW; px++ {
			src := srcPixels[py*pxW+px]
			cx := float64(px) + 0.5 - halfW
			cy := float64(py) + 0.5 - halfH
			d := sdRoundedBox(cx, cy, halfW-0.1, halfH-0.1, radius)
			alpha := (0.55 - d) / 1.10
			if alpha < 0 {
				alpha = 0
			} else if alpha > 1 {
				alpha = 1
			}
			alpha = alpha * alpha * (3 - 2*alpha)
			alphas[py*pxW+px] = alpha
			pixels[py*pxW+px] = blendGamma(src, bg, alpha)
		}
	}
	return pixels, alphas
}

var (
	octantRunes    [256]rune
	quadrantRunes  = [16]rune{' ', '▘', '▝', '▀', '▖', '▌', '▞', '▛', '▗', '▚', '▐', '▜', '▄', '▙', '▟', '█'}
	vteOctantMasks = [230]uint8{
		0x04, 0x06, 0x07, 0x08, 0x09, 0x0b, 0x0c, 0x0d, 0x0e, 0x10, 0x11, 0x12, 0x13, 0x15, 0x16, 0x17,
		0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f, 0x20, 0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27,
		0x29, 0x2a, 0x2b, 0x2c, 0x2d, 0x2e, 0x2f, 0x30, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37, 0x38,
		0x39, 0x3a, 0x3b, 0x3c, 0x3d, 0x3e, 0x41, 0x42, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48, 0x49, 0x4a,
		0x4b, 0x4c, 0x4d, 0x4e, 0x4f, 0x51, 0x52, 0x53, 0x54, 0x56, 0x57, 0x58, 0x59, 0x5b, 0x5c, 0x5d,
		0x5e, 0x60, 0x61, 0x62, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68, 0x69, 0x6a, 0x6b, 0x6c, 0x6d, 0x6e,
		0x6f, 0x70, 0x71, 0x72, 0x73, 0x74, 0x75, 0x76, 0x77, 0x78, 0x79, 0x7a, 0x7b, 0x7c, 0x7d, 0x7e,
		0x7f, 0x81, 0x82, 0x83, 0x84, 0x85, 0x86, 0x87, 0x88, 0x89, 0x8a, 0x8b, 0x8c, 0x8d, 0x8e, 0x8f,
		0x90, 0x91, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98, 0x99, 0x9a, 0x9b, 0x9c, 0x9d, 0x9e, 0x9f,
		0xa1, 0xa2, 0xa3, 0xa4, 0xa6, 0xa7, 0xa8, 0xa9, 0xab, 0xac, 0xad, 0xae, 0xb0, 0xb1, 0xb2, 0xb3,
		0xb4, 0xb5, 0xb6, 0xb7, 0xb8, 0xb9, 0xba, 0xbb, 0xbc, 0xbd, 0xbe, 0xbf, 0xc1, 0xc2, 0xc3, 0xc4,
		0xc5, 0xc6, 0xc7, 0xc8, 0xc9, 0xca, 0xcb, 0xcc, 0xcd, 0xce, 0xcf, 0xd0, 0xd1, 0xd2, 0xd3, 0xd4,
		0xd5, 0xd6, 0xd7, 0xd8, 0xd9, 0xda, 0xdb, 0xdc, 0xdd, 0xde, 0xdf, 0xe0, 0xe1, 0xe2, 0xe3, 0xe4,
		0xe5, 0xe6, 0xe7, 0xe8, 0xe9, 0xea, 0xeb, 0xec, 0xed, 0xee, 0xef, 0xf1, 0xf2, 0xf3, 0xf4, 0xf6,
		0xf7, 0xf8, 0xf9, 0xfb, 0xfd, 0xfe,
	}
)

func init() {
	for i, m := range vteOctantMasks {
		octantRunes[m] = rune(0x1CD00 + i)
	}
	legacy := map[uint8]rune{
		0x00: ' ', 0x03: '\U0001fb82', 0x05: '▘', 0x0a: '▝', 0x0f: '▀',
		0x14: '\U0001fbe6', 0x28: '\U0001fbe7', 0x3f: '\U0001fb85',
		0x50: '▖', 0x55: '▌', 0x5a: '▞', 0x5f: '▛',
		0xa0: '▗', 0xa5: '▚', 0xaa: '▐', 0xaf: '▜',
		0xc0: '▂', 0xf0: '▄', 0xf5: '▙', 0xfa: '▟', 0xfc: '▆', 0xff: '█',
	}
	for m, ch := range legacy {
		octantRunes[m] = ch
	}
}

func colorDistSq(a, b rgb) float64 {
	dr := a.r - b.r
	dg := a.g - b.g
	db := a.b - b.b
	return 0.30*dr*dr + 0.59*dg*dg + 0.11*db*db
}

// quantizeSubcell computes optimal 2-color (bg/fg) representation and subpixel bitmask for a 2xH cell.
func quantizeSubcell(pixels []rgb, fullMask int) (mask int, bg, fg rgb) {
	n := len(pixels)
	if n == 0 {
		return 0, rgb{}, rgb{}
	}
	bestD := -1.0
	c0, c1 := pixels[0], pixels[0]
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			if d := colorDistSq(pixels[i], pixels[j]); d > bestD {
				bestD = d
				c0, c1 = pixels[i], pixels[j]
			}
		}
	}
	if bestD <= 140 {
		var sr, sg, sb float64
		for _, p := range pixels {
			sr += p.r
			sg += p.g
			sb += p.b
		}
		avg := rgb{r: sr / float64(n), g: sg / float64(n), b: sb / float64(n)}
		return 0, avg, avg
	}
	for iter := 0; iter < 3; iter++ {
		var s0r, s0g, s0b, c0n float64
		var s1r, s1g, s1b, c1n float64
		for _, p := range pixels {
			if colorDistSq(p, c1) < colorDistSq(p, c0) {
				s1r += p.r
				s1g += p.g
				s1b += p.b
				c1n++
			} else {
				s0r += p.r
				s0g += p.g
				s0b += p.b
				c0n++
			}
		}
		if c0n == 0 || c1n == 0 {
			break
		}
		c0 = rgb{r: s0r / c0n, g: s0g / c0n, b: s0b / c0n}
		c1 = rgb{r: s1r / c1n, g: s1g / c1n, b: s1b / c1n}
	}
	for i, p := range pixels {
		if colorDistSq(p, c1) < colorDistSq(p, c0) {
			mask |= 1 << i
		}
	}
	if mask == fullMask {
		return 0, c1, c1
	}
	return mask, c0, c1
}

// frameArtLines wraps fixed-width art lines cleanly inside a crisp vector-rounded border
// accented with the cover's dominant color so corners stay razor-sharp without mosaic stair-steps.
func frameArtLines(inner []string, innerW int, th Theme, bgColor lipgloss.Color, accent rgb) []string {
	bg := parseHexColor(bgColor)
	frameCol := blendGamma(parseHexColor(th.Border), accent, 0.34)
	fr, fg, fb := clampByte(frameCol.r), clampByte(frameCol.g), clampByte(frameCol.b)
	br, bgc, bb := clampByte(bg.r), clampByte(bg.g), clampByte(bg.b)
	frameStyle := fmt.Sprintf("\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm", fr, fg, fb, br, bgc, bb)

	out := make([]string, 0, len(inner)+2)
	out = append(out, frameStyle+"╭"+strings.Repeat("─", innerW)+"╮\x1b[0m")
	for _, row := range inner {
		out = append(out, frameStyle+"│\x1b[0m"+row+frameStyle+"│\x1b[0m")
	}
	out = append(out, frameStyle+"╰"+strings.Repeat("─", innerW)+"╯\x1b[0m")
	return out
}

// renderSmoothPaletteCover renders a zero-pixelation vector-rounded album sleeve card
// tinted dynamically with the artwork's extracted dominant and vibrant colors.
func renderSmoothPaletteCover(img image.Image, cols, rows int, th Theme, bgColor lipgloss.Color) []string {
	if cols < 4 || rows < 2 {
		return nil
	}
	bg := parseHexColor(bgColor)
	baseCol, midCol, glowCol := extractCoverPalette(img, th)
	if cols < 6 || rows < 4 {
		fill := blendGamma(bg, baseCol, 0.70)
		fr, fg, fb := clampByte(fill.r), clampByte(fill.g), clampByte(fill.b)
		row := fmt.Sprintf("\x1b[48;2;%d;%d;%dm%s\x1b[0m", fr, fg, fb, strings.Repeat(" ", cols))
		out := make([]string, rows)
		for i := range out {
			out[i] = row
		}
		return out
	}

	innerW := cols - 2
	innerH := rows - 2
	inner := make([]string, innerH)
	glyphRow := innerH / 2
	accentRow := glyphRow + 1
	if innerH <= 3 {
		accentRow = -1
	}

	for r := 0; r < innerH; r++ {
		t := 0.5
		if innerH > 1 {
			t = float64(r) / float64(innerH-1)
		}
		band := blendGamma(blendGamma(bg, baseCol, 0.65), blendGamma(bg, midCol, 0.72), t)
		br, bgc, bb := clampByte(band.r), clampByte(band.g), clampByte(band.b)
		if r == glyphRow {
			icon := "◉"
			gr, gg, gb := clampByte(glowCol.r), clampByte(glowCol.g), clampByte(glowCol.b)
			leftPad := (innerW - 1) / 2
			rightPad := innerW - 1 - leftPad
			inner[r] = fmt.Sprintf("\x1b[48;2;%d;%d;%d;38;2;%d;%d;%dm%s%s%s\x1b[0m",
				br, bgc, bb, gr, gg, gb, strings.Repeat(" ", leftPad), icon, strings.Repeat(" ", rightPad))
			continue
		}
		if r == accentRow {
			ruleW := min(innerW-2, max(4, innerW/2))
			leftPad := (innerW - ruleW) / 2
			rightPad := innerW - ruleW - leftPad
			lineCol := blendGamma(band, glowCol, 0.65)
			lr, lg, lb := clampByte(lineCol.r), clampByte(lineCol.g), clampByte(lineCol.b)
			inner[r] = fmt.Sprintf("\x1b[48;2;%d;%d;%d;38;2;%d;%d;%dm%s%s%s\x1b[0m",
				br, bgc, bb, lr, lg, lb, strings.Repeat(" ", leftPad), strings.Repeat("─", ruleW), strings.Repeat(" ", rightPad))
			continue
		}
		inner[r] = fmt.Sprintf("\x1b[48;2;%d;%d;%dm%s\x1b[0m", br, bgc, bb, strings.Repeat(" ", innerW))
	}
	return frameArtLines(inner, innerW, th, bgColor, glowCol)
}

// renderOctantCard renders real album art at 4x subpixel density (2x4 Octants or 2x2 Quadrants)
// inside a crisp vector-rounded border frame with zero jagged corner pixels.
func renderOctantCard(img image.Image, cols, rows int, th Theme, bgColor lipgloss.Color) []string {
	if cols < 6 || rows < 4 || img == nil {
		return renderSmoothPaletteCover(img, cols, rows, th, bgColor)
	}
	crop := squareCropBounds(img)
	if crop.Dx() <= 0 || crop.Dy() <= 0 {
		return renderSmoothPaletteCover(nil, cols, rows, th, bgColor)
	}

	_, _, glowCol := extractCoverPalette(img, th)
	innerCols := cols - 2
	innerRows := rows - 2
	useOctant := supportsOctants()
	subW, subH := 2, 2
	fullMask := 0x0f
	if useOctant {
		subH = 4
		fullMask = 0xff
	}

	pxW := innerCols * subW
	pxH := innerRows * subH
	pixels := make([]rgb, pxW*pxH)
	for py := 0; py < pxH; py++ {
		for px := 0; px < pxW; px++ {
			pixels[py*pxW+px] = sampleSmoothDownscale(img, crop, px, py, pxW, pxH)
		}
	}

	cellBuf := make([]rgb, subW*subH)
	inner := make([]string, 0, innerRows)
	for ry := 0; ry < innerRows; ry++ {
		var sb strings.Builder
		for cx := 0; cx < innerCols; cx++ {
			idx := 0
			for sy := 0; sy < subH; sy++ {
				for sx := 0; sx < subW; sx++ {
					cellBuf[idx] = pixels[(ry*subH+sy)*pxW+(cx*subW+sx)]
					idx++
				}
			}
			mask, bgc, fgc := quantizeSubcell(cellBuf, fullMask)
			var ch rune
			if useOctant {
				ch = octantRunes[mask]
				if ch == 0 {
					// Four single-corner 1/8 patterns (0x01, 0x02, 0x40, 0x80) invert cleanly
					// to 0xfe, 0xfd, 0xbf, 0x7f (all natively drawn by VTE/Unicode 16).
					inv := mask ^ 0xff
					if octantRunes[inv] != 0 {
						ch = octantRunes[inv]
						bgc, fgc = fgc, bgc
					} else {
						ch = ' '
					}
				}
			} else {
				ch = quadrantRunes[mask&0x0f]
			}
			br, bgG, bb := clampByte(bgc.r), clampByte(bgc.g), clampByte(bgc.b)
			if ch == ' ' {
				fmt.Fprintf(&sb, "\x1b[48;2;%d;%d;%dm ", br, bgG, bb)
			} else {
				fr, fgG, fb := clampByte(fgc.r), clampByte(fgc.g), clampByte(fgc.b)
				fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm%c", fr, fgG, fb, br, bgG, bb, ch)
			}
		}
		sb.WriteString("\x1b[0m")
		inner = append(inner, sb.String())
	}
	return frameArtLines(inner, innerCols, th, bgColor, glowCol)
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
			fmt.Fprintf(&esc, "\x1b_Ga=T,f=100,i=77,c=%d,r=%d,C=1,q=2,m=%d;%s\x1b\\", cols, rows, more, b64[off:end])
		} else {
			fmt.Fprintf(&esc, "\x1b_Gm=%d;%s\x1b\\", more, b64[off:end])
		}
	}
	out[0] = esc.String() + out[0]
	return out
}

const kittyDeleteArtEscape = "\x1b_Ga=d,d=i,i=77,q=2\x1b\\"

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
		} else if s != nil && s.Image(trackID) != nil {
			if strings.EqualFold(strings.TrimSpace(os.Getenv("RESONA_ART_GLYPHS")), "octant") && supportsOctants() {
				effective = ArtMode("octant")
			} else {
				effective = ArtBlocks
			}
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
		case ArtMode("octant"):
			lines = renderOctantCard(img, cols, rows, th, bg)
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
