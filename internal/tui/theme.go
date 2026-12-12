package tui

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/charmbracelet/lipgloss"
)

type Theme struct {
	ID          string
	Name        string
	IsLight     bool
	Bg          lipgloss.Color
	Surface     lipgloss.Color
	Container   lipgloss.Color
	HighlightBg lipgloss.Color
	Accent      lipgloss.Color
	OnAccent    lipgloss.Color
	Text        lipgloss.Color
	Muted       lipgloss.Color
	Border      lipgloss.Color
	Error       lipgloss.Color
	Liked       lipgloss.Color
}

var Themes = []Theme{
	{
		ID:          "resona",
		Name:        "Resona Default",
		Bg:          lipgloss.Color("#1e1e2e"),
		Surface:     lipgloss.Color("#242435"),
		Container:   lipgloss.Color("#2b2b3d"),
		HighlightBg: lipgloss.Color("#343e30"),
		Accent:      lipgloss.Color("#c6ff68"),
		OnAccent:    lipgloss.Color("#1e1e2e"),
		Text:        lipgloss.Color("#dedee9"),
		Muted:       lipgloss.Color("#9292a6"),
		Border:      lipgloss.Color("#414153"),
		Error:       lipgloss.Color("#ff6b6b"),
		Liked:       lipgloss.Color("#ff8fb1"),
	},
	{
		ID:          "catppuccin-mocha",
		Name:        "Catppuccin Mocha",
		Bg:          lipgloss.Color("#1e1e2e"),
		Surface:     lipgloss.Color("#181825"),
		Container:   lipgloss.Color("#313244"),
		HighlightBg: lipgloss.Color("#313244"),
		Accent:      lipgloss.Color("#cba6f7"),
		OnAccent:    lipgloss.Color("#11111b"),
		Text:        lipgloss.Color("#cdd6f4"),
		Muted:       lipgloss.Color("#a6adc8"),
		Border:      lipgloss.Color("#45475a"),
		Error:       lipgloss.Color("#f38ba8"),
		Liked:       lipgloss.Color("#f5c2e7"),
	},
	{
		ID:          "catppuccin-macchiato",
		Name:        "Catppuccin Macchiato",
		Bg:          lipgloss.Color("#24273a"),
		Surface:     lipgloss.Color("#1e2030"),
		Container:   lipgloss.Color("#363a4f"),
		HighlightBg: lipgloss.Color("#363a4f"),
		Accent:      lipgloss.Color("#c6a0f6"),
		OnAccent:    lipgloss.Color("#181926"),
		Text:        lipgloss.Color("#cad3f5"),
		Muted:       lipgloss.Color("#a5adcb"),
		Border:      lipgloss.Color("#494d64"),
		Error:       lipgloss.Color("#ed8796"),
		Liked:       lipgloss.Color("#f5bde6"),
	},
	{
		ID:          "catppuccin-frappe",
		Name:        "Catppuccin Frappe",
		Bg:          lipgloss.Color("#303446"),
		Surface:     lipgloss.Color("#292c3c"),
		Container:   lipgloss.Color("#414559"),
		HighlightBg: lipgloss.Color("#414559"),
		Accent:      lipgloss.Color("#ca9ee6"),
		OnAccent:    lipgloss.Color("#232634"),
		Text:        lipgloss.Color("#c6d0f5"),
		Muted:       lipgloss.Color("#a5adce"),
		Border:      lipgloss.Color("#51576d"),
		Error:       lipgloss.Color("#e78284"),
		Liked:       lipgloss.Color("#f4b8e4"),
	},
	{
		ID:          "catppuccin-latte",
		Name:        "Catppuccin Latte",
		IsLight:     true,
		Bg:          lipgloss.Color("#eff1f5"),
		Surface:     lipgloss.Color("#e6e9ef"),
		Container:   lipgloss.Color("#ccd0da"),
		HighlightBg: lipgloss.Color("#dce0e8"),
		Accent:      lipgloss.Color("#8839ef"),
		OnAccent:    lipgloss.Color("#ffffff"),
		Text:        lipgloss.Color("#4c4f69"),
		Muted:       lipgloss.Color("#6c6f85"),
		Border:      lipgloss.Color("#bcc0cc"),
		Error:       lipgloss.Color("#d20f39"),
		Liked:       lipgloss.Color("#ea76cb"),
	},
	{
		ID:          "tokyo-night",
		Name:        "Tokyo Night",
		Bg:          lipgloss.Color("#1a1b26"),
		Surface:     lipgloss.Color("#16161e"),
		Container:   lipgloss.Color("#24283b"),
		HighlightBg: lipgloss.Color("#292e42"),
		Accent:      lipgloss.Color("#7aa2f7"),
		OnAccent:    lipgloss.Color("#15161e"),
		Text:        lipgloss.Color("#c0caf5"),
		Muted:       lipgloss.Color("#787c99"),
		Border:      lipgloss.Color("#3b4261"),
		Error:       lipgloss.Color("#f7768e"),
		Liked:       lipgloss.Color("#ff757f"),
	},
	{
		ID:          "dracula",
		Name:        "Dracula",
		Bg:          lipgloss.Color("#282a36"),
		Surface:     lipgloss.Color("#21222c"),
		Container:   lipgloss.Color("#343746"),
		HighlightBg: lipgloss.Color("#44475a"),
		Accent:      lipgloss.Color("#bd93f9"),
		OnAccent:    lipgloss.Color("#21222c"),
		Text:        lipgloss.Color("#f8f8f2"),
		Muted:       lipgloss.Color("#8b94b8"),
		Border:      lipgloss.Color("#44475a"),
		Error:       lipgloss.Color("#ff5555"),
		Liked:       lipgloss.Color("#ff79c6"),
	},
	{
		ID:          "gruvbox-dark",
		Name:        "Gruvbox Dark",
		Bg:          lipgloss.Color("#282828"),
		Surface:     lipgloss.Color("#1d2021"),
		Container:   lipgloss.Color("#3c3836"),
		HighlightBg: lipgloss.Color("#3c3836"),
		Accent:      lipgloss.Color("#fabd2f"),
		OnAccent:    lipgloss.Color("#282828"),
		Text:        lipgloss.Color("#ebdbb2"),
		Muted:       lipgloss.Color("#a89984"),
		Border:      lipgloss.Color("#504945"),
		Error:       lipgloss.Color("#fb4934"),
		Liked:       lipgloss.Color("#d3869b"),
	},
	{
		ID:          "nord",
		Name:        "Nord",
		Bg:          lipgloss.Color("#2e3440"),
		Surface:     lipgloss.Color("#272c36"),
		Container:   lipgloss.Color("#3b4252"),
		HighlightBg: lipgloss.Color("#3b4252"),
		Accent:      lipgloss.Color("#88c0d0"),
		OnAccent:    lipgloss.Color("#2e3440"),
		Text:        lipgloss.Color("#eceff4"),
		Muted:       lipgloss.Color("#81a1c1"),
		Border:      lipgloss.Color("#4c566a"),
		Error:       lipgloss.Color("#bf616a"),
		Liked:       lipgloss.Color("#b48ead"),
	},
	{
		ID:          "rose-pine",
		Name:        "Rose Pine",
		Bg:          lipgloss.Color("#191724"),
		Surface:     lipgloss.Color("#1f1d2e"),
		Container:   lipgloss.Color("#26233a"),
		HighlightBg: lipgloss.Color("#26233a"),
		Accent:      lipgloss.Color("#ebbcba"),
		OnAccent:    lipgloss.Color("#191724"),
		Text:        lipgloss.Color("#e0def4"),
		Muted:       lipgloss.Color("#908caa"),
		Border:      lipgloss.Color("#403d52"),
		Error:       lipgloss.Color("#eb6f92"),
		Liked:       lipgloss.Color("#eb6f92"),
	},
	{
		ID:          "kanagawa-wave",
		Name:        "Kanagawa Wave",
		Bg:          lipgloss.Color("#1f1f28"),
		Surface:     lipgloss.Color("#16161d"),
		Container:   lipgloss.Color("#2a2a37"),
		HighlightBg: lipgloss.Color("#2d4f67"),
		Accent:      lipgloss.Color("#7e9cd8"),
		OnAccent:    lipgloss.Color("#16161d"),
		Text:        lipgloss.Color("#dcd7ba"),
		Muted:       lipgloss.Color("#727169"),
		Border:      lipgloss.Color("#54546d"),
		Error:       lipgloss.Color("#e82424"),
		Liked:       lipgloss.Color("#d27e99"),
	},
	{
		ID:          "everforest-dark",
		Name:        "Everforest Dark",
		Bg:          lipgloss.Color("#2d353b"),
		Surface:     lipgloss.Color("#232a2e"),
		Container:   lipgloss.Color("#343f44"),
		HighlightBg: lipgloss.Color("#3d484d"),
		Accent:      lipgloss.Color("#a7c080"),
		OnAccent:    lipgloss.Color("#232a2e"),
		Text:        lipgloss.Color("#d3c6aa"),
		Muted:       lipgloss.Color("#859289"),
		Border:      lipgloss.Color("#4f585e"),
		Error:       lipgloss.Color("#e67e80"),
		Liked:       lipgloss.Color("#d699b6"),
	},
}

func ThemeByID(id string) (Theme, int) {
	for i, t := range Themes {
		if t.ID == id {
			return t, i
		}
	}
	return Themes[0], 0
}

type userSettings struct {
	ThemeID string `json:"theme"`
	Quality string `json:"quality,omitempty"`
	ArtMode string `json:"art_mode,omitempty"`
	ShowArt *bool  `json:"show_art,omitempty"`
}

func settingsFilePath() (string, error) {
	cfgHome := os.Getenv("XDG_CONFIG_HOME")
	if cfgHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		cfgHome = filepath.Join(home, ".config")
	}
	return filepath.Join(cfgHome, "Resona", "resonac.json"), nil
}

func loadUserSettings() userSettings {
	var s userSettings
	p, err := settingsFilePath()
	if err != nil {
		return s
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return s
	}
	_ = json.Unmarshal(raw, &s)
	return s
}

func saveUserSettings(s userSettings) error {
	p, err := settingsFilePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

type Styles struct {
	Theme          Theme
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
	return NewStylesForTheme(Themes[0])
}

func NewStylesForTheme(t Theme) Styles {
	return Styles{
		Theme: t,
		HeaderBar: lipgloss.NewStyle().
			Background(t.Surface).
			Padding(0, 1),
		LogoBadge: lipgloss.NewStyle().
			Background(t.Accent).
			Foreground(t.OnAccent).
			Bold(true).
			Padding(0, 1),
		TabActive: lipgloss.NewStyle().
			Background(t.Accent).
			Foreground(t.OnAccent).
			Bold(true).
			Padding(0, 1),
		TabInactive: lipgloss.NewStyle().
			Background(t.Surface).
			Foreground(t.Muted).
			Padding(0, 1),
		ChipActive: lipgloss.NewStyle().
			Background(t.Accent).
			Foreground(t.OnAccent).
			Bold(true).
			Padding(0, 1),
		ChipInactive: lipgloss.NewStyle().
			Background(t.Surface).
			Foreground(t.Muted).
			Padding(0, 1),
		Pane: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(t.Border).
			Background(t.Bg).
			Padding(0, 1),
		PaneFocused: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(t.Accent).
			Background(t.Bg).
			Padding(0, 1),
		SectionHeading: lipgloss.NewStyle().
			Foreground(t.Text).
			Background(t.Bg).
			Bold(true),
		Row: lipgloss.NewStyle().
			Foreground(t.Text).
			Background(t.Bg),
		RowSelected: lipgloss.NewStyle().
			Background(t.HighlightBg).
			Foreground(t.Accent).
			Bold(true),
		RowPlaying: lipgloss.NewStyle().
			Foreground(t.Accent).
			Background(t.Bg).
			Bold(true),
		Muted: lipgloss.NewStyle().
			Foreground(t.Muted).
			Background(t.Bg),
		Accent: lipgloss.NewStyle().
			Foreground(t.Accent).
			Background(t.Bg).
			Bold(true),
		Secondary: lipgloss.NewStyle().
			Foreground(t.Accent).
			Background(t.Bg).
			Bold(true),
		Error: lipgloss.NewStyle().
			Foreground(t.Error).
			Background(t.Bg).
			Bold(true),
		Liked: lipgloss.NewStyle().
			Foreground(t.Liked).
			Background(t.Bg),
		PlayerBar: lipgloss.NewStyle().
			Background(t.Surface),
		HelpBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(t.Accent).
			Background(t.Bg).
			Foreground(t.Text).
			Padding(1, 2),
		Toast: lipgloss.NewStyle().
			Foreground(t.OnAccent).
			Background(t.Accent).
			Bold(true).
			Padding(0, 1),
	}
}
