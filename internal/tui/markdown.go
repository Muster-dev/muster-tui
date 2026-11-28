package tui

import (
	"regexp"
	"strings"

	"github.com/Muster-dev/muster-tui/internal/theme"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

// A small markdown renderer for assistant answers. It covers what the
// assistant writes (headings, paragraphs, bold/italic, inline code, links,
// bullet and numbered lists, block quotes, fenced code, tables, rules) and
// copes with half-streamed input: an unclosed fence is drawn as code, an
// unclosed ** as plain text. glamour would pull in goldmark and chroma (a few
// MB of lexers) and brings its own margins and palette; this one lays out
// word by word so styles never break across wrapped lines and uses the app's
// theme and surfaces.

var (
	mdOrdered  = regexp.MustCompile(`^(\d{1,3})[.)]\s+(.*)$`)
	mdBullet   = regexp.MustCompile(`^[-*+]\s+(.*)$`)
	mdHeading  = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	mdRuleRe   = regexp.MustCompile(`^(\*\s*){3,}$|^(-\s*){3,}$|^(_\s*){3,}$`)
	mdTableSep = regexp.MustCompile(`^\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$`)
)

// renderMarkdown lays src out in w cells. base styles plain text.
func renderMarkdown(src string, w int, base lipgloss.Style) []string {
	if w < 8 {
		w = 8
	}
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var out []string
	gap := func() {
		if len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, "")
		}
	}
	var para []string
	flush := func() {
		if len(para) == 0 {
			return
		}
		gap()
		out = append(out, layoutInline(strings.Join(para, " "), w, "", "", base)...)
		para = nil
	}
	for i := 0; i < len(lines); i++ {
		raw := lines[i]
		t := strings.TrimSpace(raw)
		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))
		switch {
		case t == "":
			flush()
		case strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~"):
			flush()
			fence := t[:3]
			var code []string
			for i++; i < len(lines); i++ {
				if strings.HasPrefix(strings.TrimSpace(lines[i]), fence) {
					break
				}
				code = append(code, strings.ReplaceAll(lines[i], "\t", "    "))
			}
			gap()
			out = append(out, codeBlock(code, w)...)
		case mdHeading.MatchString(t):
			flush()
			m := mdHeading.FindStringSubmatch(t)
			st := theme.Title
			if len(m[1]) == 1 {
				st = theme.Brand
			}
			gap()
			out = append(out, layoutInline(m[2], w, "", "", st)...)
		case mdRuleRe.MatchString(t):
			flush()
			gap()
			out = append(out, theme.Rule.Render(strings.Repeat("─", min(w, 40))))
		case strings.HasPrefix(t, ">"):
			flush()
			var q []string
			for ; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), ">"); i++ {
				q = append(q, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), ">")))
			}
			i--
			gap()
			bar := theme.Rule.Render("▎") + " "
			for _, l := range layoutInline(strings.Join(q, " "), w-2, "", "", theme.Dim.Italic(true)) {
				out = append(out, bar+l)
			}
		case strings.HasPrefix(t, "|") && i+1 < len(lines) && mdTableSep.MatchString(strings.TrimSpace(lines[i+1])):
			flush()
			var rows [][]string
			for ; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|"); i++ {
				if mdTableSep.MatchString(strings.TrimSpace(lines[i])) {
					continue
				}
				rows = append(rows, tableCells(lines[i]))
			}
			i--
			gap()
			out = append(out, table(rows, w, base)...)
		case mdBullet.MatchString(t) || mdOrdered.MatchString(t):
			flush()
			if len(out) > 0 && out[len(out)-1] != "" && !isListLine(lines, i-1) {
				out = append(out, "")
			}
			level := min(indent/2, 3)
			var marker, body string
			if m := mdOrdered.FindStringSubmatch(t); m != nil {
				marker, body = m[1]+".", m[2]
			} else {
				marker, body = []string{"•", "◦", "▪", "▫"}[level], mdBullet.FindStringSubmatch(t)[1]
			}
			// Lazy continuation lines belong to the item.
			for i+1 < len(lines) {
				n := lines[i+1]
				nt := strings.TrimSpace(n)
				if nt == "" || mdBullet.MatchString(nt) || mdOrdered.MatchString(nt) || strings.HasPrefix(nt, "```") || strings.HasPrefix(nt, "#") || strings.HasPrefix(nt, ">") || strings.HasPrefix(nt, "|") {
					break
				}
				body += " " + nt
				i++
			}
			lead := strings.Repeat("  ", level)
			first := lead + theme.AccentFg.Render(marker) + " "
			rest := lead + strings.Repeat(" ", runewidth.StringWidth(marker)+1)
			out = append(out, layoutInline(body, w, first, rest, base)...)
		default:
			para = append(para, t)
		}
	}
	flush()
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

func isListLine(lines []string, i int) bool {
	if i < 0 || i >= len(lines) {
		return false
	}
	t := strings.TrimSpace(lines[i])
	return t != "" && !strings.HasPrefix(t, "#")
}

// codeBlock draws code on a raised panel, hard-wrapped.
func codeBlock(code []string, w int) []string {
	for len(code) > 0 && strings.TrimSpace(code[len(code)-1]) == "" {
		code = code[:len(code)-1]
	}
	if len(code) == 0 {
		code = []string{""}
	}
	inner := max(w-4, 4)
	var ls []string
	for _, l := range code {
		for _, p := range strings.Split(ansi.Hardwrap(l, inner, false), "\n") {
			ls = append(ls, theme.Base.Render(p))
		}
	}
	padY := 1
	if theme.Plain() {
		padY = 0 // no fill to see: the gap around the block is enough
	}
	return panelOn(ls, w, 2, padY, theme.Surface)
}

func tableCells(l string) []string {
	l = strings.TrimSpace(l)
	l = strings.TrimPrefix(l, "|")
	l = strings.TrimSuffix(l, "|")
	cells := strings.Split(l, "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells
}

// table aligns columns when they fit; otherwise each row is one wrapped line.
func table(rows [][]string, w int, base lipgloss.Style) []string {
	if len(rows) == 0 {
		return nil
	}
	cols := 0
	for _, r := range rows {
		cols = max(cols, len(r))
	}
	widths := make([]int, cols)
	for _, r := range rows {
		for c, cell := range r {
			widths[c] = max(widths[c], width(plainInline(cell)))
		}
	}
	total := 0
	for _, cw := range widths {
		total += cw + 3
	}
	var out []string
	if total-3 > w {
		for ri, r := range rows {
			st := base
			if ri == 0 {
				st = theme.Title
			}
			out = append(out, layoutInline(strings.Join(r, " · "), w, "", "  ", st)...)
		}
		return out
	}
	for ri, r := range rows {
		var b strings.Builder
		for c := 0; c < cols; c++ {
			cell := ""
			if c < len(r) {
				cell = r[c]
			}
			st := base
			if ri == 0 {
				st = theme.Title
			}
			txt := strings.Join(layoutInline(cell, 1<<20, "", "", st), "")
			if c < cols-1 {
				txt = fit(txt, widths[c]) + theme.Rule.Render(" │ ")
			}
			b.WriteString(txt)
		}
		out = append(out, b.String())
		if ri == 0 {
			var sep []string
			for _, cw := range widths {
				sep = append(sep, strings.Repeat("─", cw))
			}
			out = append(out, theme.Rule.Render(strings.Join(sep, "─┼─")))
		}
	}
	return out
}

// mdSeg is a run of text in one style.
type mdSeg struct {
	text string
	st   lipgloss.Style
}

// inlineSegs parses **bold**, __bold__, *italic*, _italic_, `code` and
// [text](url). Unclosed markers stay literal (half-streamed text).
func inlineSegs(s string, base lipgloss.Style) []mdSeg {
	var segs []mdSeg
	var cur strings.Builder
	emit := func(t string, st lipgloss.Style) {
		if t != "" {
			segs = append(segs, mdSeg{t, st})
		}
	}
	flushCur := func() {
		emit(cur.String(), base)
		cur.Reset()
	}
	bold := base.Bold(true)
	if base.GetForeground() == nil {
		bold = theme.Title
	}
	for i := 0; i < len(s); {
		rest := s[i:]
		switch {
		case strings.HasPrefix(rest, "`"):
			if j := strings.IndexByte(rest[1:], '`'); j >= 0 {
				flushCur()
				emit(rest[1:1+j], theme.Code)
				i += j + 2
				continue
			}
		case strings.HasPrefix(rest, "**") || strings.HasPrefix(rest, "__"):
			m := rest[:2]
			if j := strings.Index(rest[2:], m); j > 0 {
				flushCur()
				for _, sg := range inlineSegs(rest[2:2+j], bold) {
					segs = append(segs, sg)
				}
				i += j + 4
				continue
			}
		case (rest[0] == '*' || rest[0] == '_') && len(rest) > 1 && rest[1] != ' ' && (i == 0 || s[i-1] == ' ' || s[i-1] == '('):
			if j := strings.IndexByte(rest[1:], rest[0]); j > 0 && rest[j] != ' ' {
				flushCur()
				for _, sg := range inlineSegs(rest[1:1+j], base.Italic(true)) {
					segs = append(segs, sg)
				}
				i += j + 2
				continue
			}
		case rest[0] == '[':
			if j := strings.Index(rest, "]("); j > 0 {
				if k := strings.IndexByte(rest[j+2:], ')'); k >= 0 {
					text, url := rest[1:j], rest[j+2:j+2+k]
					flushCur()
					emit(text, theme.AccentFg.Underline(true))
					if url != text && !strings.HasPrefix(url, "#") {
						emit(" ("+url+")", theme.Dim)
					}
					i += j + 3 + k
					continue
				}
			}
		}
		cur.WriteByte(s[i])
		i++
	}
	flushCur()
	return segs
}

// plainInline is the visible text of inline markdown.
func plainInline(s string) string {
	var b strings.Builder
	for _, sg := range inlineSegs(s, lipgloss.NewStyle()) {
		b.WriteString(sg.text)
	}
	return b.String()
}

type mdPiece struct {
	text string
	st   lipgloss.Style
}

// layoutInline word-wraps inline markdown in w cells. first prefixes the
// first line, rest the others (both count toward w). Each word is styled on
// its own, so a bold phrase stays bold on both sides of a wrap.
func layoutInline(s string, w int, first, rest string, base lipgloss.Style) []string {
	var words [][]mdPiece
	var word []mdPiece
	endWord := func() {
		if len(word) > 0 {
			words = append(words, word)
			word = nil
		}
	}
	for _, sg := range inlineSegs(s, base) {
		start := 0
		for i, r := range sg.text {
			if r == ' ' || r == '\t' || r == '\n' {
				if i > start {
					word = append(word, mdPiece{sg.text[start:i], sg.st})
				}
				endWord()
				start = i + 1
			}
		}
		if start < len(sg.text) {
			word = append(word, mdPiece{sg.text[start:], sg.st})
		}
	}
	endWord()

	render := func(ps []mdPiece) string {
		var b strings.Builder
		for _, p := range ps {
			b.WriteString(p.st.Render(p.text))
		}
		return b.String()
	}
	wordW := func(ps []mdPiece) int {
		n := 0
		for _, p := range ps {
			n += runewidth.StringWidth(p.text)
		}
		return n
	}

	var out []string
	line, lw := first, width(first)
	empty := true
	newLine := func() {
		out = append(out, line)
		line, lw, empty = rest, width(rest), true
	}
	for _, wd := range words {
		ww := wordW(wd)
		if !empty && lw+1+ww > w {
			newLine()
		}
		if ww > w-lw {
			// A word longer than the line (a URL, a path): break it.
			for _, p := range wd {
				for _, r := range p.text {
					rw := runewidth.RuneWidth(r)
					if lw+rw > w && !empty {
						newLine()
					}
					line += p.st.Render(string(r))
					lw += rw
					empty = false
				}
			}
			continue
		}
		if !empty {
			line += " "
			lw++
		}
		line += render(wd)
		lw += ww
		empty = false
	}
	if !empty || len(out) == 0 {
		out = append(out, line)
	}
	return out
}
