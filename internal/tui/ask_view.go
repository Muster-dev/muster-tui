package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/Muster-dev/muster-tui/internal/theme"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// askIndent lines assistant text, tools and notes up with the text inside
// a user message (bar + two cells of padding).
const askIndent = 3

// askOutputMax is how many lines of a tool's output an expanded row shows.
const askOutputMax = 24

func (s *askScreen) View(w, h int) string {
	if s.phase == askConsent {
		return s.consentView(w, h)
	}
	bottom := s.bottomView(w, h)
	avail := max(h-len(bottom)-1, 1) // a blank row above the composer

	var body []string
	if s.phase == askInput && len(s.items) == 0 {
		body = s.emptyView(w, avail)
	} else {
		body = s.transcript(w)
		total := len(body)
		top := 1 // breathing room under the header
		room := max(avail-top, 1)
		switch {
		case s.holdTop && s.lastLen > 0:
			// Something was opened or closed by the reader: keep the top
			// line where it was so the row grows downward.
			start := max(s.lastLen-s.scroll-s.lastRoom, 0)
			s.scroll = max(total-room-start, 0)
		case s.scroll > 0:
			s.scroll += total - s.lastLen // hold the reader's place while it streams
		}
		s.holdTop = false
		s.lastLen, s.lastRoom = total, room
		s.scroll = clamp(s.scroll, 0, max(total-room, 0))
		end := total - s.scroll
		start := max(end-room, 0)
		view := append([]string{}, body[start:end]...)
		if s.scroll > 0 && len(view) > 0 {
			view[len(view)-1] = fitLeft(theme.Dim.Render(fmt.Sprintf("↓ %d more · pgdn", s.scroll)), w)
		}
		body = append(make([]string, top), view...)
	}
	for len(body) < avail {
		body = append(body, "")
	}
	out := append(body[:avail], "")
	return block(append(out, bottom...), w, h)
}

// ── transcript ──

func askCategory(kind string) string {
	switch kind {
	case "think", "tool", "notice", "error":
		return "activity"
	}
	return kind
}

func (s *askScreen) transcript(w int) []string {
	var out []string
	prev := ""
	pad := strings.Repeat(" ", askIndent)
	tw := max(w-askIndent, 10)
	for i := 0; i < len(s.items); i++ {
		it := s.items[i]
		cat := askCategory(it.kind)
		if it.tool != nil && it.tool.state == toolWaiting {
			cat = "card"
		}
		if len(out) > 0 && (cat != prev || cat == "you" || cat == "card") {
			out = append(out, "")
		}
		prev = cat
		switch it.kind {
		case "you":
			out = append(out, s.userBlock(it, w)...)
		case "text":
			for _, l := range renderMarkdown(it.text, tw, theme.Base) {
				out = append(out, pad+l)
			}
		case "think":
			j := i
			for j+1 < len(s.items) && s.items[j+1].kind == "think" {
				j++
			}
			out = append(out, s.thoughts(s.items[i:j+1], w)...)
			i = j
		case "tool":
			if it.tool.state == toolWaiting {
				out = append(out, s.approvalCard(it.tool, w)...)
				continue
			}
			out = append(out, s.toolRow(i, it.tool, w)...)
		case "notice":
			out = append(out, pad+theme.Dim.Render(trunc(it.text, tw)))
		case "error":
			for k, l := range wrap(it.text, tw-2) {
				lead := theme.Err.Render(theme.GlyphFail) + " "
				if k > 0 {
					lead = "  "
				}
				out = append(out, pad+lead+theme.Dim.Render(l))
			}
		case "divider":
			label := " " + it.text + " "
			side := max((w-width(label))/2, 2)
			out = append(out, theme.Rule.Render(strings.Repeat("─", side))+theme.Dim.Render(label)+theme.Rule.Render(strings.Repeat("─", max(w-side-width(label), 0))))
		}
	}
	return out
}

// barred draws lines on a filled panel w wide with a coloured bar on the
// left (user messages, the approval card, the composer).
func barred(lines []string, w, padY int, bar lipgloss.Style, bg lipgloss.TerminalColor) []string {
	glyph := "▌"
	if theme.Plain() {
		glyph = "│"
	}
	p := panelOn(lines, max(w-1, 2), 2, padY, bg)
	for i := range p {
		p[i] = bar.Render(glyph) + p[i]
	}
	return p
}

func (s *askScreen) userBlock(it askItem, w int) []string {
	var lines []string
	for _, l := range wrap(it.text, max(w-1-4, 10)) {
		lines = append(lines, theme.Base.Render(l))
	}
	if it.queued {
		lines = append(lines, theme.Dim.Render("queued — sent when this answer finishes"))
	}
	return barred(lines, w, 1, theme.AccentFg, theme.Surface)
}

// thoughtHeadline is a note's first line without markdown.
func thoughtHeadline(note string) string {
	for _, l := range strings.Split(note, "\n") {
		if t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#")); t != "" {
			return strings.Join(strings.Fields(plainInline(t)), " ")
		}
	}
	return ""
}

// thoughts renders a run of thinking notes: one dim line (the latest
// note's headline) unless ctrl+t shows them all.
func (s *askScreen) thoughts(notes []askItem, w int) []string {
	pad := strings.Repeat(" ", askIndent)
	tw := max(w-askIndent, 10)
	glyph := theme.Dim.Render("◇") + " "
	if !s.showThoughts {
		head := thoughtHeadline(notes[len(notes)-1].text)
		more := ""
		if len(notes) > 1 {
			more = fmt.Sprintf(" · %d notes", len(notes))
		}
		line := glyph + theme.Thought.Render(trunc(head, max(tw-2-width(more), 4))) + theme.Rule.Render(more)
		return []string{pad + s.env.mark("ask:thoughts", line)}
	}
	var out []string
	for _, n := range notes {
		for k, l := range renderMarkdown(n.text, tw-2, theme.Thought) {
			lead := glyph
			if k > 0 {
				lead = "  "
			}
			out = append(out, pad+lead+l)
		}
	}
	return out
}

// ── tools ──

func (t *askTool) service() (svc, hook string, lines int) {
	var in struct {
		Service string          `json:"service"`
		Hook    string          `json:"hook"`
		Lines   json.RawMessage `json:"lines"`
		Tail    json.RawMessage `json:"tail"`
	}
	_ = json.Unmarshal(t.input, &in)
	n, _ := strconv.Atoi(strings.Trim(string(firstRaw(in.Lines, in.Tail)), `"`))
	return in.Service, in.Hook, n
}

func firstRaw(xs ...json.RawMessage) json.RawMessage {
	for _, x := range xs {
		if len(x) > 0 && string(x) != "null" {
			return x
		}
	}
	return nil
}

// toolLabels are a tool's present ("Checking byricky status") and past
// ("Checked byricky status") labels.
func (s *askScreen) toolLabels(t *askTool) (doing, done string) {
	svc, hook, _ := t.service()
	of := func(x string) string {
		if x == "" {
			return ""
		}
		return " " + x
	}
	target := firstNonEmpty(svc, s.server, "service")
	switch t.name {
	case "muster_status":
		return "Checking " + target + " status", "Checked " + target + " status"
	case "muster_logs":
		return "Reading" + of(svc) + " logs", "Read" + of(svc) + " logs"
	case "muster_history":
		h := "deploy history"
		if svc != "" {
			h += " for " + svc
		}
		return "Reading " + h, "Read " + h
	case "muster_doctor":
		return "Running diagnostics", "Ran diagnostics"
	case "muster_diagnose":
		return "Diagnosing the last" + of(svc) + " failure", "Diagnosed the last" + of(svc) + " failure"
	case "muster_hooks_status":
		return "Checking hook approvals", "Checked hook approvals"
	case "read_config":
		return "Reading muster.json", "Read muster.json"
	case "read_hook":
		return "Reading the" + of(svc) + of(hook) + " hook", "Read the" + of(svc) + of(hook) + " hook"
	case "muster_rollback":
		return "Rolling back" + of(svc), "Rolled back" + of(svc)
	case "muster_restart":
		return "Restarting" + of(svc), "Restarted" + of(svc)
	case "muster_deploy":
		if t.kind == "action" {
			return "Deploying" + of(svc), "Deployed" + of(svc)
		}
		return "Previewing the deploy plan", "Previewed the deploy plan"
	case "propose_hook_edit":
		return "Editing the" + of(svc) + of(hook) + " hook", "Edited the" + of(svc) + of(hook) + " hook"
	}
	label := firstNonEmpty(t.summary, "Running "+t.name)
	return label, label
}

// toolCommand is what an action runs, for the approval card.
func (s *askScreen) toolCommand(t *askTool) string {
	svc, hook, _ := t.service()
	switch t.name {
	case "muster_rollback":
		return strings.TrimSpace("muster rollback " + svc)
	case "muster_restart":
		return strings.TrimSpace("muster restart " + svc)
	case "muster_deploy":
		return strings.TrimSpace("muster deploy " + svc)
	case "propose_hook_edit":
		return "edit .muster/hooks/" + svc + "/" + hook + ".sh"
	}
	in := strings.TrimSpace(string(t.input))
	if in == "" || in == "{}" || in == "null" {
		return t.name
	}
	return t.name + " " + in
}

func firstLineOf(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func countLines(s string) int {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

func (s *askScreen) toolRow(i int, t *askTool, w int) []string {
	pad := strings.Repeat(" ", askIndent)
	tw := max(w-askIndent, 10)
	doing, done := s.toolLabels(t)
	var icon, label, detail string
	switch t.state {
	case toolQueued:
		icon, label = theme.Dim.Render(theme.GlyphPending), theme.Dim.Render(doing)
	case toolRunning:
		icon, label = theme.AccentFg.Render(s.env.Spin()), theme.Base.Render(doing+"…")
	case toolOK:
		icon, label = theme.OK.Render(theme.GlyphOK), theme.Base.Render(done)
		if t.name == "muster_logs" {
			detail = plural(countLines(t.output), "line")
		}
	case toolFailed:
		icon, label = theme.Err.Render(theme.GlyphFail), theme.Base.Render(done)
		detail = firstLineOf(strings.TrimSpace(t.output))
	case toolDeclined:
		icon, label = theme.Dim.Render(theme.GlyphSkip), theme.Dim.Render("Declined · "+firstNonEmpty(t.summary, doing))
	}
	if t.approved && (t.state == toolOK || t.state == toolRunning) {
		detail = strings.TrimPrefix(detail+" · approved", " · ")
	}
	row := icon + " " + label
	if detail != "" {
		row += theme.Dim.Render(" · " + detail)
	}
	if t.output != "" && t.state != toolDeclined {
		caret := "▸"
		if t.expanded {
			caret = "▾"
		}
		row = trunc(row, tw-2) + " " + theme.Rule.Render(caret)
	} else {
		row = trunc(row, tw)
	}
	out := []string{pad + s.env.mark("ask:tool:"+strconv.Itoa(i), row)}
	if t.expanded && t.output != "" {
		ow := max(tw-2, 10)
		var ls []string
		for _, l := range outputLines(t.output, ow-4) {
			ls = append(ls, theme.Dim.Render(l))
		}
		if len(ls) > askOutputMax {
			more := len(ls) - askOutputMax
			ls = append(ls[:askOutputMax], theme.Rule.Render(fmt.Sprintf("… %d more lines · ctrl+o hides", more)))
		}
		for _, l := range panelOn(ls, ow, 2, 1, theme.Surface) {
			out = append(out, pad+"  "+l)
		}
	}
	return out
}

// outputLines pretty-prints JSON output and hard-wraps every line.
func outputLines(s string, w int) []string {
	s = strings.TrimSpace(ansi.Strip(s))
	if strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
		var buf bytes.Buffer
		if json.Indent(&buf, []byte(s), "", "  ") == nil {
			s = buf.String()
		}
	}
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.ReplaceAll(l, "\t", "    ")
		out = append(out, strings.Split(ansi.Wrap(l, max(w, 4), " "), "\n")...)
	}
	return out
}

// askButton is a clickable choice; the focused one is filled.
func askButton(key, label string, on bool) string {
	if theme.Plain() {
		if on {
			return "[" + key + " " + label + "]"
		}
		return " " + key + " " + label + " "
	}
	if on {
		return lipgloss.NewStyle().Background(theme.Accent).Foreground(lipgloss.Color("#1A1A1A")).Bold(true).Render(" " + key + "  " + label + " ")
	}
	return lipgloss.NewStyle().Background(theme.Element).Foreground(theme.Text).Render(" "+key+"  ") +
		lipgloss.NewStyle().Background(theme.Element).Foreground(theme.Text).Render(label+" ")
}

func (s *askScreen) approvalCard(t *askTool, w int) []string {
	pad := strings.Repeat(" ", askIndent)
	cw := max(w-askIndent, 20)
	inner := max(cw-1-4, 10)
	q := "Run this?"
	if s.server != "" {
		q = "Run this on " + s.server + "?"
	}
	lines := []string{theme.Warning.Render(theme.GlyphWarn) + " " + theme.Title.Render(q)}
	if t.summary != "" {
		for _, l := range wrap(t.summary, inner) {
			lines = append(lines, theme.Base.Render(l))
		}
	}
	lines = append(lines, "")
	cmd := s.toolCommand(t)
	for k, l := range strings.Split(ansi.Hardwrap(cmd, inner-2, false), "\n") {
		lead := theme.Dim.Render("$ ")
		if k > 0 {
			lead = "  "
		}
		lines = append(lines, lead+code(l))
	}
	if s.server != "" {
		lines = append(lines, theme.Dim.Render("on server "+s.server))
	}
	if t.diff != "" {
		lines = append(lines, "")
		diff := splitLines(t.diff)
		if len(diff) > 14 {
			diff = append(diff[:14], fmt.Sprintf("… %d more lines", len(diff)-14))
		}
		for _, l := range diff {
			lines = append(lines, styleDiff(l, inner))
		}
	}
	lines = append(lines, "",
		s.env.mark("ask:approve", askButton("y", "Approve", s.choice == 0))+"  "+
			s.env.mark("ask:decline", askButton("n", "Decline", s.choice == 1)))
	var out []string
	for _, l := range barred(lines, cw, 1, theme.Warning, theme.Surface) {
		out = append(out, pad+l)
	}
	return out
}

// ── composer, empty state, consent ──

// activity is what the assistant is doing, for the composer's status row.
func (s *askScreen) activity() string {
	for i := len(s.items) - 1; i >= 0; i-- {
		it := s.items[i]
		if t := it.tool; t != nil && (t.state == toolRunning || t.state == toolQueued) {
			doing, _ := s.toolLabels(t)
			return doing
		}
		switch it.kind {
		case "text":
			return "Writing"
		case "think", "you":
			return "Thinking"
		}
		if it.tool == nil {
			break
		}
	}
	return "Thinking"
}

func (s *askScreen) meta() string {
	var parts []string
	if s.plan != "" {
		parts = append(parts, s.plan+" plan")
	}
	if s.left != "" {
		parts = append(parts, s.left+" sessions left")
	}
	if s.readOnly {
		parts = append(parts, "read-only")
	}
	parts = append(parts, s.subject())
	return theme.Dim.Render(strings.Join(parts, " · "))
}

func (s *askScreen) bottomView(w, h int) []string {
	padY := 1
	if h < 20 {
		padY = 0
	}
	if s.phase == askFailed {
		return s.failView(w, padY)
	}
	inner := max(w-1-4, 10)
	focused := s.phase != askApproval
	maxRows := clamp(h/4, 1, 8)
	switch s.phase {
	case askRunning:
		s.input.Placeholder = "Type a follow-up — it's sent when this answer finishes"
	case askWaiting:
		s.input.Placeholder = "Ask a follow-up, or press enter to finish"
	case askDone:
		s.input.Placeholder = "Ask something new (starts a new session)"
	default:
		s.input.Placeholder = "Ask about " + s.subject() + "…"
	}
	rows := s.input.View(inner-2, maxRows, focused)
	if s.phase == askApproval {
		rows = []string{theme.Dim.Render(trunc("Answer the request above — y approve · n decline", inner-2))}
	}
	var lines []string
	for k, r := range rows {
		lead := "  "
		if k == 0 {
			lead = theme.AccentFg.Render(theme.GlyphPrompt) + " "
			if !focused {
				lead = theme.Dim.Render(theme.GlyphPrompt) + " "
			}
		}
		lines = append(lines, lead+r)
	}
	left := theme.AccentFg.Render("Assistant")
	switch s.phase {
	case askRunning:
		left = theme.AccentFg.Render(s.env.Spin()) + " " + theme.Base.Render(s.activity()) + theme.Dim.Render(" · esc to stop")
		if n := len(s.queue); n > 0 {
			left += theme.Dim.Render(fmt.Sprintf(" · %d queued", n))
		}
	case askWaiting:
		left = theme.AccentFg.Render("Assistant") + theme.Dim.Render(" · waiting for you")
	case askDone:
		left = theme.AccentFg.Render("Assistant") + theme.Dim.Render(" · session ended")
	}
	if padY > 0 {
		lines = append(lines, "")
	}
	lines = append(lines, spread(left, s.meta(), inner))
	bar := theme.AccentFg
	if !focused {
		bar = theme.Rule
	}
	return barred(lines, w, padY, bar, theme.Surface)
}

func (s *askScreen) failView(w, padY int) []string {
	inner := max(w-1-4, 10)
	lines := []string{theme.Err.Render(theme.GlyphFail) + " " + theme.Base.Render(trunc(s.errMsg, inner-2))}
	switch s.errCode {
	case "not_logged_in", "unauthorized":
		lines = append(lines, "Sign in to Fleet Cloud: "+code("cloud login")+theme.Dim.Render(" · l"))
	case "payment_required":
		lines = append(lines, "Upgrade to keep going: "+theme.Base.Render(trunc(s.upgrade, max(inner-34, 10)))+theme.Dim.Render(" · c copy"))
	case "disabled":
		lines = append(lines, theme.Dim.Render("Turn it on: muster settings --global assistant on"))
	case "network_error":
		lines = append(lines, theme.Dim.Render("Check your connection and try again."))
	case "server_unreachable":
		lines = append(lines, "Check the server: "+code("fleet test "+s.server))
	}
	return barred(lines, w, padY, theme.Err, theme.Surface)
}

func (s *askScreen) emptyView(w, h int) []string {
	title := "Ask about " + s.subject()
	sub := "Answers come from its status, logs and deploy history. Secrets are removed before anything is sent."
	if s.server == "" {
		sub = "Answers come from this project's status, logs, hooks and deploy history. Secrets are removed before anything is sent."
	}
	bw := min(w, 64)
	var blk []string
	blk = append(blk, center(theme.Brand.Render("◆")+" "+theme.Title.Render(title), bw))
	for _, l := range wrap(sub, bw-4) {
		blk = append(blk, center(theme.Dim.Render(l), bw))
	}
	blk = append(blk, "")
	pw := 0
	for _, q := range askSuggestions {
		pw = max(pw, width(q)+6)
	}
	pw = min(pw, bw)
	for i, q := range askSuggestions {
		seq := bgSeq(theme.Surface)
		lead := theme.Dim.Render(theme.GlyphPrompt)
		if i == s.sugg {
			seq = bgSeq(theme.Element)
			lead = theme.AccentFg.Render(theme.GlyphCursor)
		}
		pill := paint("  "+lead+" "+theme.Base.Render(q), pw, seq)
		blk = append(blk, center(s.env.mark("ask:sugg:"+strconv.Itoa(i), pill), bw))
		if i < len(askSuggestions)-1 && h >= 18 {
			blk = append(blk, "")
		}
	}
	top := max((h-len(blk))*2/5, 1)
	out := make([]string, top)
	return append(out, column(blk, bw, w)...)
}

func (s *askScreen) consentView(w, h int) string {
	var c card
	c.icon = theme.AccentFg.Render("◆")
	if s.server != "" {
		c.headline = theme.Title.Render("Send redacted data from " + s.server + "?")
		c.body = []string{
			theme.Dim.Render("Secrets and tokens are removed on this computer before anything is sent."),
			theme.Dim.Render("Your answer is saved in ~/.muster/assistant/servers.json."),
		}
		c.sub = "Send redacted status, logs and history from server " + s.server + " to the Muster Assistant"
	} else {
		name := "this project"
		if p := s.env.State.Project; p != nil {
			name = p.Name()
		}
		c.headline = theme.Title.Render("Send redacted data from " + name + "?")
		c.sub = "Send redacted logs and config from " + name + " to the Muster Assistant"
		c.body = []string{
			theme.Dim.Render("Secrets, tokens and .env values are removed on this computer before anything is sent."),
			theme.Dim.Render("Your answer is saved in .muster/assistant.json (kept out of git)."),
		}
	}
	c.actions = s.env.hints([]KeyHelp{{"y", "send redacted data"}, {"n", "cancel — nothing is sent"}})
	return c.view(w, h)
}
