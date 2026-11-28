package tui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Muster-dev/muster-tui/internal/engine"
	"github.com/Muster-dev/muster-tui/internal/theme"
	tea "github.com/charmbracelet/bubbletea"
)

// rolloutAction is something to start on the rollout screen.
type rolloutAction struct {
	kind string // promote, abort, watch
	opt  engine.PromoteOptions
}

// rolloutRunMsg opens svc's rollout screen and starts action there.
type rolloutRunMsg struct {
	svc    string
	action rolloutAction
}

type (
	rolloutEventMsg struct{ ev engine.DeployEvent }
	rolloutExitMsg  struct{ err error }
	// rolloutAnimMsg moves the drawn traffic bars toward their real value.
	rolloutAnimMsg struct{ key string }
)

// rolloutScreen: one service's rollout as a card (or every service's when
// svc is ""), with promote / abort / watch. Promote and abort stream their
// events into an activity list and keep running if you leave the screen.
type rolloutScreen struct {
	env      *Env
	svc      string
	sel      int
	loadID   int
	loadErr  error
	loading  bool
	runID    int
	running  string // promote / abort while its stream runs
	watchID  int
	watching bool
	pending  *rolloutAction
	activity []string
	result   string
	resLvl   int
	shown    map[string]float64 // drawn candidate share per service
	animOn   bool
}

func newRolloutScreen(env *Env, svc string, then *rolloutAction) *rolloutScreen {
	return &rolloutScreen{env: env, svc: svc, pending: then, shown: map[string]float64{}}
}

func (s *rolloutScreen) Key() string {
	if s.svc == "" {
		return "rollout"
	}
	return "rollout:" + s.svc
}

func (s *rolloutScreen) Title() string {
	if s.svc == "" {
		return "Rollouts"
	}
	return s.svc + " › Rollout"
}

// Persistent: a promote or abort keeps running when you look elsewhere.
func (s *rolloutScreen) Persistent() bool { return s.running != "" }

func (s *rolloutScreen) Close() {
	s.env.Tasks.CancelOwner(s.Key())
}

// capable reports whether the CLI has rollouts (unknown counts as yes; the
// CLI answers for itself).
func (s *rolloutScreen) capable() bool {
	c := s.env.State.Caps
	return !c.RootHelpKnown || c.Rollouts
}

func (s *rolloutScreen) Init() tea.Cmd {
	if !s.capable() || s.env.Eng() == nil {
		return nil
	}
	cmds := []tea.Cmd{s.load()}
	if a := s.pending; a != nil {
		s.pending = nil
		cmds = append(cmds, s.start(*a))
	}
	return tea.Batch(cmds...)
}

func (s *rolloutScreen) load() tea.Cmd {
	eng := s.env.Eng()
	if eng == nil || s.env.Tasks.Running(s.loadID) {
		return nil
	}
	var svcs []string
	if s.svc != "" {
		svcs = []string{s.svc}
	}
	s.loading = true
	id, cmd := s.env.Tasks.Run("reading rollouts", s.Key(), false, func(ctx context.Context) tea.Msg {
		r, err := eng.RolloutStatus(ctx, svcs...)
		return rolloutStatusMsg{r, err}
	})
	s.loadID = id
	return cmd
}

// pipeRollout turns a promote/abort/watch stream into messages: rollout_state
// lines update shared state, the rest are activity.
func pipeRollout(st *engine.DeployStream, svc string) <-chan tea.Msg {
	out := make(chan tea.Msg, 32)
	go func() {
		defer close(out)
		for ev := range st.C {
			if ev.Event == "rollout_state" {
				if ro := ev.RolloutOf(); ro != nil {
					out <- rolloutUpdateMsg{svc: firstNonEmpty(ev.Service, svc), ro: ro}
				}
				continue
			}
			out <- rolloutEventMsg{ev}
		}
		out <- rolloutExitMsg{st.Wait()}
	}()
	return out
}

// start runs promote, abort or watch for the selected service.
func (s *rolloutScreen) start(a rolloutAction) tea.Cmd {
	eng := s.env.Eng()
	svc := s.cur()
	if eng == nil || svc == "" {
		return nil
	}
	switch a.kind {
	case "watch":
		if s.watching {
			return nil
		}
		s.watching = true
		id, cmd := s.env.Tasks.Stream("watching "+svc, s.Key(), false, func(ctx context.Context) (<-chan tea.Msg, error) {
			st, err := eng.RolloutWatch(ctx, svc, 0)
			if err != nil {
				return nil, err
			}
			return pipeRollout(st, svc), nil
		})
		s.watchID = id
		return cmd
	case "promote", "abort":
		if s.running != "" {
			return toast(lvlWarn, "A "+s.running+" of "+svc+" is still running")
		}
		s.running = a.kind
		s.result, s.activity = "", nil
		verb := "promoting "
		if a.kind == "abort" {
			verb = "aborting "
		}
		opt := a.opt
		id, cmd := s.env.Tasks.Stream(verb+svc, s.Key(), false, func(ctx context.Context) (<-chan tea.Msg, error) {
			var st *engine.DeployStream
			var err error
			if a.kind == "abort" {
				st, err = eng.AbortRollout(ctx, svc)
			} else {
				st, err = eng.Promote(ctx, svc, opt)
			}
			if err != nil {
				return nil, err
			}
			return pipeRollout(st, svc), nil
		})
		s.runID = id
		return cmd
	}
	return nil
}

// svcs are the services shown: the one, or every service (rolling ones
// first).
func (s *rolloutScreen) svcs() []string {
	if s.svc != "" {
		return []string{s.svc}
	}
	st := s.env.State
	out := st.Rollouts()
	for _, k := range st.ServiceKeys() {
		if !st.Svc(k).Rollout.InProgress() {
			out = append(out, k)
		}
	}
	return out
}

func (s *rolloutScreen) cur() string {
	l := s.svcs()
	if len(l) == 0 {
		return ""
	}
	return l[clamp(s.sel, 0, len(l)-1)]
}

func (s *rolloutScreen) Update(msg tea.Msg) (Screen, tea.Cmd) {
	switch m := msg.(type) {
	case TaskMsg:
		switch m.ID {
		case s.loadID:
			if r, ok := m.Msg.(rolloutStatusMsg); ok {
				s.loadErr = r.err
				return s, s.animate()
			}
		case s.watchID:
			switch in := m.Msg.(type) {
			case rolloutUpdateMsg:
				return s, s.animate()
			case rolloutExitMsg:
				if in.err != nil {
					s.note(lvlErr, theme.Err.Render(theme.GlyphFail)+" watch stopped: "+errText(in.err))
				}
			case taskErrMsg:
				s.note(lvlErr, theme.Err.Render(theme.GlyphFail)+" "+errText(in.Err))
			}
		case s.runID:
			switch in := m.Msg.(type) {
			case rolloutEventMsg:
				s.apply(in.ev)
				return s, s.animate()
			case rolloutExitMsg:
				if in.err != nil && s.result == "" {
					s.result, s.resLvl = errText(in.err), lvlErr
				}
			case taskErrMsg:
				s.result, s.resLvl = errText(in.Err), lvlErr
			}
		}
	case TaskEndedMsg:
		switch m.ID {
		case s.loadID:
			s.loading = false
		case s.watchID:
			if s.watching {
				s.watching = false
				if !m.Canceled {
					s.activity = append(s.activity, theme.Dim.Render("watch ended — no rollout in progress"))
				}
			}
		case s.runID:
			if s.running != "" {
				what := s.running
				s.running = ""
				var cmds []tea.Cmd
				if s.env.Active != s.Key() && s.result != "" {
					cmds = append(cmds, toast(s.resLvl, s.cur()+": "+stripANSI(s.result)))
				}
				_ = what
				return s, tea.Batch(append(cmds, refresh("status"), refresh("history"), s.load())...)
			}
		}
	case rolloutAnimMsg:
		if m.key == s.Key() {
			return s, s.step()
		}
	}
	return s, nil
}

func (s *rolloutScreen) note(lvl int, text string) {
	s.activity = append(s.activity, text)
	if lvl == lvlErr {
		s.result, s.resLvl = stripANSI(text), lvl
	}
}

// apply folds one promote/abort event into the card and the activity list.
func (s *rolloutScreen) apply(ev engine.DeployEvent) {
	svc := firstNonEmpty(ev.Service, s.cur())
	ss := s.env.State.Svc(svc)
	ro := ss.Rollout
	add := func(x string) { s.activity = append(s.activity, x) }
	switch ev.Event {
	case "rollout_step":
		if ro != nil {
			ro.Step, ro.TotalSteps, ro.Weight = ev.Step, max(ev.TotalSteps, ro.TotalSteps), ev.Weight
			ro.ElapsedSeconds, ss.RolloutAt = ev.ElapsedSeconds, s.env.Now()
			switch ev.Status {
			case "paused", "awaiting_promotion":
				ro.State = ev.Status
			default:
				ro.State = "progressing"
			}
		}
		switch ev.Status {
		case "paused":
			add(theme.AccentFg.Render("‖") + fmt.Sprintf(" paused at %s — step %d of %d", pct(ev.Weight), ev.Step, ev.TotalSteps))
		case "awaiting_promotion":
			add(theme.AccentFg.Render("‖") + " preview ready — waiting for promote")
		default:
			add(theme.AccentFg.Render("→") + fmt.Sprintf(" step %d of %d · %s", ev.Step, ev.TotalSteps, pct(ev.Weight)))
		}
	case "traffic_shift":
		if ro != nil {
			ro.Weight, ro.EffectiveWeight = ev.CandidateWeight, ev.EffectiveCandidateWeight
			if ev.EffectiveCandidateWeight == 0 && ev.CandidateWeight > 0 && ev.Mechanism != "replicas" {
				ro.EffectiveWeight = ev.CandidateWeight
			}
			for i := range ro.Versions {
				t := &ro.Versions[i]
				w, e := ev.CandidateWeight, ro.EffectiveWeight
				if t.Role == "stable" {
					w, e = ev.StableWeight, 100-ro.EffectiveWeight
				}
				t.Weight, t.EffectiveWeight = &w, &e
			}
		}
		add(theme.AccentFg.Render("⇄") + fmt.Sprintf(" traffic: %s %s · %s %s",
			firstNonEmpty(ev.CandidateVersion, "new"), pct(ev.CandidateWeight), firstNonEmpty(ev.StableVersion, "stable"), pct(ev.StableWeight)))
	case "analysis":
		if ro != nil {
			ro.LastAnalysis = &engine.RolloutAnalysis{Status: ev.Status, Checks: ev.Checks, CheckedAt: s.env.Now().Format(time.RFC3339)}
		}
		var names, failed []string
		for _, c := range ev.Checks {
			names = append(names, c.Name)
			if !c.OK {
				failed = append(failed, c.Name+firstNonEmpty(" — "+c.Detail, ""))
			}
		}
		if ev.Status == "pass" {
			add(theme.OK.Render(theme.GlyphOK) + " checks passed" + theme.Dim.Render(" ("+strings.Join(names, ", ")+")"))
		} else {
			add(theme.Err.Render(theme.GlyphFail) + " check failed: " + strings.Join(failed, "; ") +
				theme.Dim.Render(fmt.Sprintf(" (%d of %d allowed)", ev.ConsecutiveFailures, ev.MaxFailures)))
		}
	case "promoted":
		ss.Rollout = nil
		ss.Version, ss.Image = firstNonEmpty(ev.Version, ss.Version), firstNonEmpty(ev.Image, ss.Image)
		add(theme.OK.Render(theme.GlyphOK) + " promoted " + ev.Version + theme.Dim.Render(" — "+firstNonEmpty(ev.PreviousVersion, "the old version")+" retired"))
		s.result, s.resLvl = "Promoted "+ev.Version+" — it now serves all traffic", lvlOK
	case "aborted":
		ss.Rollout = nil
		if ev.RestoredVersion != "" {
			ss.Version = ev.RestoredVersion
		}
		why := strings.ReplaceAll(firstNonEmpty(ev.Reason, "aborted"), "_", " ")
		add(theme.Warning.Render(theme.GlyphWarn) + " aborted (" + why + ")" + theme.Dim.Render(firstNonEmpty(" — "+ev.Detail, "")))
		s.result, s.resLvl = "Aborted — back on "+firstNonEmpty(ev.RestoredVersion, "the stable version"), lvlWarn
	case "done":
		switch ev.Status {
		case "paused":
			at := ""
			if ro != nil {
				at = " at " + pct(ro.Weight)
			}
			s.result, s.resLvl = "Paused"+at+" — press p to promote the next step", lvlOK
		case "promoted":
			if s.result == "" {
				s.result, s.resLvl = "Promoted — the new version serves all traffic", lvlOK
			}
		case "aborted":
			if s.result == "" {
				s.result, s.resLvl = "Aborted — traffic is back on the stable version", lvlWarn
			}
		case "degraded":
			s.result, s.resLvl = "Degraded — a check failed; abort, or fix it and promote", lvlErr
		case "failed":
			s.result, s.resLvl = "The "+firstNonEmpty(ev.Action, s.running)+" failed", lvlErr
		}
	case "error":
		s.result, s.resLvl = firstNonEmpty(ev.Message, ev.Status, ev.Reason), lvlErr
	case "log", "output", "stderr":
		if t := strings.TrimSpace(ev.Line); t != "" && !strings.HasPrefix(t, "{") {
			add(theme.Dim.Render(trunc(t, 200)))
		}
	}
	if len(s.activity) > 200 {
		s.activity = s.activity[len(s.activity)-200:]
	}
}

// animate starts moving the drawn bars when a share changed.
func (s *rolloutScreen) animate() tea.Cmd {
	moving := false
	for _, k := range s.svcs() {
		ro := s.env.State.Svc(k).Rollout
		if ro == nil {
			delete(s.shown, k)
			continue
		}
		target := candidateShare(ro)
		cur, ok := s.shown[k]
		if !ok || theme.Static {
			s.shown[k] = target
			continue
		}
		if math.Abs(cur-target) > 0.5 {
			moving = true
		}
	}
	if !moving || s.animOn {
		return nil
	}
	s.animOn = true
	return s.tick()
}

func (s *rolloutScreen) tick() tea.Cmd {
	key := s.Key()
	return tea.Tick(40*time.Millisecond, func(time.Time) tea.Msg { return rolloutAnimMsg{key} })
}

// step eases every bar a third of the way to its value.
func (s *rolloutScreen) step() tea.Cmd {
	moving := false
	for k, cur := range s.shown {
		ro := s.env.State.Svc(k).Rollout
		if ro == nil {
			continue
		}
		target := candidateShare(ro)
		d := target - cur
		if math.Abs(d) <= 0.5 {
			s.shown[k] = target
			continue
		}
		s.shown[k] = cur + d*0.3
		moving = true
	}
	if !moving {
		s.animOn = false
		return nil
	}
	return s.tick()
}

func (s *rolloutScreen) HandleKey(k tea.KeyMsg) (Screen, tea.Cmd, bool) {
	if !s.capable() {
		return s, nil, false
	}
	svc := s.cur()
	switch k.String() {
	case "j", "down":
		s.sel = clamp(s.sel+1, 0, len(s.svcs())-1)
	case "k", "up":
		s.sel = clamp(s.sel-1, 0, len(s.svcs())-1)
	case "p":
		return s, promoteFlow(s.env, svc), true
	case "a":
		return s, abortFlow(s.env, svc), true
	case "w":
		if s.watching {
			s.env.Tasks.Cancel(s.watchID)
			s.watching = false
			return s, nil, true
		}
		return s, s.start(rolloutAction{kind: "watch"}), true
	case "r":
		return s, tea.Batch(s.load(), refresh("status")), true
	case "d":
		return s, runLine("deploy " + svc), true
	case "enter":
		if s.svc == "" && svc != "" {
			return s, nav(newRolloutScreen(s.env, svc, nil)), true
		}
		return s, nil, false
	default:
		return s, nil, false
	}
	return s, nil, true
}

func (s *rolloutScreen) Click(id string, double bool) (Screen, tea.Cmd, bool) {
	if arg, ok := zoneArg(id, "ro:svc:"); ok {
		for i, k := range s.svcs() {
			if k == arg {
				if i == s.sel || double {
					return s, nav(newRolloutScreen(s.env, k, nil)), true
				}
				s.sel = i
				return s, nil, true
			}
		}
	}
	return s, nil, false
}

// cardFor renders a service's rollout card lines in w cells (unpainted).
func (s *rolloutScreen) cardFor(svc string, w int, compact bool) []string {
	ss := s.env.State.Svc(svc)
	now := s.env.Now()
	if ro := ss.Rollout; ro.InProgress() {
		share := -1.0
		if v, ok := s.shown[svc]; ok {
			share = v
		}
		return rolloutCard{ro: ro, at: ss.RolloutAt, now: now, spin: s.env.Spin(), share: share, compact: compact, hints: s.env.hints}.lines(w)
	}
	if ro := ss.Idle; ro != nil && len(ro.Versions) > 0 {
		return rolloutCard{ro: ro, now: now, spin: s.env.Spin()}.lines(w)
	}
	head := theme.Title.Render(strategyLabel(ss.Strategy)) + theme.Dim.Render(" · idle")
	out := []string{head}
	if v := idleVersion(ss); v != "" {
		out = append(out, "", "  "+v)
	}
	return out
}

func (s *rolloutScreen) View(w, h int) string {
	if !s.capable() {
		return needsUpdateCard("Rollouts", "promote, abort and rollout status", w, h)
	}
	st := s.env.State
	cw := min(w, 88)
	var lines []string
	add := func(x ...string) { lines = append(lines, x...) }
	add("")
	if s.svc != "" {
		if st.Project == nil || !st.Project.HasService(s.svc) {
			return block([]string{"", theme.Dim.Render("This service is no longer in muster.json.")}, w, h)
		}
		ss := st.Svc(s.svc)
		if !ss.Rollout.InProgress() && ss.Idle == nil && s.loading {
			add(theme.AccentFg.Render(s.env.Spin()) + theme.Dim.Render(" Reading the rollout…"))
			return block(lines, w, h)
		}
		compact := h < 30
		box := panel(s.cardFor(s.svc, cw-6, compact), cw, 3, 1)
		add(box...)
		if !ss.Rollout.InProgress() {
			add("", theme.Dim.Render("No rollout in progress."))
			if ss.Strategy == "canary" || ss.Strategy == "blue-green" {
				add(theme.Dim.Render("The next ") + code("deploy "+s.svc) + theme.Dim.Render(" starts a "+strings.ToLower(strategyLabel(ss.Strategy))+" rollout."))
			}
		}
	} else {
		keys := s.svcs()
		s.sel = clamp(s.sel, 0, max(len(keys)-1, 0))
		nameW := 6
		for _, k := range keys {
			nameW = max(nameW, width(k))
		}
		nameW = min(nameW, 16)
		active := st.Rollouts()
		if len(active) == 0 {
			add(theme.Dim.Render("No rollouts in progress."), "")
		}
		for i, k := range keys {
			ss := st.Svc(k)
			cur := " "
			if i == s.sel {
				cur = theme.AccentFg.Render(theme.GlyphCursor)
			}
			if ss.Rollout.InProgress() {
				add(s.env.mark("ro:svc:"+k, cur+" "+theme.Base.Render(k)))
				add(panel(s.cardFor(k, cw-6, len(active) > 1 || h < 30), cw, 3, 0)...)
				add("")
				continue
			}
			v := idleVersion(ss)
			if v == "" {
				v = theme.Dim.Render("—")
			}
			add(s.env.mark("ro:svc:"+k, trunc(cur+" "+fit(k, nameW)+"  "+v, cw)))
		}
	}
	// What the last promote/abort did.
	if len(s.activity) > 0 || s.result != "" || s.running != "" {
		add("", section("Activity"))
		room := max(h-len(lines)-3, 1)
		for _, a := range tail(s.activity, room) {
			add("  " + trunc(a, cw-2))
		}
		switch {
		case s.running != "":
			add("  " + theme.AccentFg.Render(s.env.Spin()) + theme.Dim.Render(" "+s.running+" running…"))
		case s.result != "":
			glyph := theme.OK.Render(theme.GlyphOK)
			switch s.resLvl {
			case lvlWarn:
				glyph = theme.Warning.Render(theme.GlyphWarn)
			case lvlErr:
				glyph = theme.Err.Render(theme.GlyphFail)
			}
			add("  " + glyph + " " + trunc(s.result, cw-4))
		}
	}
	return block(column(lines, cw, w), w, h)
}

// Status: watching / promoting, on the right of the header.
func (s *rolloutScreen) Status() string {
	switch {
	case s.running != "":
		return theme.AccentFg.Render(s.env.Spin() + " " + s.running + " running")
	case s.watching:
		return theme.OK.Render(theme.GlyphHealthy) + theme.Dim.Render(" watching")
	case s.loading:
		return theme.AccentFg.Render(s.env.Spin()) + theme.Dim.Render(" reading")
	}
	return ""
}

func (s *rolloutScreen) Hint() string { return "" }

func (s *rolloutScreen) Footer() []KeyHelp {
	if !s.capable() {
		return []KeyHelp{{"esc", "back"}}
	}
	w := KeyHelp{"w", "watch"}
	if s.watching {
		w = KeyHelp{"w", "stop watching"}
	}
	ro := s.env.State.Svc(s.cur()).Rollout
	if ro.Promotable() {
		return []KeyHelp{{"p", "promote"}, {"a", "abort"}, w, {"r", "refresh"}}
	}
	if ro.InProgress() {
		return []KeyHelp{w, {"r", "refresh"}}
	}
	out := []KeyHelp{{"d", "deploy"}, {"r", "refresh"}}
	if s.svc == "" {
		out = append([]KeyHelp{{"enter", "open"}}, out...)
	}
	return out
}

func (s *rolloutScreen) Keys() []KeyHelp {
	return []KeyHelp{{"p", "promote (next step or full)"}, {"a", "abort: traffic back to stable"}, {"w", "watch live (rollout status --watch)"},
		{"r", "read the rollout again"}, {"d", "deploy"}, {"j / k", "select a service (all rollouts)"}}
}

// needsUpdateCard explains that the installed CLI predates a feature.
func needsUpdateCard(what, detail string, w, h int) string {
	return card{
		icon:     theme.Warning.Render(theme.GlyphWarn),
		headline: what + " need muster " + engine.RolloutsVersion,
		sub:      "Your muster CLI doesn't have " + detail + " yet.",
		body:     []string{"Update it, then come back here:", "", "  " + code("muster update")},
	}.view(w, h)
}

// promoteFlow asks how far to promote svc's rollout, then runs it on the
// rollout screen.
func promoteFlow(env *Env, svc string) tea.Cmd {
	if c := needRollouts(env, "promote"); c != nil {
		return c
	}
	ro := env.State.Svc(svc).Rollout
	run := func(opt engine.PromoteOptions) tea.Cmd {
		return func() tea.Msg { return rolloutRunMsg{svc: svc, action: rolloutAction{kind: "promote", opt: opt}} }
	}
	if !ro.InProgress() {
		return toast(lvlInfo, "No rollout in progress for "+svc+" — deploy it to start one")
	}
	if !ro.Promotable() {
		return toast(lvlInfo, svc+" is in a rolling update — it finishes on its own (w watches it)")
	}
	cand, stable := ro.Candidate(), ro.Stable()
	newV, oldV := "the new version", "the stable version"
	if cand != nil && cand.Version != "" {
		newV = cand.Version
	}
	if stable != nil && stable.Version != "" {
		oldV = stable.Version
	}
	if ro.Strategy == "blue-green" {
		to := ""
		if cand != nil && cand.Track != "" {
			to = " (" + cand.Track + ")"
		}
		return func() tea.Msg {
			return confirmMsg{
				title: "Promote " + svc + "?",
				body: []string{"Switches the Service selector: all traffic goes to " + newV + to + ".",
					oldV + " stays up, so a rollback flips straight back."},
				yes:   "Switch traffic",
				onYes: run(engine.PromoteOptions{}),
			}
		}
	}
	next := "the next step"
	if g := ro.NextGate; g != nil && g.NextWeight != nil {
		next = pct(*g.NextWeight)
	}
	body := fmt.Sprintf("%s serves %s of traffic now", newV, pct(ro.EffectiveWeight))
	if math.Abs(ro.Weight-ro.EffectiveWeight) >= 0.5 {
		body += " (target " + pct(ro.Weight) + ")"
	}
	return func() tea.Msg {
		return choiceMsg{
			title: "Promote " + svc + "?",
			body:  []string{body + "."},
			opts: []choiceOpt{
				{label: "Next step", desc: "to " + next + ", then pause", cmd: run(engine.PromoteOptions{})},
				{label: "Full rollout", desc: "straight to 100% — " + newV + " replaces " + oldV, cmd: run(engine.PromoteOptions{Full: true})},
			},
		}
	}
}

// abortFlow confirms (in red) and aborts svc's rollout.
func abortFlow(env *Env, svc string) tea.Cmd {
	if c := needRollouts(env, "abort"); c != nil {
		return c
	}
	ro := env.State.Svc(svc).Rollout
	if !ro.Promotable() {
		if ro.InProgress() {
			return toast(lvlInfo, svc+" is in a rolling update — roll it back with rollback "+svc)
		}
		return toast(lvlInfo, "No rollout in progress for "+svc)
	}
	newV, oldV := "the new version", "the stable version"
	if c := ro.Candidate(); c != nil && c.Version != "" {
		newV = c.Version
	}
	if st := ro.Stable(); st != nil && st.Version != "" {
		oldV = st.Version
	}
	return func() tea.Msg {
		return confirmMsg{
			title:  "Abort the rollout of " + svc + "?",
			body:   []string{"All traffic goes back to " + oldV + " and " + newV + " scales to zero.", "A new deploy starts the rollout over."},
			yes:    "Abort rollout",
			danger: true,
			onYes: func() tea.Msg {
				return rolloutRunMsg{svc: svc, action: rolloutAction{kind: "abort"}}
			},
		}
	}
}

// needRollouts refuses when the CLI has no rollouts.
func needRollouts(env *Env, feature string) tea.Cmd {
	c := env.State.Caps
	if env.Engine == nil || !c.RootHelpKnown || c.Rollouts {
		return nil
	}
	return toast(lvlWarn, "`"+feature+"` needs muster "+engine.RolloutsVersion+" — run muster update")
}
