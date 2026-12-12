package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"resonac/internal/catalog"
	"resonac/internal/mpris"
	"resonac/internal/player"
	"resonac/internal/tui"
)

const version = "0.12.0"

func main() {
	showVersion := flag.Bool("version", false, "Print version and exit")
	openHome := flag.Bool("home", false, "Start on Home")
	openLib := flag.Bool("library", false, "Start on Library")
	searchQuery := flag.String("search", "", "Start on Search with query")
	quality := flag.String("quality", "standard", "Streaming quality (standard or saver)")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Resona CLI %s — Terminal music client powered by Charmbracelet Bubble Tea & Lip Gloss\n\n", version)
		fmt.Fprintf(os.Stderr, "Usage:\n  resonac [flags] [search query]\n\nFlags:\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if *showVersion {
		fmt.Printf("Resona CLI %s\n", version)
		return
	}

	query := strings.TrimSpace(*searchQuery)
	if query == "" && flag.NArg() > 0 {
		query = strings.TrimSpace(strings.Join(flag.Args(), " "))
	}

	tab := tui.TabHome
	if query != "" {
		tab = tui.TabSearch
	} else if *openLib {
		tab = tui.TabLibrary
	} else if *openHome {
		tab = tui.TabHome
	}

	ply, err := player.NewMPV()
	if err != nil {
		fmt.Fprintf(os.Stderr, "resonac: %v\n", err)
		os.Exit(1)
	}
	defer ply.Close()

	mprisSvc, err := mpris.New(nil)
	if err == nil && mprisSvc != nil {
		defer mprisSvc.Close()
	}

	client := catalog.NewClient()
	m := tui.NewModel(client, ply, tui.Options{
		InitialTab:   tab,
		InitialQuery: query,
		Quality:      *quality,
		MPRIS:        mprisSvc,
	})

	prog := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	if mprisSvc != nil {
		mprisSvc.SetDispatch(func(act mpris.Action) {
			prog.Send(tui.MPRISActionMsg{Action: act})
		})
	}
	if _, err := prog.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "resonac: %v\n", err)
		os.Exit(1)
	}
}
