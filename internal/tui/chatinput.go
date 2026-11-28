package tui

import (
	"strings"
	"unicode"

	"github.com/Muster-dev/muster-tui/internal/theme"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
)

// chatInput is a small multi-line editor for the assistant's composer: it
// wraps to its width, alt+enter / ctrl+j insert a newline, and a paste
// keeps its line breaks. Enter is left to the screen (send).
type chatInput struct {
	value       []rune
	pos         int
	Placeholder string
	width       int // last laid-out width, for up/down
}

func (c *chatInput) Value() string { return string(c.value) }
func (c *chatInput) SetValue(s string) {
	c.value = []rune(s)
	c.pos = len(c.value)
}

func (c *chatInput) insert(rs []rune) {
	var clean []rune
	for _, r := range rs {
		switch {
		case r == '\r':
			r = '\n'
		case r == '\t':
			r = ' '
		}
		if r == '\n' || unicode.IsPrint(r) {
			clean = append(clean, r)
		}
	}
	if len(c.value)+len(clean) > 4000 {
		clean = clean[:max(4000-len(c.value), 0)]
	}
	c.value = append(c.value[:c.pos], append(clean, c.value[c.pos:]...)...)
	c.pos += len(clean)
}

func (c *chatInput) wordLeft() int {
	i := c.pos
	for i > 0 && unicode.IsSpace(c.value[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(c.value[i-1]) {
		i--
	}
	return i
}

func (c *chatInput) wordRight() int {
	i := c.pos
	for i < len(c.value) && unicode.IsSpace(c.value[i]) {
		i++
	}
	for i < len(c.value) && !unicode.IsSpace(c.value[i]) {
		i++
	}
	return i
}

// Multiline reports whether the text takes more than one row.
func (c *chatInput) Multiline() bool {
	rows, _, _ := c.layout(max(c.width, 1))
	return len(rows) > 1
}

// Update applies an editing key; handled=false for keys it doesn't use
// (up on the first row, enter, …).
func (c *chatInput) Update(k tea.KeyMsg) bool {
	switch k.String() {
	case "alt+enter", "ctrl+j", "shift+enter":
		c.insert([]rune{'\n'})
	case "left", "ctrl+b":
		c.pos = max(c.pos-1, 0)
	case "right", "ctrl+f":
		c.pos = min(c.pos+1, len(c.value))
	case "home", "ctrl+a":
		for c.pos > 0 && c.value[c.pos-1] != '\n' {
			c.pos--
		}
	case "end", "ctrl+e":
		for c.pos < len(c.value) && c.value[c.pos] != '\n' {
			c.pos++
		}
	case "alt+left", "alt+b", "ctrl+left":
		c.pos = c.wordLeft()
	case "alt+right", "alt+f", "ctrl+right":
		c.pos = c.wordRight()
	case "backspace", "ctrl+h":
		if c.pos > 0 {
			c.value = append(c.value[:c.pos-1], c.value[c.pos:]...)
			c.pos--
		}
	case "delete", "ctrl+d":
		if c.pos < len(c.value) {
			c.value = append(c.value[:c.pos], c.value[c.pos+1:]...)
		}
	case "ctrl+w", "alt+backspace":
		i := c.wordLeft()
		c.value = append(c.value[:i], c.value[c.pos:]...)
		c.pos = i
	case "ctrl+u":
		c.value = c.value[c.pos:]
		c.pos = 0
	case "up", "down":
		return c.vertical(k.String() == "up")
	default:
		switch k.Type {
		case tea.KeyRunes:
			c.insert(k.Runes)
		case tea.KeySpace:
			c.insert([]rune{' '})
		default:
			return false
		}
	}
	return true
}

// vertical moves the cursor a row up or down; false at the edge.
func (c *chatInput) vertical(up bool) bool {
	rows, cr, cc := c.layout(max(c.width, 1))
	target := cr + 1
	if up {
		target = cr - 1
	}
	if target < 0 || target >= len(rows) {
		return false
	}
	r := rows[target]
	col, p := 0, r.start
	for p < r.end && col+runewidth.RuneWidth(c.value[p]) <= cc {
		col += runewidth.RuneWidth(c.value[p])
		p++
	}
	c.pos = p
	return true
}

type inputRow struct{ start, end int }

// layout splits the text into rows of at most w cells (words wrap when
// they can) and finds the cursor's row and column.
func (c *chatInput) layout(w int) (rows []inputRow, curRow, curCol int) {
	start, col, lastSpace := 0, 0, -1
	for i := 0; i <= len(c.value); i++ {
		if i == len(c.value) {
			rows = append(rows, inputRow{start, i})
			break
		}
		r := c.value[i]
		if r == '\n' {
			rows = append(rows, inputRow{start, i})
			start, col, lastSpace = i+1, 0, -1
			continue
		}
		rw := runewidth.RuneWidth(r)
		if col+rw > w-1 && col > 0 { // keep a cell for the cursor
			brk := i
			if lastSpace > start {
				brk = lastSpace + 1
			}
			rows = append(rows, inputRow{start, brk})
			start, lastSpace = brk, -1
			col = runewidth.StringWidth(string(c.value[start:i]))
		}
		if r == ' ' {
			lastSpace = i
		}
		col += rw
	}
	for ri, rr := range rows {
		last := ri == len(rows)-1
		if c.pos >= rr.start && (c.pos < rr.end || (c.pos == rr.end && (last || c.value[rr.end] == '\n'))) {
			return rows, ri, runewidth.StringWidth(string(c.value[rr.start:c.pos]))
		}
	}
	return rows, len(rows) - 1, 0
}

// View lays the text out in w cells, at most maxRows rows (scrolled to
// the cursor). The cursor is a reversed cell, or ▏ without colour.
func (c *chatInput) View(w, maxRows int, focused bool) []string {
	c.width = w
	cursor := func(ch string) string {
		if theme.Plain() {
			return "▏" + ch
		}
		return theme.Highlight.Render(ch)
	}
	if len(c.value) == 0 {
		cur := ""
		if focused {
			cur = cursor(" ")
			if theme.Plain() {
				cur = "▏"
			}
		}
		return []string{cur + theme.Dim.Render(trunc(c.Placeholder, max(w-1, 1)))}
	}
	rows, cr, _ := c.layout(w)
	var out []string
	for ri, rr := range rows {
		seg := c.value[rr.start:rr.end]
		if !focused || ri != cr {
			out = append(out, theme.Base.Render(strings.TrimRight(string(seg), " ")))
			continue
		}
		p := c.pos - rr.start
		ch := " "
		after := ""
		if p < len(seg) {
			ch, after = string(seg[p]), string(seg[p+1:])
		}
		out = append(out, theme.Base.Render(string(seg[:p]))+cursor(ch)+theme.Base.Render(after))
	}
	if maxRows > 0 && len(out) > maxRows {
		first := clamp(cr-maxRows+1, 0, len(out)-maxRows)
		out = out[first : first+maxRows]
	}
	return out
}
