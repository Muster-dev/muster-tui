package tui

import (
	"fmt"

	"github.com/Muster-dev/muster-tui/internal/theme"
	tea "github.com/charmbracelet/bubbletea"
)

// choiceMsg opens a picker: a question and a few ways to answer it (each
// runs its own command), plus Cancel.
type choiceMsg struct {
	title  string
	body   []string
	opts   []choiceOpt
	danger bool // red title (destructive)
}

type choiceOpt struct {
	label, desc string
	cmd         tea.Cmd
}

type choice struct {
	env *Env
	msg choiceMsg
	sel int
}

func newChoice(env *Env, m choiceMsg) *choice { return &choice{env: env, msg: m} }

func (c *choice) Title() string { return "" }

// options are the choices plus Cancel.
func (c *choice) options() []choiceOpt {
	return append(append([]choiceOpt{}, c.msg.opts...), choiceOpt{label: "Cancel"})
}

func (c *choice) HandleKey(k tea.KeyMsg) (overlay, tea.Cmd) {
	opts := c.options()
	switch s := k.String(); s {
	case "down", "j", "tab":
		c.sel = (c.sel + 1) % len(opts)
	case "up", "k", "shift+tab":
		c.sel = (c.sel - 1 + len(opts)) % len(opts)
	case "enter":
		return nil, opts[c.sel].cmd
	case "esc", "q", "n":
		return nil, nil
	default:
		if len(s) == 1 && s[0] >= '1' && s[0] <= '9' {
			if i := int(s[0] - '1'); i < len(c.msg.opts) {
				return nil, c.msg.opts[i].cmd
			}
		}
	}
	return c, nil
}

func (c *choice) Click(id string) (overlay, tea.Cmd) {
	var i int
	if _, err := fmt.Sscanf(id, "ov:opt:%d", &i); err == nil {
		if opts := c.options(); i >= 0 && i < len(opts) {
			return nil, opts[i].cmd
		}
	}
	return c, nil
}

func (c *choice) Wheel(delta int) overlay {
	n := len(c.options())
	c.sel = ((c.sel+delta)%n + n) % n
	return c
}

func (c *choice) lines(w int) []string {
	title := theme.Title.Render(c.msg.title)
	if c.msg.danger {
		title = theme.Err.Render(c.msg.title)
	}
	lines := []string{title, ""}
	for _, b := range c.msg.body {
		for _, l := range wrap(b, w) {
			lines = append(lines, theme.Dim.Render(l))
		}
	}
	if len(c.msg.body) > 0 {
		lines = append(lines, "")
	}
	for i, o := range c.options() {
		n := " "
		if i < len(c.msg.opts) {
			n = fmt.Sprintf("%d", i+1)
		}
		label := theme.Key.Render(n) + "  " + theme.Base.Render(o.label)
		if o.desc != "" {
			label += theme.Dim.Render("  " + o.desc)
		}
		row := "  " + label
		if i == c.sel {
			row = band(label, w)
		}
		lines = append(lines, c.env.mark(fmt.Sprintf("ov:opt:%d", i), fit(row, w)))
	}
	return lines
}

func (c *choice) Size(bw, bh int) (int, int) {
	w := min(68, bw-8)
	return w, min(len(c.lines(w)), bh-2)
}

func (c *choice) View(w, h int) string { return block(c.lines(w), w, h) }

func (c *choice) Hint() string { return keyHint("enter", "choose", "1-9", "pick", "esc", "cancel") }
