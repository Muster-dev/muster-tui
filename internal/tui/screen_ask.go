package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Muster-dev/muster-tui/internal/engine"
	tea "github.com/charmbracelet/bubbletea"
)

// assistantReady mirrors the CLI's _assistant_available (lib/core/
// assistant.sh): muster ≥ 0.7, not switched off, signed in to Fleet Cloud —
// and `muster ask` hasn't told us otherwise this session.
func (e *Env) assistantReady() (bool, string) {
	st := e.State
	switch {
	case e.Engine == nil || !e.V07():
		return false, "needs muster " + engine.EngineAPIVersion
	case st.Cloud.AssistantOff:
		return false, "turned off on this computer"
	case !st.Cloud.HasToken:
		return false, "needs a Fleet Cloud login"
	case st.AssistantUnavailable != "":
		return false, st.AssistantUnavailable
	}
	return true, ""
}

// hasAssistantConsent reads .muster/assistant.json ({"consent": true}).
func hasAssistantConsent(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, ".muster", "assistant.json"))
	if err != nil {
		return false
	}
	var c struct {
		Consent bool `json:"consent"`
	}
	return json.Unmarshal(data, &c) == nil && c.Consent
}

// hasServerConsent reads ~/.muster/assistant/servers.json
// ({"servers": {"<name>": {"consent": true}}}), written by
// `muster ask --server <name> --yes`.
func hasServerConsent(server string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	data, err := os.ReadFile(filepath.Join(home, ".muster", "assistant", "servers.json"))
	if err != nil {
		return false
	}
	var c struct {
		Servers map[string]struct {
			Consent bool `json:"consent"`
		} `json:"servers"`
	}
	return json.Unmarshal(data, &c) == nil && c.Servers[server].Consent
}

type askPhase int

const (
	askConsent  askPhase = iota // asking to send redacted data
	askInput                    // typing the first question (empty state)
	askRunning                  // streaming
	askApproval                 // an action waits for y/N
	askWaiting                  // answer finished: follow-up or finish
	askDone                     // the session ended; typing starts a new one
	askFailed
)

// askItem is one block of the transcript.
type askItem struct {
	kind   string // you, text, think, tool, notice, error, divider
	text   string
	queued bool     // you: typed while the answer streamed, sent on awaiting_input
	tool   *askTool // tool
}

type toolState int

const (
	toolQueued   toolState = iota // requested, not started
	toolRunning                   // running (spinner)
	toolWaiting                   // waits for approval (drawn as a card)
	toolOK                        // finished
	toolFailed                    // finished with an error
	toolDeclined                  // the user (or read-only mode) said no
)

type askTool struct {
	id, name string
	kind     string // read, action
	summary  string // the server's one-line summary
	input    json.RawMessage
	diff     string
	state    toolState
	output   string
	approved bool
	expanded bool
}

type (
	askSessionMsg struct{ sess *engine.AskSession }
	askEventMsg   struct{ ev engine.AskEvent }
	askExitMsg    struct{ err error }
	askSendErrMsg struct{ err error }
)

// askSuggestions are offered (and clickable) on the empty state.
var askSuggestions = []string{"Is everything healthy?", "Why did the last deploy fail?", "Show recent errors"}

// askScreen is the Muster Assistant chat. It drives `muster ask --json`
// (or `--server <name>`): answer text streams in as markdown, thinking notes
// collapse into one dim line, tools are one row each (click to see their
// redacted output), and actions wait on an inline Approve / Decline card.
type askScreen struct {
	env      *Env
	question string
	readOnly bool
	failEnv  []string
	consent  bool
	// server: remote mode (`muster ask --server <server>`); tools run there.
	server string

	phase    askPhase
	sess     *engine.AskSession
	taskID   int
	items    []askItem
	lastEv   string // type of the last event, for merging deltas
	plan     string
	left     string
	pending  *askTool // the action waiting for approval
	queue    []string // follow-ups typed while streaming
	input    chatInput
	errCode  string
	errMsg   string
	upgrade  string
	lastErrs []string // stderr, for unexpected exits

	showThoughts bool
	sugg         int  // highlighted suggestion on the empty state (-1 none)
	choice       int  // approval card: 0 approve, 1 decline
	scroll       int  // lines scrolled up from the bottom (0 = follow)
	lastLen      int  // transcript height at the last frame, to hold position
	lastRoom     int  // rows the transcript had at the last frame
	holdTop      bool // the reader opened/closed something: keep the top line
}

func newAsk(env *Env, question string) *askScreen {
	return newAskFor(env, "", question)
}

// newAskServer asks about a fleet server (muster ask --server <name>).
func newAskServer(env *Env, server, question string) *askScreen {
	return newAskFor(env, server, question)
}

func newAskFor(env *Env, server, question string) *askScreen {
	s := &askScreen{env: env, question: strings.TrimSpace(question), server: server, sugg: -1, choice: 1}
	switch {
	case server != "":
		s.consent = hasServerConsent(server)
	case env.State.Project != nil:
		s.consent = hasAssistantConsent(env.State.Project.Dir)
	}
	switch {
	case !s.consent:
		s.phase = askConsent
	case s.question == "":
		s.phase = askInput
	default:
		s.phase = askRunning
	}
	return s
}

// subject is what the assistant is about: the server, the project, or
// "your project".
func (s *askScreen) subject() string {
	if s.server != "" {
		return s.server
	}
	if p := s.env.State.Project; p != nil {
		return p.Name()
	}
	return "your project"
}

// newAskForFailure explains a failed deploy (the CLI's "Explain with AI"):
// read-only, with the failure as context.
func newAskForFailure(env *Env, svc string, exit int, logFile string) *askScreen {
	s := newAsk(env, "Why did the "+svc+" deploy fail, and how do I fix it?")
	s.readOnly = true
	s.failEnv = []string{"MUSTER_ASK_FAILURE_SERVICE=" + svc, "MUSTER_ASK_FAILURE_EXIT=" + strconv.Itoa(exit), "MUSTER_ASK_FAILURE_LOG=" + logFile}
	return s
}

func (s *askScreen) Key() string {
	if s.server != "" {
		return "ask:server:" + s.server
	}
	return "ask"
}
func (s *askScreen) Title() string {
	if s.server != "" {
		return "Servers › " + s.server + " › Assistant"
	}
	return "Assistant"
}

// Capturing: the composer (or the approval card) takes every key.
func (s *askScreen) Capturing() bool { return s.phase != askFailed }

// QuietHeader: the header shows only the breadcrumb; plan and sessions
// left sit under the composer.
func (s *askScreen) QuietHeader() bool { return true }

func (s *askScreen) Persistent() bool { return s.live() }
func (s *askScreen) Close() {
	if s.sess != nil {
		s.sess.Close()
	}
	s.env.Tasks.Cancel(s.taskID)
}

func (s *askScreen) live() bool { return s.env.Tasks.Running(s.taskID) }

func (s *askScreen) Init() tea.Cmd {
	if s.phase == askRunning && s.taskID == 0 {
		return s.start()
	}
	return nil
}

func (s *askScreen) start() tea.Cmd {
	eng := s.env.Eng()
	if eng == nil {
		s.fail("no_cli", "The muster CLI isn't installed", "")
		return nil
	}
	s.phase = askRunning
	s.sess = nil
	s.lastEv = ""
	s.addUser(s.question)
	opt := engine.AskOptions{Question: s.question, Consent: s.consent, ReadOnly: s.readOnly, Env: s.failEnv, Server: s.server}
	id, cmd := s.env.Tasks.Stream("asking the assistant", s.Key(), true, func(ctx context.Context) (<-chan tea.Msg, error) {
		sess, err := eng.Ask(ctx, opt)
		if err != nil {
			return nil, err
		}
		out := make(chan tea.Msg, 32)
		go func() {
			defer close(out)
			out <- askSessionMsg{sess}
			for ev := range sess.C {
				out <- askEventMsg{ev}
			}
			out <- askExitMsg{sess.Wait()}
		}()
		return out, nil
	})
	s.taskID = id
	return cmd
}

func (s *askScreen) addUser(q string) {
	s.items = append(s.items, askItem{kind: "you", text: q})
	s.scroll = 0
}

func (s *askScreen) fail(code, msg, upgrade string) {
	s.phase, s.errCode, s.errMsg, s.upgrade = askFailed, code, msg, upgrade
	switch code {
	case "not_logged_in", "unauthorized":
		s.env.State.AssistantUnavailable = "needs a Fleet Cloud login"
	case "disabled":
		s.env.State.AssistantUnavailable = "turned off on this computer"
	}
}

func (s *askScreen) send(f func(*engine.AskSession) error) tea.Cmd {
	sess := s.sess
	if sess == nil {
		return nil
	}
	return func() tea.Msg {
		if err := f(sess); err != nil {
			return askSendErrMsg{err}
		}
		return nil
	}
}

// addText appends a streamed answer delta to the answer being written
// (deltas are fragments: never trimmed, never a block of their own).
func (s *askScreen) addText(delta string) {
	if n := len(s.items); n > 0 && s.items[n-1].kind == "text" {
		s.items[n-1].text += delta
		return
	}
	if strings.TrimSpace(delta) == "" {
		return
	}
	s.items = append(s.items, askItem{kind: "text", text: strings.TrimLeft(delta, "\n")})
}

// addThought merges thinking_summary deltas into one note. Backends stream
// them either as token fragments (" based", " on", "'ll") or as one
// condensed note per summary part; a delta continues the current note
// unless another event came in between or it reads like a fresh note.
func (s *askScreen) addThought(delta string) {
	n := len(s.items)
	if n > 0 && s.items[n-1].kind == "think" && s.lastEv == "thinking_summary" && !newThought(s.items[n-1].text, delta) {
		s.items[n-1].text += delta
		return
	}
	if strings.TrimSpace(delta) == "" {
		return
	}
	s.items = append(s.items, askItem{kind: "think", text: strings.TrimLeft(delta, " \t\n")})
}

// newThought: a delta with no leading space that starts a capitalised
// phrase ("Reading web logs"), or a **heading** after a finished sentence,
// is a new note; a token ("I", "'ll", " on") is not.
func newThought(cur, delta string) bool {
	if delta == "" || strings.TrimSpace(cur) == "" || unicode.IsSpace(rune(delta[0])) {
		return false
	}
	end := strings.TrimRight(cur, " ")
	finished := strings.ContainsAny(end[len(end)-1:], ".!?:\n…")
	body := strings.TrimLeft(delta, "*#_ ")
	if body == "" { // a bare "**" token
		return finished
	}
	r, _ := utf8.DecodeRuneInString(body)
	return unicode.IsUpper(r) && strings.ContainsAny(strings.TrimSpace(body), " \t")
}

// tool finds the row for a tool_use_id, adding one if it's new.
func (s *askScreen) tool(ev engine.AskEvent) *askTool {
	if ev.ToolUseID != "" {
		for i := len(s.items) - 1; i >= 0; i-- {
			if t := s.items[i].tool; t != nil && t.id == ev.ToolUseID {
				return t
			}
		}
	}
	t := &askTool{id: ev.ToolUseID, name: ev.Name}
	s.items = append(s.items, askItem{kind: "tool", tool: t})
	return t
}

func (t *askTool) fill(ev engine.AskEvent) {
	if ev.Name != "" {
		t.name = ev.Name
	}
	if ev.Kind != "" {
		t.kind = ev.Kind
	}
	if ev.Summary != "" {
		t.summary = strings.TrimRight(strings.TrimSpace(ev.Summary), "…")
	}
	if len(ev.Input) > 0 && string(ev.Input) != "null" {
		t.input = ev.Input
	}
	if ev.Diff != "" {
		t.diff = ev.Diff
	}
}

func (s *askScreen) onEvent(ev engine.AskEvent) tea.Cmd {
	defer func() {
		switch ev.Type {
		case "stderr", "output", "":
		default:
			s.lastEv = ev.Type
		}
	}()
	switch ev.Type {
	case "session":
		s.plan, s.left = ev.Plan, ev.RemainingSessions()
	case "text":
		s.addText(ev.Delta)
	case "thinking_summary":
		s.addThought(ev.Delta)
	case "tool_request":
		t := s.tool(ev)
		t.fill(ev)
	case "tool_running":
		t := s.tool(ev)
		t.fill(ev)
		t.state = toolRunning
	case "tool_result":
		t := s.tool(ev)
		t.fill(ev)
		t.output = ev.Content
		switch {
		case ev.IsError && (strings.Contains(ev.Content, "declined") || strings.Contains(ev.Content, "read-only")):
			t.state = toolDeclined
		case ev.IsError:
			t.state = toolFailed
		default:
			t.state = toolOK
		}
		if s.pending == t {
			s.pending = nil
		}
	case "approval_needed":
		t := s.tool(ev)
		t.fill(ev)
		t.kind, t.state = "action", toolWaiting
		s.pending, s.phase, s.choice, s.scroll = t, askApproval, 0, 0
		what := firstNonEmpty(t.summary, t.name)
		if s.server != "" {
			return toastIfAway(s.env, s.Key(), "The assistant wants to run on "+s.server+": "+what+" — open the server's Assistant to answer")
		}
		return toastIfAway(s.env, s.Key(), "The assistant wants to run: "+what+" — type ask to answer")
	case "awaiting_input":
		if len(s.queue) > 0 {
			q := s.queue[0]
			s.queue = s.queue[1:]
			for i := range s.items {
				if s.items[i].kind == "you" && s.items[i].queued {
					s.items[i].queued = false
					break
				}
			}
			s.phase = askRunning
			return s.send(func(a *engine.AskSession) error { return a.Message(q) })
		}
		s.phase = askWaiting
	case "retrying":
		s.items = append(s.items, askItem{kind: "notice", text: "Connection hiccup — retrying…"})
	case "done":
		s.phase = askDone
	case "cancelled":
		s.items = append(s.items, askItem{kind: "notice", text: "Stopped."})
		s.phase = askDone
	case "error":
		code := ev.Err()
		if code == "consent_required" {
			s.phase, s.consent = askConsent, false
			return nil
		}
		s.fail(code, firstNonEmpty(ev.Message, code), ev.UpgradeURL)
	case "stderr":
		if t := strings.TrimSpace(ev.Message); t != "" {
			s.lastErrs = append(s.lastErrs, t)
			if len(s.lastErrs) > 3 {
				s.lastErrs = s.lastErrs[1:]
			}
		}
	}
	return nil
}

func toastIfAway(env *Env, key, text string) tea.Cmd {
	if env.Active == key {
		return nil
	}
	return toast(lvlWarn, text)
}

func (s *askScreen) Update(msg tea.Msg) (Screen, tea.Cmd) {
	switch m := msg.(type) {
	case TaskMsg:
		if m.ID != s.taskID {
			return s, nil
		}
		switch in := m.Msg.(type) {
		case askSessionMsg:
			s.sess = in.sess
		case askEventMsg:
			return s, s.onEvent(in.ev)
		case askExitMsg:
			if in.err != nil && s.phase != askFailed && s.phase != askConsent && s.phase != askDone {
				msg := in.err.Error()
				if len(s.lastErrs) > 0 {
					msg = s.lastErrs[len(s.lastErrs)-1]
				}
				s.fail("exit", msg, "")
			}
		case askSendErrMsg:
			s.items = append(s.items, askItem{kind: "error", text: in.err.Error()})
		case taskErrMsg:
			s.fail("start", in.Err.Error(), "")
		}
	case askSendErrMsg:
		s.items = append(s.items, askItem{kind: "error", text: m.err.Error()})
	case TaskEndedMsg:
		if m.ID == s.taskID {
			if s.sess != nil {
				s.sess.Close()
			}
			for _, it := range s.items {
				if t := it.tool; t != nil && (t.state == toolRunning || t.state == toolQueued || t.state == toolWaiting) {
					t.state = toolDeclined
				}
			}
			s.pending, s.queue = nil, nil
			if m.Canceled && s.phase != askFailed && s.phase != askDone {
				s.items = append(s.items, askItem{kind: "notice", text: "Stopped."})
			}
			if s.phase == askRunning || s.phase == askApproval || s.phase == askWaiting {
				s.phase = askDone
			}
		}
	}
	return s, nil
}

func back() tea.Msg { return backMsg{} }

// submit sends what's in the composer, depending on the phase.
func (s *askScreen) submit(q string) tea.Cmd {
	q = strings.TrimSpace(q)
	switch s.phase {
	case askInput, askDone:
		if q == "" {
			return nil
		}
		s.input.SetValue("")
		if s.phase == askDone && len(s.items) > 0 {
			s.items = append(s.items, askItem{kind: "divider", text: "new session"})
		}
		s.question, s.taskID = q, 0
		s.errCode, s.errMsg, s.upgrade, s.lastErrs = "", "", "", nil
		return s.start()
	case askWaiting:
		if q == "" {
			s.phase = askDone
			return s.send(func(a *engine.AskSession) error { return a.End() })
		}
		s.input.SetValue("")
		s.addUser(q)
		s.phase = askRunning
		return s.send(func(a *engine.AskSession) error { return a.Message(q) })
	case askRunning:
		if q == "" {
			return nil
		}
		s.input.SetValue("")
		s.addUser(q)
		s.items[len(s.items)-1].queued = true
		s.queue = append(s.queue, q)
	}
	return nil
}

func (s *askScreen) decide(approve bool) tea.Cmd {
	t := s.pending
	if t == nil {
		s.phase = askRunning
		return nil
	}
	s.pending, s.phase = nil, askRunning
	id := t.id
	if approve {
		t.state, t.approved = toolRunning, true
		return s.send(func(a *engine.AskSession) error { return a.Approve(id) })
	}
	t.state = toolDeclined
	return s.send(func(a *engine.AskSession) error { return a.Decline(id) })
}

// scrollBy moves the transcript; positive is up (back in time).
func (s *askScreen) scrollBy(n int) { s.scroll = max(s.scroll+n, 0) }

func (s *askScreen) page() int { return max(s.env.MainH/2, 3) }

// Wheel scrolls the transcript even while the composer has focus.
func (s *askScreen) Wheel(delta int) (Screen, tea.Cmd) {
	s.scrollBy(-3 * delta)
	return s, nil
}

func (s *askScreen) toggleOutputs() {
	var tools []*askTool
	open := false
	for _, it := range s.items {
		if t := it.tool; t != nil && t.output != "" {
			tools = append(tools, t)
			open = open || t.expanded
		}
	}
	for _, t := range tools {
		t.expanded = !open
	}
}

func (s *askScreen) HandleKey(k tea.KeyMsg) (Screen, tea.Cmd, bool) {
	key := k.String()
	// Transcript keys work in every phase that has one.
	switch key {
	case "pgup":
		s.scrollBy(s.page())
		return s, nil, true
	case "pgdown":
		s.scrollBy(-s.page())
		return s, nil, true
	case "ctrl+t":
		// Scrolled up: keep the reader's place. Following: keep following.
		s.showThoughts, s.holdTop = !s.showThoughts, s.scroll > 0
		return s, nil, true
	case "ctrl+o":
		s.toggleOutputs()
		s.holdTop = s.scroll > 0
		return s, nil, true
	case "ctrl+end":
		s.scroll = 0
		return s, nil, true
	}
	switch s.phase {
	case askConsent:
		switch key {
		case "y", "Y":
			s.consent = true
			if s.question == "" {
				s.phase = askInput
				return s, nil, true
			}
			return s, s.start(), true
		case "n", "N", "esc", "enter":
			return s, tea.Batch(toast(lvlInfo, "Nothing was sent."), back), true
		}
		return s, nil, true
	case askApproval:
		switch key {
		case "y", "Y":
			return s, s.decide(true), true
		case "n", "N", "esc":
			return s, s.decide(false), true
		case "left", "right", "tab", "shift+tab", "h", "l":
			s.choice = 1 - s.choice
		case "enter":
			return s, s.decide(s.choice == 0), true
		case "up":
			s.scrollBy(1)
		case "down":
			s.scrollBy(-1)
		}
		return s, nil, true
	case askFailed:
		switch key {
		case "esc", "enter":
			return s, back, true
		case "n":
			return s, nav(newAskFor(s.env, s.server, "")), true
		case "l":
			if s.errCode == "not_logged_in" || s.errCode == "unauthorized" {
				return s, runLine("cloud login"), true
			}
		case "c":
			if s.upgrade != "" {
				return s, copyCmd(s.upgrade, "Copied the upgrade link"), true
			}
		case "up":
			s.scrollBy(1)
			return s, nil, true
		case "down":
			s.scrollBy(-1)
			return s, nil, true
		}
		return s, nil, false
	}

	// The composer: input, running, waiting, done.
	switch key {
	case "enter":
		if s.phase == askInput && strings.TrimSpace(s.input.Value()) == "" && s.sugg >= 0 {
			s.question = askSuggestions[s.sugg]
			return s, s.submit(s.question), true
		}
		return s, s.submit(s.input.Value()), true
	case "esc":
		switch s.phase {
		case askRunning:
			s.env.Tasks.Cancel(s.taskID)
			return s, nil, true
		case askWaiting:
			s.phase = askDone
			return s, tea.Batch(s.send(func(a *engine.AskSession) error { return a.End() }), back), true
		}
		return s, back, true
	case "up", "down":
		if s.input.Update(k) {
			return s, nil, true
		}
		if s.phase == askInput && len(s.items) == 0 && s.input.Value() == "" {
			if key == "up" {
				s.sugg = (max(s.sugg, 0) + len(askSuggestions) - 1) % len(askSuggestions)
			} else {
				s.sugg = (s.sugg + 1) % len(askSuggestions)
			}
			return s, nil, true
		}
		if key == "up" {
			s.scrollBy(1)
		} else {
			s.scrollBy(-1)
		}
		return s, nil, true
	}
	if s.input.Update(k) {
		s.sugg = -1
		return s, nil, true
	}
	return s, nil, true
}

// Click: suggestions, tool rows (expand), the approval buttons and the
// thinking line.
func (s *askScreen) Click(id string, _ bool) (Screen, tea.Cmd, bool) {
	switch {
	case id == "ask:approve" && s.phase == askApproval:
		return s, s.decide(true), true
	case id == "ask:decline" && s.phase == askApproval:
		return s, s.decide(false), true
	case id == "ask:thoughts":
		s.showThoughts, s.holdTop = !s.showThoughts, true
		return s, nil, true
	}
	if v, ok := zoneArg(id, "ask:sugg:"); ok && s.phase == askInput {
		if i, err := strconv.Atoi(v); err == nil && i >= 0 && i < len(askSuggestions) {
			s.question = askSuggestions[i]
			return s, s.submit(s.question), true
		}
	}
	if v, ok := zoneArg(id, "ask:tool:"); ok {
		if i, err := strconv.Atoi(v); err == nil && i >= 0 && i < len(s.items) && s.items[i].tool != nil {
			t := s.items[i].tool
			t.expanded = !t.expanded && t.output != ""
			s.holdTop = true
			return s, nil, true
		}
	}
	return s, nil, false
}

func (s *askScreen) Hint() string { return "" }

func (s *askScreen) Footer() []KeyHelp {
	switch s.phase {
	case askConsent:
		return []KeyHelp{{"y", "send redacted data"}, {"n", "cancel — nothing is sent"}}
	case askInput:
		return []KeyHelp{{"enter", "ask"}, {"↑↓", "suggestions"}, {"esc", "back"}}
	case askApproval:
		return []KeyHelp{{"y", "approve"}, {"n", "decline"}, {"pgup", "scroll"}}
	case askRunning:
		return []KeyHelp{{"esc", "stop"}, {"ctrl+t", "thoughts"}, {"ctrl+o", "tool output"}, {"pgup", "scroll"}}
	case askWaiting:
		return []KeyHelp{{"enter", "send / finish"}, {"ctrl+t", "thoughts"}, {"ctrl+o", "tool output"}, {"esc", "finish"}}
	case askFailed:
		switch s.errCode {
		case "not_logged_in", "unauthorized":
			return []KeyHelp{{"l", "cloud login"}, {"esc", "back"}}
		case "payment_required":
			return []KeyHelp{{"c", "copy upgrade link"}, {"esc", "back"}}
		}
		return []KeyHelp{{"n", "try again"}, {"esc", "back"}}
	case askDone:
		return []KeyHelp{{"enter", "ask again"}, {"ctrl+t", "thoughts"}, {"ctrl+o", "tool output"}, {"esc", "back"}}
	}
	return nil
}

func (s *askScreen) Keys() []KeyHelp {
	return []KeyHelp{
		{"Enter", "send (empty after an answer: finish)"},
		{"Alt+Enter / Ctrl+J", "new line"},
		{"y / n", "approve / decline a proposed action"},
		{"Ctrl+T", "show or hide thinking notes"},
		{"Ctrl+O / click", "show or hide tool output"},
		{"PgUp PgDn / wheel", "scroll"},
		{"Esc", "stop / finish / back"},
	}
}
