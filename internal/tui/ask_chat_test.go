package tui

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Muster-dev/muster-tui/internal/engine"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"
)

// loadAskFixture reads a recorded `muster ask --json` stream.
func loadAskFixture(t *testing.T, name string) []engine.AskEvent {
	t.Helper()
	f, err := os.Open("testdata/ask/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var evs []engine.AskEvent
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) != "" {
			evs = append(evs, engine.ParseAskLine(sc.Text(), false))
		}
	}
	return evs
}

// askModel opens an assistant screen about byricky with consent given and
// no session started (nothing runs `muster ask`).
func askModel(t *testing.T, w, h int) (Model, *askScreen) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	m := signedIn(New(deps07(t, "")))
	a := newAskServer(m.env, "byricky", "")
	a.consent, a.phase = true, askInput
	m = feed(m, tea.WindowSizeMsg{Width: w, Height: h}, navMsg{a})
	return m, a
}

// replay starts a turn for q and feeds the events, as the stream would.
func (s *askScreen) replay(q string, evs []engine.AskEvent) {
	if q != "" {
		s.phase = askRunning
		s.addUser(q)
	}
	for _, ev := range evs {
		s.onEvent(ev)
	}
}

// midStream cuts a stream partway through the answer text.
func midStream(evs []engine.AskEvent) []engine.AskEvent {
	n := 0
	for i, ev := range evs {
		if ev.Type == "text" {
			if n++; n == 30 {
				return evs[:i]
			}
		}
	}
	return evs
}

func words(n int) []engine.AskEvent {
	src := strings.Fields("services based on the most recent failures . I 'll check the status of every service first and then read the logs of whichever one is failing to see what changed after the last deploy went out this morning")
	var evs []engine.AskEvent
	for i := 0; i < n; i++ {
		w := src[i%len(src)]
		if i > 0 && w != "." && !strings.HasPrefix(w, "'") {
			w = " " + w
		}
		evs = append(evs, engine.AskEvent{Type: "thinking_summary", Delta: w})
	}
	return evs
}

func TestAskThinkingDeltasMergeIntoOneNote(t *testing.T) {
	_, a := askModel(t, 80, 24)
	a.replay("is web ok?", words(40))
	var notes []askItem
	for _, it := range a.items {
		if it.kind == "think" {
			notes = append(notes, it)
		}
	}
	if len(notes) != 1 {
		t.Fatalf("40 deltas made %d notes, want 1", len(notes))
	}
	if !strings.HasPrefix(notes[0].text, "services based on the most recent failures. I'll check") {
		t.Fatalf("note text: %q", notes[0].text)
	}
	// Collapsed: one line. Expanded: wrapped to the column, never a word a line.
	if got := a.thoughts(notes, 76); len(got) != 1 {
		t.Fatalf("collapsed thoughts: %d lines", len(got))
	}
	a.showThoughts = true
	lines := a.thoughts(notes, 76)
	if len(lines) < 2 || len(lines) > 4 {
		t.Fatalf("expanded note should wrap to a few lines, got %d:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	for i, l := range lines {
		if width(l) > 76 {
			t.Fatalf("line wider than the column (%d): %q", width(l), ansi.Strip(l))
		}
		if i < len(lines)-1 && len(strings.Fields(ansi.Strip(l))) < 3 {
			t.Fatalf("a near-empty wrapped line: %q", ansi.Strip(l))
		}
	}
}

func TestAskThinkingCondensedNotesStaySeparate(t *testing.T) {
	_, a := askModel(t, 80, 24)
	a.replay("q", []engine.AskEvent{
		{Type: "thinking_summary", Delta: "Checking service health"},
		{Type: "thinking_summary", Delta: "Reading recent web logs"},
		{Type: "thinking_summary", Delta: "**Comparing deploys**"},
		{Type: "text", Delta: "Done."},
		{Type: "thinking_summary", Delta: "after"}, // another event came between: new note
	})
	var got []string
	for _, it := range a.items {
		if it.kind == "think" {
			got = append(got, it.text)
		}
	}
	want := []string{"Checking service health", "Reading recent web logs", "**Comparing deploys**", "after"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("notes = %q", got)
	}
	if newThought("I'm looking at the", " services") || newThought("failures", ".") || newThought("failures.", " I") || newThought("I", "'ll") {
		t.Fatal("token deltas must continue the note")
	}
}

func TestAskTextDeltasStreamIntoOneAnswer(t *testing.T) {
	_, a := askModel(t, 80, 24)
	var evs []engine.AskEvent
	for _, w := range strings.Fields("The api deploy failed because the database password in .env is wrong; fix DB_PASSWORD and redeploy, then check the health endpoint again.") {
		evs = append(evs, engine.AskEvent{Type: "text", Delta: w + " "})
	}
	a.replay("why?", evs)
	n := 0
	for _, it := range a.items {
		if it.kind == "text" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("text deltas made %d answers", n)
	}
	lines := a.transcript(76)
	text := 0
	for _, l := range lines {
		if strings.Contains(ansi.Strip(l), "redeploy") || strings.Contains(ansi.Strip(l), "The api") {
			text++
		}
		if width(l) > 76 {
			t.Fatalf("too wide: %q", ansi.Strip(l))
		}
	}
	if text == 0 || len(lines) > 9 {
		t.Fatalf("answer not wrapped to the column:\n%s", plain(strings.Join(lines, "\n")))
	}
}

func TestAskToolRowsAndExpand(t *testing.T) {
	_, a := askModel(t, 80, 24)
	a.replay("is web ok?", loadAskFixture(t, "byricky-1.ndjson"))
	got := plain(strings.Join(a.transcript(76), "\n"))
	for _, want := range []string{"✓ Checked byricky status ▸", "✓ Read web logs · 40 lines ▸", "◇ Reading recent web logs", "What's wrong", "• api: healthy", "muster restart web", "Run this on byricky?", "$ muster restart web", "on server byricky", "Approve", "Decline"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if a.phase != askApproval || a.pending == nil || a.pending.id != "tu_3" {
		t.Fatalf("phase=%v pending=%v", a.phase, a.pending)
	}
	// Click the logs row: its output opens in a panel.
	idx := -1
	for i, it := range a.items {
		if it.tool != nil && it.tool.name == "muster_logs" {
			idx = i
		}
	}
	a.Click(fmt.Sprintf("ask:tool:%d", idx), false)
	got = plain(strings.Join(a.transcript(76), "\n"))
	if !strings.Contains(got, "▾") || !strings.Contains(got, "GET /api/orders 502 upstream") || !strings.Contains(got, "more lines · ctrl+o hides") {
		t.Fatalf("expanded output:\n%s", got)
	}
	// Approve by click: the card turns into a running row.
	a.Click("ask:approve", false)
	a.replay("", loadAskFixture(t, "byricky-2.ndjson"))
	got = plain(strings.Join(a.transcript(76), "\n"))
	if !strings.Contains(got, "✓ Restarted web · approved") || strings.Contains(got, "Run this on") || a.phase != askWaiting {
		t.Fatalf("after approval (phase %v):\n%s", a.phase, got)
	}
}

func TestAskDeclineAndFailedTool(t *testing.T) {
	_, a := askModel(t, 80, 24)
	a.replay("roll back", []engine.AskEvent{
		{Type: "tool_running", ToolUseID: "t1", Name: "muster_logs", Kind: "read", Input: []byte(`{"service":"api"}`)},
		{Type: "tool_result", ToolUseID: "t1", Name: "muster_logs", IsError: true, Content: "no log source for api\nmore"},
		{Type: "approval_needed", ToolUseID: "t2", Name: "muster_rollback", Summary: "Roll back api", Input: []byte(`{"service":"api"}`)},
	})
	_, _, _ = a.HandleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	got := plain(strings.Join(a.transcript(76), "\n"))
	if !strings.Contains(got, "✕ Read api logs · no log source for api") || !strings.Contains(got, "– Declined · Roll back api") {
		t.Fatalf("transcript:\n%s", got)
	}
}

func TestAskQueuedFollowUp(t *testing.T) {
	_, a := askModel(t, 80, 24)
	a.replay("first", []engine.AskEvent{{Type: "text", Delta: "Working on it"}})
	for _, k := range keys("and redis?") {
		a.HandleKey(k.(tea.KeyMsg))
	}
	a.HandleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if len(a.queue) != 1 || !a.items[len(a.items)-1].queued {
		t.Fatalf("queue=%v", a.queue)
	}
	if !strings.Contains(plain(strings.Join(a.transcript(76), "\n")), "queued — sent when this answer finishes") {
		t.Fatal("queued message not marked")
	}
	a.onEvent(engine.AskEvent{Type: "awaiting_input"})
	if len(a.queue) != 0 || a.items[len(a.items)-1].queued || a.phase != askRunning {
		t.Fatalf("queued follow-up not sent: phase=%v queue=%v", a.phase, a.queue)
	}
}

func TestAskScrollHoldsPlace(t *testing.T) {
	m, a := askModel(t, 80, 24)
	a.replay("is web ok?", loadAskFixture(t, "byricky-1.ndjson"))
	_ = m.View()
	a.HandleKey(tea.KeyMsg{Type: tea.KeyPgUp})
	before := a.scroll
	if before == 0 {
		t.Fatal("pgup didn't scroll")
	}
	noIndicator := func(v string) string {
		var keep []string
		for _, l := range strings.Split(v, "\n") {
			if !strings.Contains(l, "more · pgdn") {
				keep = append(keep, l)
			}
		}
		return strings.Join(keep, "\n")
	}
	v1 := noIndicator(plain(m.View()))
	a.onEvent(engine.AskEvent{Type: "text", Delta: "\n\nMore text streaming in at the bottom."})
	v2 := noIndicator(plain(m.View()))
	if v1 != v2 {
		t.Fatalf("view moved while scrolled up:\n%s\n---\n%s", v1, v2)
	}
	a.Wheel(1)
	a.Wheel(1)
	a.HandleKey(tea.KeyMsg{Type: tea.KeyPgDown})
	a.HandleKey(tea.KeyMsg{Type: tea.KeyPgDown})
	a.HandleKey(tea.KeyMsg{Type: tea.KeyPgDown})
	if a.scroll != 0 {
		t.Fatalf("scroll=%d after paging down", a.scroll)
	}
}

func TestAskSuggestionsKeyboard(t *testing.T) {
	_, a := askModel(t, 80, 24)
	a.HandleKey(tea.KeyMsg{Type: tea.KeyDown})
	a.HandleKey(tea.KeyMsg{Type: tea.KeyDown})
	if a.sugg != 1 {
		t.Fatalf("sugg=%d", a.sugg)
	}
	a.HandleKey(tea.KeyMsg{Type: tea.KeyUp})
	a.HandleKey(tea.KeyMsg{Type: tea.KeyUp})
	if a.sugg != 2 {
		t.Fatalf("up should wrap: sugg=%d", a.sugg)
	}
}

func TestAskToggleThoughtsKey(t *testing.T) {
	_, a := askModel(t, 80, 24)
	a.replay("q", loadAskFixture(t, "byricky-1.ndjson"))
	collapsed := plain(strings.Join(a.transcript(76), "\n"))
	if !strings.Contains(collapsed, "◇ Checking service health") || strings.Contains(collapsed, "I'm looking at") {
		t.Fatalf("collapsed:\n%s", collapsed)
	}
	a.HandleKey(tea.KeyMsg{Type: tea.KeyCtrlT})
	open := plain(strings.Join(a.transcript(76), "\n"))
	if !strings.Contains(open, "I'm looking at the services based on the most recent failures. I'll") {
		t.Fatalf("expanded:\n%s", open)
	}
}

// Golden frames of the whole app at 80×24 and 160×45.
func TestAskChatGolden(t *testing.T) {
	type step func(a *askScreen)
	cases := []struct {
		name string
		do   step
	}{
		{"empty", func(a *askScreen) {}},
		{"streamed", func(a *askScreen) {
			a.replay("is web ok?", loadAskFixture(t, "byricky-1.ndjson"))
			a.decide(true)
			a.replay("", loadAskFixture(t, "byricky-2.ndjson"))
		}},
		{"approval", func(a *askScreen) {
			a.replay("is web ok?", loadAskFixture(t, "byricky-1.ndjson"))
		}},
		{"tool-expanded", func(a *askScreen) {
			a.replay("is web ok?", midStream(loadAskFixture(t, "byricky-1.ndjson")))
			for _, it := range a.items {
				if it.tool != nil && it.tool.name == "muster_status" {
					it.tool.expanded = true
				}
			}
		}},
		{"thinking-open", func(a *askScreen) {
			a.replay("is web ok?", midStream(loadAskFixture(t, "byricky-1.ndjson")))
			a.showThoughts = true
		}},
	}
	for _, c := range cases {
		for _, sz := range []struct{ w, h int }{{80, 24}, {160, 45}} {
			t.Run(fmt.Sprintf("%s-%dx%d", c.name, sz.w, sz.h), func(t *testing.T) {
				m, a := askModel(t, sz.w, sz.h)
				c.do(a)
				v := m.View()
				for i, l := range strings.Split(v, "\n") {
					if width(l) != sz.w {
						t.Fatalf("line %d is %d wide, want %d: %q", i, width(l), sz.w, ansi.Strip(l))
					}
				}
				golden.RequireEqual(t, []byte(plain(v)))
			})
		}
	}
}

func TestChatInputWrapAndNewline(t *testing.T) {
	var c chatInput
	for _, k := range keys("first line") {
		c.Update(k.(tea.KeyMsg))
	}
	c.Update(tea.KeyMsg{Type: tea.KeyEnter, Alt: true})
	for _, k := range keys("second line that is long enough to wrap around") {
		c.Update(k.(tea.KeyMsg))
	}
	if c.Value() != "first line\nsecond line that is long enough to wrap around" {
		t.Fatalf("value %q", c.Value())
	}
	rows := c.View(20, 0, true)
	if len(rows) < 4 {
		t.Fatalf("rows %q", rows)
	}
	for _, r := range rows {
		if width(r) > 20 {
			t.Fatalf("row too wide: %q", ansi.Strip(r))
		}
	}
	if !c.Multiline() || !c.Update(tea.KeyMsg{Type: tea.KeyUp}) {
		t.Fatal("up should move within a multi-line input")
	}
	if got := c.View(20, 2, true); len(got) != 2 {
		t.Fatalf("maxRows: %d", len(got))
	}
	c.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a\nb"), Paste: true})
	if !strings.Contains(c.Value(), "a\nb") {
		t.Fatalf("paste lost its newline: %q", c.Value())
	}
}

func TestAskExpandKeepsRowInPlace(t *testing.T) {
	for _, sz := range []struct{ w, h int }{{80, 24}, {160, 45}} {
		m, a := askModel(t, sz.w, sz.h)
		a.replay("is web ok?", loadAskFixture(t, "byricky-1.ndjson"))
		a.decide(true)
		a.replay("", loadAskFixture(t, "byricky-2.ndjson"))
		_ = m.View()
		for i := 0; i < 4; i++ {
			a.HandleKey(tea.KeyMsg{Type: tea.KeyPgUp})
			_ = m.View()
		}
		a.HandleKey(tea.KeyMsg{Type: tea.KeyCtrlT})
		_ = m.View()
		a.HandleKey(tea.KeyMsg{Type: tea.KeyCtrlT})
		row := func(v string) int {
			for i, l := range strings.Split(plain(v), "\n") {
				if strings.Contains(l, "Read web logs") {
					return i
				}
			}
			return -1
		}
		before := row(m.View())
		for i, it := range a.items {
			if it.tool != nil && it.tool.name == "muster_logs" {
				a.Click(fmt.Sprintf("ask:tool:%d", i), false)
			}
		}
		v := m.View()
		if after := row(v); after != before || before < 0 {
			t.Fatalf("%dx%d: row moved from %d to %d:\n%s", sz.w, sz.h, before, after, plain(v))
		}
	}
}
