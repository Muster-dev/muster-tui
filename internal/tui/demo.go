package tui

import (
	"fmt"
	"strings"

	"github.com/Muster-dev/muster-tui/internal/theme"
	tea "github.com/charmbracelet/bubbletea"
)

// Demo is also the standalone --demo model. It has no engine, project,
// credentials, timers or command dispatcher. All transitions stay in memory.
type Demo struct {
	w, h  int
	step  int
	zones *clickZones
}

func NewDemo(noMouse bool) *Demo {
	d := &Demo{}
	if !noMouse {
		d.zones = newClickZones()
	}
	return d
}

func (*Demo) Init() tea.Cmd { return nil }

var tourSteps = []struct {
	label, title, command, note, hint string
}{
	{"Plan", "Preview the order", "muster deploy --dry-run",
		"The API needs the cache. The web app needs the API.",
		"Check the target and order before running any hooks."},
	{"Deploy", "A deploy stops at web", "muster deploy",
		"The cache and API passed their health checks.",
		"The web build stopped. Inspect the failure next."},
	{"Explain", "Find the failed step", "muster explain web",
		"npm ci: package-lock.json is out of sync",
		"Update and commit the lockfile before retrying web."},
	{"Retry", "Check the fix", "muster deploy web",
		"The lockfile is up to date. All checks pass.",
		"Try muster setup --scan --dry-run in your own project."},
}

func (d *Demo) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if d.input(msg) {
		return d, tea.Quit
	}
	return d, nil
}

// Returning true closes the tour. Inside muster-tui this returns to the
// previous screen, while a standalone tour returns to the shell.
func (d *Demo) input(msg tea.Msg) bool {
	var key string
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		d.w, d.h = v.Width, v.Height
	case tea.KeyMsg:
		key = v.String()
	case tea.MouseMsg:
		if v.Action != tea.MouseActionPress || v.Button != tea.MouseButtonLeft {
			return false
		}
		key, _ = d.zones.hit(v.X, v.Y)
	}
	switch key {
	case "esc", "q", "ctrl+c":
		return true
	case "enter", " ":
		if d.step == len(tourSteps)-1 {
			return true
		}
		d.step++
	case "right", "j", "down":
		d.step = min(d.step+1, len(tourSteps)-1)
	case "left", "k", "up", "backspace":
		d.step = max(d.step-1, 0)
	case "r":
		d.step = 0
	case "1", "2", "3", "4":
		d.step = int(key[0] - '1')
	}
	return false
}

func (d *Demo) View() string {
	if d.w < 1 || d.h < 1 {
		return ""
	}
	if d.w < minW || d.h < minH {
		return block([]string{"muster demo", "Use at least 60 × 16 cells.", "q  quit"}, d.w, d.h)
	}
	d.zones.begin()
	w := min(d.w-4, 82)
	step := tourSteps[d.step]
	title := spread(theme.Brand.Render("muster")+theme.Dim.Render("  /  bookshop"), theme.AccentFg.Render("Demo · sample data only"), w)
	var tabs []string
	for i, s := range tourSteps {
		label := fmt.Sprintf("%d %s", i+1, s.label)
		if i == d.step {
			label = theme.Brand.Render("[" + label + "]")
		} else {
			label = theme.Dim.Render(" " + label + " ")
		}
		tabs = append(tabs, d.zones.mark(fmt.Sprint(i+1), label))
	}
	body := []string{title, "", strings.Join(tabs, "  "), "", theme.Title.Render(step.title), theme.AccentFg.Render("$ ") + step.command, ""}
	for i, name := range []string{"redis", "api", "web"} {
		value := theme.OK.Render(theme.GlyphOK + " healthy")
		switch {
		case d.step == 0:
			value = theme.Dim.Render("planned")
		case i == 2 && d.step != 3:
			value = theme.Err.Render(theme.GlyphFail + " build failed")
		}
		body = append(body, paint(fmt.Sprintf("  %d   %-11s", i+1, name)+value, w, bgSeq(theme.Surface)))
	}
	if d.h >= 20 {
		body = append(body, "")
	}
	body = append(body, wrap(step.note, w)...)
	body = append(body, wrapDim(step.hint, w)...)
	if d.h >= 24 && d.step == len(tourSteps)-1 {
		body = append(body, "", theme.Dim.Render("Contribute  ")+code("getmuster.dev/contribute"))
	}
	next := "next"
	if d.step == len(tourSteps)-1 {
		next = "finish"
	}
	hints := []string{
		d.zones.mark("enter", keyHint("enter", next)),
		d.zones.mark("left", keyHint("←", "back")),
		d.zones.mark("r", keyHint("r", "restart")),
		d.zones.mark("esc", keyHint("esc", "exit")),
	}
	body = append(body, "", strings.Join(hints, "   "))
	out := make([]string, max(0, (d.h-len(body))/3))
	out = append(out, column(body, w, d.w)...)
	return d.zones.scan(block(out, d.w, d.h))
}
