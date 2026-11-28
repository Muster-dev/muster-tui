package engine

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fake08(t *testing.T, env ...string) (*Engine, string) {
	t.Helper()
	bin, err := filepath.Abs("testdata/fake-muster-08")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "argv.log")
	e := New(bin, "tok", t.TempDir())
	e.Env = append([]string{"FAKE_LOG=" + log}, env...)
	return e, log
}

func TestRootHelpCaps(t *testing.T) {
	for _, tc := range []struct {
		old       bool
		ro, flags bool
	}{{false, true, true}, {true, false, false}} {
		env := []string{}
		if tc.old {
			env = append(env, "FAKE_OLD=1")
		}
		e, _ := fake08(t, env...)
		out, err := e.Command(context.Background(), "--help").Output()
		if err != nil {
			t.Fatal(err)
		}
		c := Caps{}.WithRootHelp(string(out))
		if !c.RootHelpKnown || c.Rollouts != tc.ro || c.EnvFlags != tc.flags {
			t.Errorf("old=%v: %+v", tc.old, c)
		}
	}
	// "env" alone (no flag line) isn't enough; an "environment" word in prose isn't a command.
	if c := (Caps{}).WithRootHelp("  env  things\n  The environment is used\n"); c.EnvFlags {
		t.Errorf("%+v", c)
	}
}

func TestStatusRolloutFields(t *testing.T) {
	e, _ := fake08(t, "FAKE_ROLLOUT=canary")
	r, err := e.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	api := r.Services["api"]
	if api.Version != "v1.4.1" || api.Revision != 13 || api.Strategy != "canary" || api.Image != "registry.acme.dev/api:v1.4.1" {
		t.Fatalf("api: %+v", api)
	}
	ro := api.Rollout
	if !ro.InProgress() || ro.State != "paused" || ro.Step != 1 || ro.TotalSteps != 4 || ro.Weight != 25 || ro.EffectiveWeight != 20 {
		t.Fatalf("rollout: %+v", ro)
	}
	if ro.NextGate == nil || ro.NextGate.Type != "manual" || *ro.NextGate.NextWeight != 50 || ro.NextGate.RemainingSeconds != nil {
		t.Fatalf("gate: %+v", ro.NextGate)
	}
	if s, c := ro.Stable(), ro.Candidate(); s.Version != "v1.4.1" || c.Version != "v1.4.2" || c.Replicas.Ready != 1 || *c.EffectiveWeight != 20 {
		t.Fatalf("tracks: %+v %+v", s, c)
	}
	if a := ro.LastAnalysis; a.Status != "pass" || len(a.Checks) != 2 || !a.Checks[1].OK {
		t.Fatalf("analysis: %+v", a)
	}
	if web := r.Services["web"]; web.Rollout != nil || web.Version == "" {
		t.Fatalf("web: %+v", web)
	}
}

func TestRolloutStatusIdleAndRolling(t *testing.T) {
	e, _ := fake08(t, "FAKE_ROLLOUT=idle")
	r, err := e.RolloutStatus(context.Background(), "api")
	if err != nil {
		t.Fatal(err)
	}
	if ro := r.Services["api"]; ro.InProgress() || ro.State != "idle" || ro.LastState != "complete" || len(ro.Versions) != 1 {
		t.Fatalf("idle: %+v", ro)
	}
	e, _ = fake08(t, "FAKE_ROLLOUT=rolling")
	r, _ = e.RolloutStatus(context.Background())
	ro := r.Services["api"]
	if ro.Strategy != "rolling" || ro.NextGate != nil || ro.Versions[1].ReplicaSet != "acme-api-5f8e21" || ro.Versions[1].Track != "rs-14" {
		t.Fatalf("rolling: %+v", ro)
	}
	if _, err := e.RolloutStatus(context.Background(), "nope"); err == nil || !strings.Contains(err.Error(), "Unknown service") {
		t.Fatalf("unknown service: %v", err)
	}
}

func drain(t *testing.T, s *DeployStream) []DeployEvent {
	t.Helper()
	var out []DeployEvent
	for ev := range s.C {
		out = append(out, ev)
	}
	return out
}

func TestPromoteAbortWatchStreams(t *testing.T) {
	e, log := fake08(t, "FAKE_ROLLOUT=canary")
	ctx := context.Background()
	s, err := e.Promote(ctx, "api", PromoteOptions{To: 50})
	if err != nil {
		t.Fatal(err)
	}
	evs := drain(t, s)
	if err := s.Wait(); err != nil {
		t.Fatal(err)
	}
	if evs[0].Event != "rollout_step" || evs[0].Step != 2 || evs[0].PauseText() != "manual" || evs[1].CandidateWeight != 50 ||
		evs[2].Event != "analysis" || len(evs[2].Checks) != 2 || evs[4].Event != "done" || evs[4].RolloutState != "paused" {
		t.Fatalf("promote: %+v", evs)
	}
	s, _ = e.AbortRollout(ctx, "api")
	evs = drain(t, s)
	if evs[1].Event != "aborted" || evs[1].RestoredVersion != "v1.4.1" || evs[1].Reason != "user_abort" {
		t.Fatalf("abort: %+v", evs)
	}
	s, _ = e.RolloutWatch(ctx, "api", 0)
	evs = drain(t, s)
	if len(evs) != 2 || evs[1].RolloutOf().Weight != 50 || evs[1].RolloutOf().Versions[1].Replicas.Ready != 4 {
		t.Fatalf("watch: %+v", evs)
	}
	argv, _ := os.ReadFile(log)
	for _, want := range []string{"promote api --json --to 50", "abort api --json", "rollout status api --watch --json"} {
		if !strings.Contains(string(argv), want) {
			t.Errorf("argv missing %q:\n%s", want, argv)
		}
	}
	if got := PromoteArgs("api", PromoteOptions{Full: true}); !reflect.DeepEqual(got, []string{"promote", "api", "--json", "--full"}) {
		t.Errorf("%v", got)
	}
	e, _ = fake08(t, "FAKE_ROLLOUT=idle")
	s, _ = e.Promote(ctx, "api", PromoteOptions{})
	drain(t, s)
	if err := s.Wait(); err == nil || !strings.Contains(err.Error(), "No rollout") {
		t.Fatalf("no_rollout: %v", err)
	}
}

func TestDeployRolloutEventsAndPausedSummary(t *testing.T) {
	e, _ := fake08(t, "FAKE_SCENARIO=canary")
	s, err := e.Deploy(context.Background(), []string{"api"}, DeployOptions{StopOnFailure: true, Strategy: "canary", NoWait: true})
	if err != nil {
		t.Fatal(err)
	}
	evs := drain(t, s)
	last := evs[len(evs)-1]
	if last.Event != "summary" || last.Paused != 1 || last.Services[0].Result != "paused" || last.Services[0].Version != "v1.4.2" {
		t.Fatalf("summary: %+v", last)
	}
	var shift DeployEvent
	for _, ev := range evs {
		if ev.Event == "traffic_shift" {
			shift = ev
		}
	}
	if shift.CandidateWeight != 25 || shift.EffectiveCandidateWeight != 20 || shift.StableWeight != 75 {
		t.Fatalf("shift: %+v", shift)
	}
}

func TestEnvAndFlags(t *testing.T) {
	e, log := fake08(t)
	ctx := context.Background()
	l, err := e.EnvList(ctx, "staging")
	if err != nil {
		t.Fatal(err)
	}
	var db, sentry EnvKey
	for _, k := range l.Keys {
		switch k.Key {
		case "DATABASE_URL":
			db = k
		case "SENTRY_DSN":
			sentry = k
		}
	}
	if l.Env != "staging" || !db.Secret || db.Value != nil || db.Fingerprint == "" || !sentry.NotSet() {
		t.Fatalf("list: %+v", l)
	}
	if got := SecretMask(db.Fingerprint); got != "‹secret:41c0e8d7›" {
		t.Errorf("mask %q", got)
	}
	d, err := e.EnvDiff(ctx, "staging", "production")
	if err != nil || d.A != "staging" || len(d.Keys) != 7 || d.Keys[1].A != nil || d.Keys[6].Status != "unknown" {
		t.Fatalf("diff: %+v %v", d, err)
	}
	h, err := e.EnvHistory(ctx, "")
	if err != nil || len(h) != 5 || h[0].Action != "init" || len(h[0].Envs) != 3 {
		t.Fatalf("history: %+v %v", h, err)
	}
	if got := Display(h[2].Changes[0].After); got != "‹secret:c83e1f0b›" {
		t.Errorf("secret change shown as %q", got)
	}
	if got := Display(h[3].Changes[0].After); got != "false" {
		t.Errorf("bool change %q", got)
	}
	c, err := e.EnvCheck(ctx, "staging")
	if err != nil || c.OK || len(c.Errors) != 1 || c.Errors[0].Code != "missing" || len(c.Warnings) != 1 {
		t.Fatalf("check: %+v %v", c, err)
	}
	f, err := e.FlagList(ctx, "local")
	if err != nil || len(f.Flags) != 4 || !f.Flags[0].LocalOverride() {
		t.Fatalf("flags: %+v %v", f, err)
	}
	if on, ok := f.Flags[0].Bool(); !on || !ok {
		t.Errorf("bool flag")
	}
	if _, ok := f.Flags[2].Bool(); ok {
		t.Errorf("string flag read as bool")
	}
	out, err := e.FlagToggle(ctx, "dark_mode", "staging", false)
	if err != nil || !strings.Contains(out, "dark_mode toggled in staging") {
		t.Fatalf("toggle: %q %v", out, err)
	}
	argv, _ := os.ReadFile(log)
	for _, want := range []string{"env list --env staging --json", "env diff staging production --json", "env check --env staging --json", "flag list --env local --json", "flag toggle dark_mode --env staging"} {
		if !strings.Contains(string(argv), want) {
			t.Errorf("argv missing %q:\n%s", want, argv)
		}
	}
	if strings.Contains(string(argv), "--reveal") || strings.Contains(string(argv), "--show-values") {
		t.Errorf("asked for secret values:\n%s", argv)
	}
}

func TestEnvironmentsFromFiles(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".muster", "env"), 0o755)
	for _, f := range []string{"base.config.json", "local.config.json", "qa.flags.json", "staging.secrets.json"} {
		os.WriteFile(filepath.Join(dir, ".muster", "env", f), []byte("{}"), 0o644)
	}
	os.WriteFile(filepath.Join(dir, "muster.env.schema.json"), []byte(`{"environments":["local","staging","production"]}`), 0o644)
	if got := Environments(dir); !reflect.DeepEqual(got, []string{"local", "staging", "production", "qa"}) {
		t.Fatalf("%v", got)
	}
	if got := Environments(t.TempDir()); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}
