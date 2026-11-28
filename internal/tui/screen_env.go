package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Muster-dev/muster-tui/internal/engine"
	"github.com/Muster-dev/muster-tui/internal/theme"
	tea "github.com/charmbracelet/bubbletea"
)

// The Env & Flags screen: muster env (config + secrets per environment)
// and muster flag, read through their --json commands. Secret values are
// never shown — only ‹secret:fingerprint› — and there's no reveal.

const (
	envTabKeys = iota
	envTabFlags
	envTabDiff
	envTabHistory
	envTabCheck
)

var envTabNames = []string{"Keys", "Flags", "Diff", "History", "Check"}

type (
	envListMsg struct {
		r   engine.EnvList
		err error
		env string
	}
	envDiffMsg struct {
		r    engine.EnvDiff
		err  error
		a, b string
	}
	envHistoryMsg struct {
		r   []engine.EnvEvent
		err error
	}
	envCheckMsg struct {
		r   engine.EnvCheck
		err error
		env string
	}
	// flagToggledMsg: `muster flag toggle` finished.
	flagToggledMsg struct {
		name, env, out string
		local          bool
		err            error
	}
)

type envScreen struct {
	env   *Env
	tab   int
	name  string // selected environment ("" until the CLI says the default)
	other string // the environment the diff compares with
	sel   int

	list     *engine.EnvList
	listErr  error
	flags    *engine.FlagList
	flagsErr error
	diff     *engine.EnvDiff
	diffErr  error
	hist     []engine.EnvEvent
	histErr  error
	histOK   bool
	check    *engine.EnvCheck
	checkErr error
	showSame bool

	ids map[int]string // task id → what it loads
}

func newEnvScreen(env *Env, tab int, name string) *envScreen {
	return &envScreen{env: env, tab: tab, name: name, ids: map[int]string{}}
}

func (s *envScreen) Key() string   { return "env" }
func (s *envScreen) Title() string { return "Env & flags" }

func (s *envScreen) capable() bool {
	c := s.env.State.Caps
	return !c.RootHelpKnown || c.EnvFlags
}

// envs are the project's environments (schema + files in .muster/env).
func (s *envScreen) envs() []string {
	if s.env.State.Project == nil {
		return nil
	}
	out := engine.Environments(s.env.State.Project.Dir)
	if s.name != "" && !containsS(out, s.name) {
		out = append(out, s.name)
	}
	return out
}

func containsS(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func (s *envScreen) Init() tea.Cmd {
	if !s.capable() || s.env.Eng() == nil || len(s.envs()) == 0 {
		return nil
	}
	return s.loadTab()
}

// setEnv switches environment and forgets what was read for the old one.
func (s *envScreen) setEnv(name string) {
	if name == s.name {
		return
	}
	s.name, s.sel = name, 0
	s.list, s.listErr, s.flags, s.flagsErr, s.check, s.checkErr = nil, nil, nil, nil, nil, nil
	if s.other == name {
		s.other = ""
	}
	s.diff, s.diffErr = nil, nil
}

func (s *envScreen) busy(what string) bool {
	for id, w := range s.ids {
		if w == what && s.env.Tasks.Running(id) {
			return true
		}
	}
	return false
}

func (s *envScreen) run(what, label string, fn func(ctx context.Context) tea.Msg) tea.Cmd {
	if s.busy(what) {
		return nil
	}
	id, cmd := s.env.Tasks.Run(label, s.Key(), false, fn)
	s.ids[id] = what
	return cmd
}

// loadTab reads what the current tab shows, unless it's already there.
func (s *envScreen) loadTab() tea.Cmd {
	eng := s.env.Eng()
	if eng == nil || !s.capable() {
		return nil
	}
	name := s.name
	switch s.tab {
	case envTabKeys:
		if s.list == nil {
			return s.run("list", "reading env", func(ctx context.Context) tea.Msg {
				r, err := eng.EnvList(ctx, name)
				return envListMsg{r, err, name}
			})
		}
	case envTabFlags:
		if s.flags == nil {
			return s.run("flags", "reading flags", func(ctx context.Context) tea.Msg {
				r, err := eng.FlagList(ctx, name)
				return flagsMsg{r, err}
			})
		}
	case envTabDiff:
		if name == "" {
			// The diff needs a name: read the list first (it says the default).
			s.tab = envTabKeys
			cmd := s.loadTab()
			s.tab = envTabDiff
			return cmd
		}
		a, b := name, s.compareWith()
		if b == "" || (s.diff != nil && s.diff.A == a && s.diff.B == b) {
			return nil
		}
		return s.run("diff", "comparing envs", func(ctx context.Context) tea.Msg {
			r, err := eng.EnvDiff(ctx, a, b)
			return envDiffMsg{r, err, a, b}
		})
	case envTabHistory:
		if !s.histOK {
			return s.run("history", "reading env history", func(ctx context.Context) tea.Msg {
				r, err := eng.EnvHistory(ctx, "")
				return envHistoryMsg{r, err}
			})
		}
	case envTabCheck:
		if s.check == nil {
			return s.run("check", "checking env", func(ctx context.Context) tea.Msg {
				r, err := eng.EnvCheck(ctx, name)
				return envCheckMsg{r, err, name}
			})
		}
	}
	return nil
}

// reloadFlags reads the flags again without blanking the table.
func (s *envScreen) reloadFlags() tea.Cmd {
	eng := s.env.Eng()
	if eng == nil {
		return nil
	}
	name := s.name
	return s.run("flags", "reading flags", func(ctx context.Context) tea.Msg {
		r, err := eng.FlagList(ctx, name)
		return flagsMsg{r, err}
	})
}

// compareWith is the diff's other environment: the one picked, else the
// next one in the list.
func (s *envScreen) compareWith() string {
	envs := s.envs()
	if s.other != "" && s.other != s.name && containsS(envs, s.other) {
		return s.other
	}
	for i, e := range envs {
		if e == s.name && len(envs) > 1 {
			return envs[(i+1)%len(envs)]
		}
	}
	if len(envs) > 0 && envs[0] != s.name {
		return envs[0]
	}
	return ""
}

func (s *envScreen) Update(msg tea.Msg) (Screen, tea.Cmd) {
	switch m := msg.(type) {
	case TaskMsg:
		if _, mine := s.ids[m.ID]; !mine {
			if t, ok := m.Msg.(flagToggledMsg); ok && t.err == nil {
				// Read again, keeping what's on screen until the answer comes.
				s.list = nil
				return s, s.reloadFlags()
			}
			return s, nil
		}
		switch r := m.Msg.(type) {
		case envListMsg:
			if r.env != s.name && s.name != "" {
				return s, nil
			}
			if r.err == nil {
				l := r.r
				s.list, s.listErr = &l, nil
				if s.name == "" {
					s.name = l.Env
				}
			} else {
				s.listErr = r.err
			}
		case flagsMsg:
			if r.err == nil {
				if s.name != "" && r.fl.Env != "" && r.fl.Env != s.name {
					return s, nil
				}
				fl := r.fl
				s.flags, s.flagsErr = &fl, nil
				if s.name == "" {
					s.name = fl.Env
				}
			} else {
				s.flagsErr = r.err
			}
		case envDiffMsg:
			if r.a != s.name || r.b != s.compareWith() {
				return s, nil
			}
			if r.err == nil {
				d := r.r
				s.diff, s.diffErr = &d, nil
			} else {
				s.diffErr = r.err
			}
		case envHistoryMsg:
			s.hist, s.histErr, s.histOK = r.r, r.err, true
		case envCheckMsg:
			if r.env != s.name && s.name != "" {
				return s, nil
			}
			if r.err == nil {
				c := r.r
				s.check, s.checkErr = &c, nil
				if s.name == "" {
					s.name = c.Env
				}
			} else {
				s.checkErr = r.err
			}
		}
	case TaskEndedMsg:
		if _, mine := s.ids[m.ID]; mine {
			delete(s.ids, m.ID)
		}
	}
	return s, nil
}

func (s *envScreen) rowsCount() int {
	switch s.tab {
	case envTabKeys:
		if s.list != nil {
			return len(s.list.Keys)
		}
	case envTabFlags:
		if s.flags != nil {
			return len(s.flags.Flags)
		}
	case envTabDiff:
		return len(s.diffRows())
	case envTabHistory:
		return len(s.histRows())
	}
	return 0
}

func (s *envScreen) cycleEnv(d int) tea.Cmd {
	envs := s.envs()
	if len(envs) == 0 {
		return nil
	}
	i := 0
	for j, e := range envs {
		if e == s.name {
			i = j
		}
	}
	s.setEnv(envs[((i+d)%len(envs)+len(envs))%len(envs)])
	return s.loadTab()
}

func (s *envScreen) setTab(t int) tea.Cmd {
	s.tab, s.sel = (t%len(envTabNames)+len(envTabNames))%len(envTabNames), 0
	return s.loadTab()
}

func (s *envScreen) HandleKey(k tea.KeyMsg) (Screen, tea.Cmd, bool) {
	if !s.capable() {
		return s, nil, false
	}
	switch key := k.String(); key {
	case "tab":
		return s, s.setTab(s.tab + 1), true
	case "shift+tab":
		return s, s.setTab(s.tab - 1), true
	case "1", "2", "3", "4", "5":
		return s, s.setTab(int(key[0] - '1')), true
	case "e", "]":
		return s, s.cycleEnv(1), true
	case "E", "[":
		return s, s.cycleEnv(-1), true
	case "j", "down":
		s.sel = clamp(s.sel+1, 0, s.rowsCount()-1)
	case "k", "up":
		s.sel = clamp(s.sel-1, 0, s.rowsCount()-1)
	case "r":
		switch s.tab {
		case envTabKeys:
			s.list = nil
		case envTabFlags:
			s.flags = nil
		case envTabDiff:
			s.diff = nil
		case envTabHistory:
			s.histOK = false
		case envTabCheck:
			s.check = nil
		}
		return s, s.loadTab(), true
	case " ", "space", "enter":
		if s.tab == envTabFlags {
			return s, s.toggleSelected(false), true
		}
		return s, nil, false
	case "L":
		if s.tab == envTabFlags {
			if s.name != "local" {
				return s, toast(lvlInfo, "Local overrides apply to the local environment — press e to switch to it"), true
			}
			return s, s.toggleSelected(true), true
		}
		return s, nil, false
	case "b":
		if s.tab == envTabDiff {
			envs := s.envs()
			cur := s.compareWith()
			for i := 1; i <= len(envs); i++ {
				var j int
				for x, e := range envs {
					if e == cur {
						j = x
					}
				}
				if n := envs[(j+i)%len(envs)]; n != s.name {
					s.other = n
					break
				}
			}
			s.diff = nil
			return s, s.loadTab(), true
		}
		return s, nil, false
	case "s":
		if s.tab == envTabDiff {
			s.showSame = !s.showSame
			s.sel = 0
			return s, nil, true
		}
		return s, nil, false
	default:
		return s, nil, false
	}
	return s, nil, true
}

func (s *envScreen) toggleSelected(local bool) tea.Cmd {
	if s.flags == nil || s.sel >= len(s.flags.Flags) {
		return nil
	}
	f := s.flags.Flags[s.sel]
	return toggleFlagFlow(s.env, f.Name, s.flags.Env, local)
}

func (s *envScreen) Click(id string, double bool) (Screen, tea.Cmd, bool) {
	if arg, ok := zoneArg(id, "env:name:"); ok {
		s.setEnv(arg)
		return s, s.loadTab(), true
	}
	if arg, ok := zoneArg(id, "env:tab:"); ok {
		for i, n := range envTabNames {
			if n == arg {
				return s, s.setTab(i), true
			}
		}
	}
	if arg, ok := zoneArg(id, "env:cmp:"); ok {
		s.other, s.diff = arg, nil
		return s, s.loadTab(), true
	}
	if arg, ok := zoneArg(id, "env:flagtog:"); ok && s.flags != nil {
		for i, f := range s.flags.Flags {
			if f.Name == arg {
				s.sel = i
				return s, s.toggleSelected(false), true
			}
		}
	}
	if arg, ok := zoneArg(id, "env:row:"); ok {
		var i int
		if _, err := fmt.Sscanf(arg, "%d", &i); err == nil {
			s.sel = i
			if double && s.tab == envTabFlags {
				return s, s.toggleSelected(false), true
			}
			return s, nil, true
		}
	}
	return s, nil, false
}

// ── view ──

func (s *envScreen) View(w, h int) string {
	if !s.capable() {
		return needsUpdateCard("Env & flags", "muster env and muster flag", w, h)
	}
	envs := s.envs()
	if len(envs) == 0 {
		return card{
			icon:     theme.Dim.Render(theme.GlyphUnknown),
			headline: "muster env isn't set up in this project",
			sub:      "Config and encrypted secrets per environment, kept in the repo.",
			body: []string{"Start with:", "", "  " + code("muster env init --envs local,staging,production"),
				"", theme.Dim.Render("Then add keys with ") + code("muster env set KEY=VALUE") + theme.Dim.Render(" (secrets are encrypted).")},
		}.view(w, h)
	}
	var lines []string
	add := func(x ...string) { lines = append(lines, x...) }
	add("")
	// Environment switcher.
	sw := theme.Dim.Render("Environment  ")
	for _, e := range envs {
		sw += s.env.mark("env:name:"+e, button(e, e == s.name)) + " "
	}
	add(trunc(sw, w))
	// Tabs.
	tabs := ""
	for i, n := range envTabNames {
		tabs += s.env.mark("env:tab:"+n, button(n, i == s.tab)) + " "
	}
	add(trunc(tabs, w), rule(w))

	var body []string
	switch s.tab {
	case envTabKeys:
		body = s.keysView(w)
	case envTabFlags:
		body = s.flagsView(w)
	case envTabDiff:
		body = s.diffView(w)
	case envTabHistory:
		body = s.historyView(w)
	case envTabCheck:
		body = s.checkView(w)
	}
	room := h - len(lines)
	// Keep the selected row visible.
	if len(body) > room && room > 0 {
		head := 1
		if s.tab == envTabHistory || s.tab == envTabCheck {
			head = 0
		}
		start := clamp(s.sel+head-room+2, 0, len(body)-room)
		if start > 0 && head > 0 {
			body = append(body[:head:head], body[head+start:]...)
		} else if start > 0 {
			body = body[start:]
		}
	}
	add(body...)
	return block(lines, w, h)
}

func (s *envScreen) loadingOr(err error, what string, w int) []string {
	if err != nil {
		out := []string{"", theme.Err.Render(theme.GlyphFail) + " Couldn't read " + what}
		for _, l := range wrap(errText(err), w-2) {
			out = append(out, "  "+theme.Dim.Render(l))
		}
		return append(out, "", theme.Dim.Render("Press r to try again."))
	}
	return []string{"", theme.AccentFg.Render(s.env.Spin()) + theme.Dim.Render(" Reading "+what+"…")}
}

func cursor(i, sel int) string {
	if i == sel {
		return theme.AccentFg.Render(theme.GlyphCursor)
	}
	return " "
}

// secretText is how a secret shows: its fingerprint, never its value.
func secretText(fp string) string { return theme.Dim.Render(engine.SecretMask(fp)) }

func (s *envScreen) keysView(w int) []string {
	if s.list == nil {
		return s.loadingOr(s.listErr, "the environment", w)
	}
	keys := s.list.Keys
	if len(keys) == 0 {
		return []string{"", theme.Dim.Render("No keys in "+s.name+" yet — ") + code("muster env set KEY=VALUE --env "+s.name)}
	}
	keyW := 10
	for _, k := range keys {
		keyW = max(keyW, width(k.Key))
	}
	keyW = min(keyW, 28)
	typeW, srcW := 8, 18
	valW := max(w-2-keyW-2-typeW-2-srcW-2, 8)
	out := []string{theme.Dim.Render("  " + fit("Key", keyW) + "  " + fit("Type", typeW) + "  " + fit("Source", srcW) + "  Value")}
	for i, k := range keys {
		var val string
		switch {
		case k.NotSet():
			val = theme.Warning.Render(theme.GlyphWarn + " not set")
		case k.Secret:
			val = secretText(k.Fingerprint)
		default:
			val = theme.Base.Render(trunc(engine.Display(k.Value), valW))
		}
		src := k.Source
		if k.NotSet() {
			src = "—"
		}
		row := cursor(i, s.sel) + " " + fit(k.Key, keyW) + "  " + fit(theme.Dim.Render(k.Type), typeW) + "  " + fit(theme.Dim.Render(src), srcW) + "  " + val
		out = append(out, s.env.mark(fmt.Sprintf("env:row:%d", i), fit(row, w)))
	}
	secrets := 0
	for _, k := range keys {
		if k.Secret {
			secrets++
		}
	}
	foot := theme.Dim.Render(fmt.Sprintf("%s · %s, shown by fingerprint only", plural(len(keys), "key"), plural(secrets, "secret")))
	if s.sel < len(keys) && keys[s.sel].Description != "" {
		foot = theme.Dim.Render(keys[s.sel].Key+" — ") + keys[s.sel].Description
	}
	return append(out, "", trunc(foot, w))
}

func (s *envScreen) flagsView(w int) []string {
	if s.flags == nil {
		return s.loadingOr(s.flagsErr, "flags", w)
	}
	fl := s.flags.Flags
	if len(fl) == 0 {
		return []string{"", theme.Dim.Render("No flags in "+s.name+" yet — ") + code("muster flag set NAME on --env "+s.name)}
	}
	nameW := 10
	for _, f := range fl {
		nameW = max(nameW, width(f.Name))
	}
	nameW = min(nameW, 24)
	stateW, typeW, srcW := 13, 7, 16
	descW := max(w-2-stateW-2-nameW-2-typeW-2-srcW-2, 0)
	out := []string{theme.Dim.Render("  " + fit("Value", stateW) + "  " + fit("Flag", nameW) + "  " + fit("Type", typeW) + "  " + fit("Source", srcW) + "  Description")}
	for i, f := range fl {
		var val string
		if on, ok := f.Bool(); ok {
			if on {
				val = s.env.mark("env:flagtog:"+f.Name, theme.OK.Render(theme.GlyphHealthy+" on "))
			} else {
				val = s.env.mark("env:flagtog:"+f.Name, theme.Dim.Render(theme.GlyphUnknown+" off"))
			}
		} else {
			val = theme.AccentFg.Render("= ") + theme.Base.Render(trunc(firstNonEmpty(f.Variant, engine.Display(f.Value)), stateW-2))
		}
		src := theme.Dim.Render(f.Source)
		if f.LocalOverride() {
			src = theme.AccentFg.Render("⚑ local override")
		}
		row := cursor(i, s.sel) + " " + fit(val, stateW) + "  " + fit(f.Name, nameW) + "  " + fit(theme.Dim.Render(f.Type), typeW) + "  " + fit(src, srcW)
		if descW > 6 {
			row += "  " + theme.Dim.Render(trunc(f.Description, descW))
		}
		out = append(out, s.env.mark(fmt.Sprintf("env:row:%d", i), fit(row, w)))
	}
	note := "space toggles a bool flag"
	if s.name != "local" {
		note += " (asks first outside local)"
	} else {
		note += " · L sets a local override (only on this computer)"
	}
	if s.sel < len(fl) {
		note = fl[s.sel].EnvVar + theme.Dim.Render(" · "+note)
	}
	return append(out, "", trunc(theme.Dim.Render(note), w))
}

func (s *envScreen) diffRows() []engine.EnvDiffKey {
	if s.diff == nil {
		return nil
	}
	var out []engine.EnvDiffKey
	for _, k := range s.diff.Keys {
		if k.Status == "same" && !s.showSame {
			continue
		}
		out = append(out, k)
	}
	return out
}

func (s *envScreen) diffView(w int) []string {
	other := s.compareWith()
	cmp := theme.Dim.Render("Compare with  ")
	for _, e := range s.envs() {
		if e == s.name {
			continue
		}
		cmp += s.env.mark("env:cmp:"+e, button(e, e == other)) + " "
	}
	out := []string{trunc(cmp, w)}
	if other == "" {
		return append(out, "", theme.Dim.Render("There's only one environment — nothing to compare with."))
	}
	if s.diff == nil {
		return append(out, s.loadingOr(s.diffErr, "the difference", w)...)
	}
	counts := map[string]int{}
	for _, k := range s.diff.Keys {
		counts[k.Status]++
	}
	var sum []string
	for _, st := range []string{"changed", "added", "removed", "unknown", "same"} {
		if n := counts[st]; n > 0 {
			word := st
			if st == "unknown" {
				word = "can't compare"
			}
			sum = append(sum, fmt.Sprintf("%d %s", n, word))
		}
	}
	out = append(out, "", spread(theme.Title.Render(s.diff.A)+theme.Dim.Render("  →  ")+theme.Title.Render(s.diff.B), theme.Dim.Render(strings.Join(sum, " · ")), w))
	for _, l := range s.diff.Locked {
		out = append(out, theme.Warning.Render(theme.GlyphWarn)+" "+theme.Dim.Render(engine.Display(l)))
	}
	rows := s.diffRows()
	keyW := 10
	for _, k := range rows {
		keyW = max(keyW, width(k.Key))
	}
	keyW = min(keyW, 28)
	valW := max((w-2-2-keyW-2-5)/2, 6)
	for i, k := range rows {
		var glyph string
		switch k.Status {
		case "added":
			glyph = theme.OK.Render("+")
		case "removed":
			glyph = theme.Err.Render("−")
		case "changed":
			glyph = theme.Warning.Render("~")
		case "same":
			glyph = theme.Dim.Render("=")
		default:
			glyph = theme.Dim.Render("?")
		}
		side := func(v any, present bool) string {
			if k.Secret {
				return theme.Dim.Render("‹secret›")
			}
			if v == nil {
				return theme.Dim.Render("—")
			}
			return theme.Base.Render(midTrunc(engine.Display(v), valW))
		}
		var change string
		switch {
		case k.Status == "unknown":
			change = theme.Dim.Render("can't decrypt to compare")
		case k.Secret && k.Status == "changed":
			change = theme.Dim.Render("‹secret› differs")
		case k.Secret:
			change = theme.Dim.Render("‹secret› " + k.Status)
		default:
			change = fit(side(k.A, k.Status != "added"), valW) + theme.Dim.Render("  →  ") + side(k.B, k.Status != "removed")
		}
		row := cursor(i, s.sel) + " " + glyph + " " + fit(k.Key, keyW) + "  " + change
		out = append(out, s.env.mark(fmt.Sprintf("env:row:%d", i), fit(row, w)))
	}
	if n := counts["same"]; n > 0 && !s.showSame {
		out = append(out, "", theme.Dim.Render(fmt.Sprintf("%s the same — s shows them", plural(n, "key"))))
	}
	if len(rows) == 0 && counts["same"] == 0 {
		out = append(out, "", theme.Dim.Render("Both environments are empty."))
	}
	return out
}

// histRows: this environment's events (and project-wide ones), newest first.
func (s *envScreen) histRows() []engine.EnvEvent {
	var out []engine.EnvEvent
	for i := len(s.hist) - 1; i >= 0; i-- {
		ev := s.hist[i]
		if ev.Env == "" || ev.Env == s.name {
			out = append(out, ev)
		}
	}
	return out
}

func parseEnvTS(ts string) time.Time {
	for _, l := range []string{time.RFC3339, "2006-01-02T15:04:05Z", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(l, ts); err == nil {
			return t.Local()
		}
	}
	return time.Time{}
}

func (s *envScreen) historyView(w int) []string {
	if !s.histOK {
		return s.loadingOr(nil, "the history", w)
	}
	if s.histErr != nil {
		return s.loadingOr(s.histErr, "the history", w)
	}
	rows := s.histRows()
	if len(rows) == 0 {
		return []string{"", theme.Dim.Render("No changes to " + s.name + " yet.")}
	}
	var out []string
	for i, ev := range rows {
		when := ev.TS
		if t := parseEnvTS(ev.TS); !t.IsZero() {
			when = t.Format("Jan 2 15:04")
		}
		action := strings.ReplaceAll(ev.Action, "_", " ")
		head := cursor(i, s.sel) + " " + theme.Dim.Render(fit(when, 13)) + "  " + fit(ev.Actor, 10) + "  " + theme.Base.Render(action)
		if len(ev.Envs) > 0 {
			head += theme.Dim.Render("  " + strings.Join(ev.Envs, ", "))
		}
		if ev.GitSHA != "" {
			head += theme.Dim.Render("  " + shortSHA(ev.GitSHA))
		}
		out = append(out, s.env.mark(fmt.Sprintf("env:row:%d", i), trunc(head, w)))
		if ev.Message != "" {
			out = append(out, "    "+theme.Dim.Render("“"+trunc(ev.Message, w-8)+"”"))
		}
		for _, c := range ev.Changes {
			line := "    " + theme.Dim.Render(fit(c.Op, 7)) + fit(c.Key, 22) + " "
			before, after := engine.Display(c.Before), engine.Display(c.After)
			if c.Kind == "secret" {
				// Fingerprints only; a secret without one still never shows a value.
				if _, ok := c.Before.(map[string]any); !ok && c.Before != nil {
					before = "‹secret›"
				}
				if _, ok := c.After.(map[string]any); !ok && c.After != nil {
					after = "‹secret›"
				}
			}
			switch {
			case c.Before == nil && c.After != nil:
				line += theme.OK.Render(midTrunc(after, 40))
			case c.After == nil && c.Before != nil:
				line += theme.Err.Render(midTrunc(before, 40))
			default:
				line += theme.Dim.Render(midTrunc(before, 32)) + theme.Dim.Render(" → ") + theme.Base.Render(midTrunc(after, 32))
			}
			out = append(out, trunc(line, w))
		}
	}
	return out
}

func (s *envScreen) checkView(w int) []string {
	if s.check == nil {
		return s.loadingOr(s.checkErr, "the check", w)
	}
	c := s.check
	var out []string
	out = append(out, "")
	if c.OK {
		out = append(out, theme.OK.Render(theme.GlyphOK)+"  "+theme.Title.Render(c.Env+" passes muster env check"))
	} else {
		out = append(out, theme.Err.Render(theme.GlyphFail)+"  "+theme.Title.Render(fmt.Sprintf("%s has %s", c.Env, plural(len(c.Errors), "problem"))))
	}
	sub := "secrets decrypted and verified"
	if !c.Decrypted {
		sub = "secrets not decrypted (no key on this computer) — only their shape was checked"
	}
	out = append(out, "   "+theme.Dim.Render(sub), "")
	issue := func(glyph string, is engine.EnvIssue) string {
		code := strings.ReplaceAll(is.Code, "_", " ")
		return trunc("   "+glyph+" "+fit(theme.Dim.Render(code), 16)+is.Message, w)
	}
	for _, e := range c.Errors {
		out = append(out, issue(theme.Err.Render(theme.GlyphFail), e))
	}
	for _, e := range c.Warnings {
		out = append(out, issue(theme.Warning.Render(theme.GlyphWarn), e))
	}
	if len(c.Errors)+len(c.Warnings) == 0 {
		out = append(out, theme.Dim.Render("   No errors or warnings."))
	}
	out = append(out, "", theme.Dim.Render("   CI runs the same check: ")+code("muster env check --env "+c.Env))
	return out
}

// Status: the environment, and how its check went when known.
func (s *envScreen) Status() string {
	if s.name == "" {
		return ""
	}
	st := theme.Dim.Render(s.name)
	if c := s.check; c != nil {
		if c.OK {
			st += theme.Dim.Render(" · ") + theme.OK.Render(theme.GlyphOK+" check passed")
		} else {
			st += theme.Dim.Render(" · ") + theme.Err.Render(theme.GlyphFail+" "+plural(len(c.Errors), "problem"))
		}
	}
	return st
}

func (s *envScreen) Hint() string { return "" }

func (s *envScreen) Footer() []KeyHelp {
	if !s.capable() {
		return []KeyHelp{{"esc", "back"}}
	}
	envK := KeyHelp{"e", "environment"}
	tabK := KeyHelp{"tab", "section"}
	switch s.tab {
	case envTabFlags:
		out := []KeyHelp{{"space", "toggle"}}
		if s.name == "local" {
			out = append(out, KeyHelp{"L", "local override"})
		}
		return append(out, envK, tabK, KeyHelp{"r", "refresh"})
	case envTabDiff:
		return []KeyHelp{{"b", "compare with"}, {"s", "show same"}, envK, tabK}
	case envTabCheck:
		return []KeyHelp{{"r", "run again"}, envK, tabK}
	}
	return []KeyHelp{envK, tabK, {"r", "refresh"}}
}

func (s *envScreen) Keys() []KeyHelp {
	return []KeyHelp{{"tab / 1-5", "keys · flags · diff · history · check"}, {"e / E", "next / previous environment"},
		{"space", "toggle a bool flag (asks first outside local)"}, {"L", "toggle a local override (local only)"},
		{"b", "diff: compare with another environment"}, {"s", "diff: show keys that are the same"}, {"r", "read again"}}
}

// toggleFlagFlow flips a bool flag: right away in local (or for a local
// override), after a confirm anywhere else.
func toggleFlagFlow(env *Env, name, envName string, local bool) tea.Cmd {
	if c := needEnvFlags(env, "flag toggle"); c != nil {
		return c
	}
	eng := env.Eng()
	if eng == nil {
		return nil
	}
	var cur *engine.Flag
	if fl := env.State.Flags; fl != nil && (envName == "" || fl.Env == envName) {
		for i := range fl.Flags {
			if fl.Flags[i].Name == name {
				cur = &fl.Flags[i]
			}
		}
		if envName == "" {
			envName = fl.Env
		}
	}
	if cur != nil {
		if _, ok := cur.Bool(); !ok {
			return toast(lvlInfo, name+" isn't a bool flag — set it with muster flag set "+name+" <value> --env "+envName)
		}
	}
	run := func() tea.Cmd {
		_, cmd := env.Tasks.Run("toggling "+name, "", false, func(ctx context.Context) tea.Msg {
			out, err := eng.FlagToggle(ctx, name, envName, local)
			return flagToggledMsg{name: name, env: envName, out: out, local: local, err: err}
		})
		return cmd
	}
	runCmd := func() tea.Msg { return execTaskMsg{run} }
	if local || envName == "" || envName == "local" {
		return runCmd
	}
	verb := "Toggle " + name
	yes := "Toggle"
	if cur != nil {
		if on, _ := cur.Bool(); on {
			verb, yes = "Turn "+name+" off", "Turn off"
		} else {
			verb, yes = "Turn "+name+" on", "Turn on"
		}
	}
	envVar := "MUSTER_FLAG_" + strings.ToUpper(name)
	if cur != nil && cur.EnvVar != "" {
		envVar = cur.EnvVar
	}
	return func() tea.Msg {
		return confirmMsg{
			title: verb + " in " + envName + "?",
			body: []string{"Runs muster flag toggle " + name + " --env " + envName + " (a committed change in .muster/env).",
				"Apps read it as " + envVar + " the next time they start or reload their flags."},
			yes:   yes,
			onYes: runCmd,
		}
	}
}

// execTaskMsg starts a task from a command produced outside Update (the
// task must be registered on the UI goroutine).
type execTaskMsg struct{ start func() tea.Cmd }

// needEnvFlags refuses when the CLI has no muster env / muster flag.
func needEnvFlags(env *Env, feature string) tea.Cmd {
	c := env.State.Caps
	if env.Engine == nil || !c.RootHelpKnown || c.EnvFlags {
		return nil
	}
	return toast(lvlWarn, "`"+feature+"` needs muster "+engine.RolloutsVersion+" — run muster update")
}

// flagNames lists the flags we know of (for the palette), sorted.
func flagNames(fl *engine.FlagList) []engine.Flag {
	if fl == nil {
		return nil
	}
	out := append([]engine.Flag{}, fl.Flags...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
