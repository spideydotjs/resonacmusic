package tui

import (
	"github.com/charmbracelet/lipgloss"
)

// Resona dark palette inspired by the Resona SVG reference & logo (#c6ff68 accent).
var (
	colorBg          = lipgloss.Color("#1e1e2e")
	colorSurface     = lipgloss.Color("#242435")
	colorContainer   = lipgloss.Color("#2b2b3d")
	colorHighlightBg = lipgloss.Color("#343e30")
	colorAccent      = lipgloss.Color("#c6ff68")
	colorOnAccent    = lipgloss.Color("#1e1e2e")
	colorSecondary   = lipgloss.Color("#c6ff68")
	colorText        = lipgloss.Color("#dedee9")
	colorMuted       = lipgloss.Color("#9292a6")
	colorBorder      = lipgloss.Color("#414153")
	colorError       = lipgloss.Color("#ff6b6b")
	colorLiked       = lipgloss.Color("#ff8fb1")
)

type Styles struct {
	HeaderBar      lipgloss.Style
	LogoBadge      lipgloss.Style
	TabActive      lipgloss.Style
	TabInactive    lipgloss.Style
	ChipActive     lipgloss.Style
	ChipInactive   lipgloss.Style
	Pane           lipgloss.Style
	PaneFocused    lipgloss.Style
	SectionHeading lipgloss.Style
	Row            lipgloss.Style
	RowSelected    lipgloss.Style
	RowPlaying     lipgloss.Style
	Muted          lipgloss.Style
	Accent         lipgloss.Style
	Secondary      lipgloss.Style
	Error          lipgloss.Style
	Liked          lipgloss.Style
	PlayerBar      lipgloss.Style
	HelpBox        lipgloss.Style
	Toast          lipgloss.Style
}

func NewStyles() Styles {
	return Styles{
		HeaderBar: lipgloss.NewStyle().
			Background(colorSurface).
			Padding(0, 1),
		LogoBadge: lipgloss.NewStyle().
			Background(colorAccent).
			Foreground(colorOnAccent).
			Bold(true).
			Padding(0, 1),
		TabActive: lipgloss.NewStyle().
			Background(colorAccent).
			Foreground(colorOnAccent).
			Bold(true).
			Padding(0, 1),
		TabInactive: lipgloss.NewStyle().
			Background(colorSurface).
			Foreground(colorMuted).
			Padding(0, 1),
		ChipActive: lipgloss.NewStyle().
			Background(colorAccent).
			Foreground(colorOnAccent).
			Bold(true).
			Padding(0, 1),
		ChipInactive: lipgloss.NewStyle().
			Background(colorSurface).
			Foreground(colorMuted).
			Padding(0, 1),
		Pane: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorBorder).
			Padding(0, 1),
		PaneFocused: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorAccent).
			Padding(0, 1),
		SectionHeading: lipgloss.NewStyle().
			Foreground(colorText).
			Bold(true),
		Row: lipgloss.NewStyle().
			Foreground(colorText),
		RowSelected: lipgloss.NewStyle().
			Background(colorHighlightBg).
			Foreground(colorAccent).
			Bold(true),
		RowPlaying: lipgloss.NewStyle().
			Foreground(colorAccent).
			Bold(true),
		Muted: lipgloss.NewStyle().
			Foreground(colorMuted),
		Accent: lipgloss.NewStyle().
			Foreground(colorAccent).
			Bold(true),
		Secondary: lipgloss.NewStyle().
			Foreground(colorAccent).
			Bold(true),
		Error: lipgloss.NewStyle().
			Foreground(colorError).
			Bold(true),
		Liked: lipgloss.NewStyle().
			Foreground(colorLiked),
		PlayerBar: lipgloss.NewStyle().
			Background(colorSurface),
		HelpBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorAccent).
			Background(colorBg).
			Padding(1, 2),
		Toast: lipgloss.NewStyle().
			Foreground(colorOnAccent).
			Background(colorAccent).
			Bold(true).
			Padding(0, 1),
	}
}
