package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Muster-dev/muster-tui/internal/engine"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/golden"
	"github.com/charmbracelet/x/exp/teatest"
)

// v08 fixtures (docs/ENGINE-API.md shapes), shared with the engine tests.
const v08 = "../engine/testdata/v08"

// deps08 runs the muster 0.8 fake CLI (rollouts, env, flags).
func deps08(t *testing.T, rollout string, env ...string) Deps {
	t.Helper()
	d := baseDeps(t)
	bin, _ := filepath.Abs("../engine/testdata/fake-muster-08")
	d.Engine.Bin = bin
	d.Engine.Env = append([]string{"FAKE_ROLLOUT=" + rollout}, env...)
	d.CLIVersion = "v0.7.3"
	return d
}

func readFixture[T any](t *testing.T, name string) T {
	t.Helper()
	var v T
	b, err := os.ReadFile(filepath.Join(v08, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(name, err)
	}
	return v
}

// status08 is status --json for a rollout scenario, plus the v0.8 history.
func status08(t *testing.T, rollout string) []tea.Msg {
	r := readFixture[engine.StatusResult](t, "status-"+rollout+".json")
	h := readFixture[[]engine.HistoryEvent](t, "history.json")
	return []tea.Msg{statusMsg{r: r}, historyMsg{evs: h}, rootHelp(true)}
}

// rootHelp is `muster --help` from a CLI with (or without) rollouts and env.
func rootHelp(new bool) rootHelpMsg {
	h := "Usage: muster <command>\n  setup       Guided setup wizard\n  deploy      Deploy services\n"
	if new {
		h += "  rollout     Rollout status\n  promote     Continue a paused rollout\n  abort       Stop a rollout\n  env         Config + secrets\n  flag        Feature flags\n"
	}
	return rootHelpMsg{out: h}
}

var rolloutSizes = []struct{ w, h int }{{80, 24}, {160, 45}}

func rolloutScenarios(t *testing.T) []scenario {
	return []scenario{
		{
			name:  "rollout-canary-paused",
			deps:  func(t *testing.T) Deps { return deps08(t, "canary") },
			send:  append(status08(t, "canary"), runLineMsg{"rollout api"}),
			until: []string{"paused at 25%", "target 25%", "promote to 50%"},
		},
		{
			name:  "rollout-bluegreen-preview",
			deps:  func(t *testing.T) Deps { return deps08(t, "bluegreen") },
			send:  append(status08(t, "bluegreen"), runLineMsg{"rollout api"}),
			until: []string{"preview ready", "acme-api-preview", "Preview · green"},
		},
		{
			name:  "rollout-rolling",
			deps:  func(t *testing.T) Deps { return deps08(t, "rolling") },
			send:  append(status08(t, "rolling"), runLineMsg{"open api"}),
			until: []string{"Rolling update", "2 of 3 new pods ready", "rs-"},
		},
		{
			name:  "rollout-idle",
			deps:  func(t *testing.T) Deps { return deps08(t, "idle") },
			send:  append(status08(t, "idle"), runLineMsg{"open api"}),
			until: []string{"Version", "v1.4.1", "rev 13"},
		},
		{
			name:  "dashboard-rollout",
			deps:  func(t *testing.T) Deps { return deps08(t, "canary") },
			send:  status08(t, "canary"),
			until: []string{"Rollouts", "paused at 25%", "v1.4.2"},
		},
		{
			name:  "deploy-canary-paused",
			deps:  func(t *testing.T) Deps { d := deps08(t, "canary", "FAKE_SCENARIO=canary"); return d },
			send:  append(status08(t, "idle"), runLineMsg{"deploy api"}),
			until: []string{"Rollout started", "promote api"},
		},
		{
			name:  "env-list",
			deps:  func(t *testing.T) Deps { return deps08(t, "idle") },
			send:  []tea.Msg{rootHelp(true), runLineMsg{"env staging"}},
			until: []string{"‹secret:41c0e8d7›", "not set", "STRIPE_SECRET_KEY"},
		},
		{
			name:  "flags-list",
			deps:  func(t *testing.T) Deps { return deps08(t, "idle") },
			send:  []tea.Msg{rootHelp(true), runLineMsg{"flags"}},
			until: []string{"new_checkout", "local override", "typesense"},
		},
		{
			name:  "env-diff",
			deps:  func(t *testing.T) Deps { return deps08(t, "idle") },
			send:  []tea.Msg{rootHelp(true), runLineMsg{"env staging"}, keyFromString("3")},
			until: []string{"staging  →  production", "can't decrypt", "‹secret› differs"},
		},
		{
			name:  "rollout-needs-update",
			deps:  func(t *testing.T) Deps { return deps08(t, "canary", "FAKE_OLD=1") },
			send:  []tea.Msg{rootHelp(false), runLineMsg{"env"}},
			until: []string{"need muster 0.8", "muster update"},
		},
	}
}

func TestRolloutGolden(t *testing.T) {
	for _, sc := range rolloutScenarios(t) {
		for _, sz := range rolloutSizes {
			t.Run(fmt.Sprintf("%s-%dx%d", sc.name, sz.w, sz.h), func(t *testing.T) {
				tm := teatest.NewTestModel(t, New(sc.deps(t)), teatest.WithInitialTermSize(sz.w, sz.h))
				for _, msg := range sc.send {
					tm.Send(msg)
				}
				teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
					for _, u := range sc.until {
						if !bytes.Contains(b, []byte(u)) {
							return false
						}
					}
					return true
				}, teatest.WithDuration(8*time.Second), teatest.WithCheckInterval(20*time.Millisecond))
				time.Sleep(200 * time.Millisecond)
				tm.Send(snapshotMsg{})
				if err := tm.Quit(); err != nil {
					t.Fatal(err)
				}
				fm := tm.FinalModel(t, teatest.WithFinalTimeout(5*time.Second)).(Model)
				fm.Shutdown()
				golden.RequireEqual(t, []byte(plain(fm.View())))
			})
		}
	}
}

func argvOf(t *testing.T, log string) string {
	t.Helper()
	b, _ := os.ReadFile(log)
	return string(b)
}

func TestPromoteChoosesNextStepAndStreams(t *testing.T) {
	log := filepath.Join(t.TempDir(), "argv")
	f := startFlow(t, deps08(t, "canary", "FAKE_LOG="+log), 120, 40)
	f.send(status08(t, "canary")...).send(runLineMsg{"rollout api"}).wait("promote to 50%")
	f.key("p").wait("Promote api?", "Next step", "to 50%, then pause", "Full rollout", "straight to 100%")
	f.key("1").wait("paused at 50% — step 2 of 4", "checks passed", "Paused at 50%")
	_, v := f.end()
	argv := argvOf(t, log)
	if !strings.Contains(argv, "promote api --json\n") {
		t.Fatalf("argv:\n%s", argv)
	}
	if !contains(v, "traffic: v1.4.2 50% · v1.4.1 50%") {
		t.Fatalf("activity:\n%s", v)
	}
}

func TestPromoteFullAndAbortConfirm(t *testing.T) {
	log := filepath.Join(t.TempDir(), "argv")
	f := startFlow(t, deps08(t, "canary", "FAKE_LOG="+log), 120, 40)
	f.send(status08(t, "canary")...).send(runLineMsg{"open api"}).wait("paused at 25%", "p promote")
	f.key("p").wait("Full rollout").key("2").wait("Paused at")
	f.send(status08(t, "canary")...)
	f.key("a").wait("Abort the rollout of api?", "back to v1.4.1", "Abort rollout")
	f.key("enter").wait("Aborted — back on v1.4.1")
	_, _ = f.end()
	argv := argvOf(t, log)
	for _, want := range []string{"promote api --json --full", "abort api --json"} {
		if !strings.Contains(argv, want) {
			t.Fatalf("missing %q in argv:\n%s", want, argv)
		}
	}
}

func TestBlueGreenPromoteIsAConfirm(t *testing.T) {
	m := New(deps08(t, "bluegreen"))
	m = feed(m, append([]tea.Msg{tea.WindowSizeMsg{Width: 100, Height: 30}}, status08(t, "bluegreen")...)...)
	m = feedRun(m, keyFromString("p")) // dashboard: no rollout key "p" → nothing
	m = feedRun(m, runLineMsg{"promote api"})
	v := plain(m.View())
	if !contains(v, "Promote api?") || !contains(v, "all traffic goes to v1.5.0") || !contains(v, "Switch traffic") {
		t.Fatalf("blue-green promote should confirm the switch:\n%s", v)
	}
}

func TestWatchAnimatesToNewWeight(t *testing.T) {
	log := filepath.Join(t.TempDir(), "argv")
	f := startFlow(t, deps08(t, "canary", "FAKE_LOG="+log), 120, 40)
	f.send(status08(t, "canary")...).send(runLineMsg{"rollout api"}).wait("paused at 25%")
	f.key("w").wait("paused at 50%", "watch ended")
	m, v := f.end()
	if !strings.Contains(argvOf(t, log), "rollout status api --watch --json") {
		t.Fatalf("argv:\n%s", argvOf(t, log))
	}
	if ro := m.env.State.Svc("api").Rollout; ro == nil || ro.Weight != 50 || ro.Step != 2 {
		t.Fatalf("state: %+v", ro)
	}
	if !contains(v, "2 of 4") || contains(v, "target 25%") {
		t.Fatalf("card after watch:\n%s", v)
	}
}

func TestFlagToggleAsksOutsideLocal(t *testing.T) {
	log := filepath.Join(t.TempDir(), "argv")
	f := startFlow(t, deps08(t, "idle", "FAKE_LOG="+log), 120, 40)
	f.send(rootHelp(true), runLineMsg{"flags staging"}).wait("new_checkout", "asks first")
	f.key(" ").wait("Turn new_checkout on in staging?", "MUSTER_FLAG_NEW_CHECKOUT", "Turn on")
	if strings.Contains(argvOf(t, log), "flag toggle") {
		t.Fatal("toggled before the confirm")
	}
	f.key("enter").wait("Toggled new_checkout in staging")
	_, _ = f.end()
	if !strings.Contains(argvOf(t, log), "flag toggle new_checkout --env staging\n") {
		t.Fatalf("argv:\n%s", argvOf(t, log))
	}
}

func TestFlagToggleLocalRunsRightAway(t *testing.T) {
	log := filepath.Join(t.TempDir(), "argv")
	f := startFlow(t, deps08(t, "idle", "FAKE_LOG="+log), 120, 40)
	f.send(rootHelp(true), runLineMsg{"flags"}).wait("local override", "L sets a local override")
	f.key("j").key(" ").wait("Toggled dark_mode")
	f.key("L").wait("your local override")
	m, _ := f.end()
	if !contains(m.env.State.Toast, "Toggled dark_mode in your local override") {
		t.Fatalf("toast %q", m.env.State.Toast)
	}
	argv := argvOf(t, log)
	for _, want := range []string{"flag toggle dark_mode --env local\n", "flag toggle dark_mode --env local --local"} {
		if !strings.Contains(argv, want) {
			t.Fatalf("missing %q:\n%s", want, argv)
		}
	}
}

func TestEnvNeverShowsSecretValues(t *testing.T) {
	log := filepath.Join(t.TempDir(), "argv")
	f := startFlow(t, deps08(t, "idle", "FAKE_LOG="+log), 160, 45)
	f.send(rootHelp(true), runLineMsg{"env production"}).wait("‹secret:e6a4b0c1›")
	f.key("4").wait("Nov").key("5").wait("passes muster env check")
	_, v := f.end()
	argv := argvOf(t, log)
	if strings.Contains(argv, "--reveal") || strings.Contains(argv, "--show-values") {
		t.Fatalf("asked for secret values:\n%s", argv)
	}
	if contains(v, "hmac:") {
		t.Fatalf("raw fingerprint prefix shown:\n%s", v)
	}
}

func TestEnvHistoryMasksSecretChanges(t *testing.T) {
	f := startFlow(t, deps08(t, "idle"), 160, 45)
	f.send(rootHelp(true), runLineMsg{"env staging"}, keyFromString("4")).
		wait("STRIPE_SECRET_KEY", "‹secret:5e0c9b2a› → ‹secret:c83e1f0b›", "point staging at the new cluster")
	_, v := f.end()
	if contains(v, "SENTRY_DSN") {
		t.Fatalf("production's change shown under staging:\n%s", v)
	}
}

func TestOldCLIRolloutAndEnvNeedUpdate(t *testing.T) {
	m := New(deps08(t, "canary", "FAKE_OLD=1"))
	m = feed(m, tea.WindowSizeMsg{Width: 100, Height: 30}, rootHelp(false))
	m = feedRun(m, runLineMsg{"promote api"})
	if !contains(m.env.State.Toast, "needs muster 0.8") {
		t.Fatalf("toast %q", m.env.State.Toast)
	}
	m = feed(m, runLineMsg{"rollout api"})
	if v := plain(m.View()); !contains(v, "Rollouts need muster 0.8") {
		t.Fatalf("rollout screen:\n%s", v)
	}
	m = feedRun(m, runLineMsg{"flag toggle dark_mode"})
	if !contains(m.env.State.Toast, "needs muster 0.8") {
		t.Fatalf("toast %q", m.env.State.Toast)
	}
}

func TestPaletteHasRolloutAndFlagEntries(t *testing.T) {
	m := New(deps08(t, "canary"))
	fl := readFixture[engine.FlagList](t, "flags-local.json")
	m = feed(m, append(append([]tea.Msg{tea.WindowSizeMsg{Width: 120, Height: 40}}, status08(t, "canary")...), flagsMsg{fl: fl})...)
	labels := map[string]string{}
	for _, it := range paletteItems(m.env, m.activeScreen(), nil) {
		labels[it.label] = it.group
	}
	for label, group := range map[string]string{"Promote api": "Rollouts", "Abort rollout api": "Rollouts", "Rollout status": "Actions",
		"Env": "Actions", "Flags": "Actions", "Toggle flag new_checkout": "Flags", "Toggle flag dark_mode": "Flags"} {
		if labels[label] != group {
			t.Errorf("%q: group %q, want %q", label, labels[label], group)
		}
	}
	if _, ok := labels["Toggle flag search_backend"]; ok {
		t.Error("a string flag can't be toggled")
	}
	if _, ok := labels["Promote web"]; ok {
		t.Error("web has no rollout")
	}
}

func TestDashboardVersionsAndHistoryColumns(t *testing.T) {
	m := New(deps08(t, "idle"))
	m = feed(m, append([]tea.Msg{tea.WindowSizeMsg{Width: 160, Height: 45}}, status08(t, "idle")...)...)
	v := plain(m.View())
	for _, want := range []string{"v1.4.1", "7.2.4", "2026.11.26-9d1c2aa", "4f2a9c1e0b"} {
		if !contains(v, want) {
			t.Errorf("dashboard missing %q:\n%s", want, v)
		}
	}
	m = feed(m, runLineMsg{"history"})
	v = plain(m.View())
	for _, want := range []string{"Version", "Strategy", "promote", "abort", "v1.4.2-rc1", "Canary"} {
		if !contains(v, want) {
			t.Errorf("history missing %q:\n%s", want, v)
		}
	}
}

func TestMidTruncKeepsBothEnds(t *testing.T) {
	if got := midTrunc("2026.11.26-9d1c2aa-build-1234", 16); got != "2026.11.26…-1234" || width(got) != 16 {
		t.Errorf("%q", got)
	}
	if got := imageTag("registry.acme.dev/team/api@sha256:0123456789abcdef"); got != "api@sha256:0123456" {
		t.Errorf("%q", got)
	}
	if got := trafficBar(20, 10); plain(got) != "██░░░░░░░░\n" {
		t.Errorf("%q", plain(got))
	}
	if got := trafficBar(0.4, 10); !strings.HasPrefix(plain(got), "█░") {
		t.Errorf("a sliver of traffic should still show: %q", plain(got))
	}
}

func TestDeployStreamsRolloutSteps(t *testing.T) {
	f := startFlow(t, deps08(t, "idle", "FAKE_SCENARIO=canary"), 120, 40)
	f.send(status08(t, "idle")...).send(runLineMsg{"deploy api"}).wait("Rollout started", "paused at 25%")
	m, _ := f.end()
	d := m.screens["deploy"].(*deployScreen)
	r := d.runs[0]
	var labels []string
	for _, s := range r.steps {
		labels = append(labels, s.label)
	}
	if !contains(strings.Join(labels, "|"), "canary 25% · step 1 of 4") || r.state != rsOK || !r.paused {
		t.Fatalf("steps %v state %v paused %v", labels, r.state, r.paused)
	}
	logs := strings.Join(r.logs, "\n")
	for _, want := range []string{"traffic → v1.4.2 25% · v1.4.1 75% (serving 20%)", "analysis pass — ✓ pod_stability"} {
		if !contains(logs, want) {
			t.Errorf("log missing %q:\n%s", want, logs)
		}
	}
	if d.summary == nil || d.summary.Paused != 1 {
		t.Fatalf("summary %+v", d.summary)
	}
}

func TestRolloutAndEnvScreensSurviveTinySizes(t *testing.T) {
	for _, line := range []string{"rollout api", "open api", "rollout", "env staging", "flags"} {
		m := New(deps08(t, "canary"))
		fl := readFixture[engine.FlagList](t, "flags-local.json")
		el := readFixture[engine.EnvList](t, "env-list-staging.json")
		m = feed(m, append(status08(t, "canary"), runLineMsg{line})...)
		if s, ok := m.screens["env"].(*envScreen); ok {
			s.flags, s.list = &fl, &el
		}
		for w := 1; w <= 90; w += 7 {
			for h := 1; h <= 30; h += 5 {
				m = feed(m, tea.WindowSizeMsg{Width: w, Height: h})
				_ = m.View()
			}
		}
	}
}
