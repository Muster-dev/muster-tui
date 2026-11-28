package tui

import (
	"strings"
	"testing"

	"github.com/Muster-dev/muster-tui/internal/theme"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func md(src string, w int) string {
	return plain(strings.Join(renderMarkdown(src, w, theme.Base), "\n"))
}

func TestMarkdownBlocks(t *testing.T) {
	src := "# Title\nSome **bold** text and `code` with a [link](https://x.test).\n\n1. first\n2. second item that wraps onto the next line nicely\n   - nested\n\n> quoted\n\n| svc | status |\n|---|---|\n| api | healthy |\n\n---\n```sh\nmuster restart web\n```"
	got := md(src, 40)
	for _, want := range []string{
		"Title\n\nSome bold text and code with a link\n(https://x.test).",
		"1. first\n2. second item that wraps onto the next\n   line nicely\n  ◦ nested",
		"▎ quoted",
		"svc │ status\n────┼────────\napi │ healthy",
		"────",
		"  muster restart web",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "**") || strings.Contains(got, "```") {
		t.Fatalf("markers leaked:\n%s", got)
	}
}

func TestMarkdownHalfStreamed(t *testing.T) {
	// An unclosed fence is code; an unclosed ** stays literal.
	got := md("Run this:\n```\nmuster deploy api\nmuster status", 40)
	if !strings.Contains(got, "  muster deploy api\n  muster status") {
		t.Fatalf("unclosed fence:\n%s", got)
	}
	if got := md("The **api dep", 40); got != "The **api dep\n" {
		t.Fatalf("unclosed bold: %q", got)
	}
}

func TestMarkdownStyleSurvivesWrap(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prev)
	lines := renderMarkdown("aaaa **bold words that wrap across lines** end", 14, theme.Base)
	if len(lines) < 3 {
		t.Fatalf("expected a wrap: %q", lines)
	}
	for _, l := range lines[1:] {
		if strings.Contains(ansi.Strip(l), "wrap") && !strings.Contains(l, "\x1b[1") {
			t.Fatalf("bold lost after the wrap: %q", l)
		}
	}
	for _, l := range lines {
		if width(l) > 14 {
			t.Fatalf("too wide: %q", ansi.Strip(l))
		}
	}
}

func TestMarkdownLongWordBreaks(t *testing.T) {
	for _, l := range renderMarkdown("see https://example.test/a/very/long/path/that/does/not/fit", 20, theme.Base) {
		if width(l) > 20 {
			t.Fatalf("too wide: %q", ansi.Strip(l))
		}
	}
}
