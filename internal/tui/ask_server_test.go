package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Muster-dev/muster-tui/internal/engine"
	"github.com/Muster-dev/muster-tui/internal/fleet"
	tea "github.com/charmbracelet/bubbletea"
)

func TestAskServerActionStates(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cloud := fleet.Machine{Name: "byricky", Transport: "cloud", Mode: "muster"}
	ssh := fleet.Machine{Name: "box", Transport: "ssh", Mode: "muster"}
	push := fleet.Machine{Name: "edge", Transport: "ssh", Mode: "push"}

	m := New(fleetDeps(t, true)) // no project
	e := m.env
	e.State.Caps = engine.CapsFor("v0.7.2").WithAskHelp(oldAskHelp)
	if a := askServerAct(e, cloud, "byricky"); a.why != "needs muster "+engine.AskServerVersion+" — run muster update" {
		t.Fatalf("old CLI: %q", a.why)
	}

	e.State.Caps = engine.CapsFor("v0.7.3").WithAskHelp(newAskHelp)
	e.State.Cloud.HasToken = false
	if a := askServerAct(e, cloud, "byricky"); !strings.Contains(a.why, "Fleet Cloud") {
		t.Fatalf("not signed in: %q", a.why)
	}
	e.State.Cloud.HasToken = true
	if a := askServerAct(e, push, "edge"); !strings.Contains(a.why, "push-mode") {
		t.Fatalf("push mode: %q", a.why)
	}
	for _, mc := range []fleet.Machine{cloud, ssh} {
		a := askServerAct(e, mc, mc.Name)
		if a.why != "" || a.what != "muster ask --server "+mc.Name {
			t.Fatalf("%s: %+v", mc.Name, a)
		}
		if msg := askServerCmd(e, a, mc.Name)(); msg != (askServerMsg{server: mc.Name}) {
			t.Fatalf("%s cmd: %#v", mc.Name, msg)
		}
	}
	e.State.Cloud.AssistantOff = true
	if a := askServerAct(e, cloud, "byricky"); a.why != "turned off on this computer" {
		t.Fatalf("assistant off: %q", a.why)
	}
}

func TestAskServerPaletteEntry(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := New(fleetDeps(t, true))
	m.env.State.Caps = engine.CapsFor("v0.7.3").WithAskHelp(newAskHelp)
	m = feed(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = feed(m, fleetFixture)
	m.env.State.Cloud.HasToken = true // fleetMsg re-reads the (empty) login state
	m = feed(m, tea.KeyMsg{Type: tea.KeyCtrlK})
	m = feed(m, keys("ask about byr")...)
	if v := m.View(); !strings.Contains(v, "Ask about byricky") || !strings.Contains(v, "muster ask --server byricky") {
		t.Fatalf("palette:\n%s", v)
	}
}

func TestAskServerSessionCommandLine(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	stdin, log := filepath.Join(dir, "stdin"), filepath.Join(dir, "argv")
	m := signedIn(New(deps07(t, "consent", "FAKE_STDIN_LOG="+stdin, "FAKE_LOG="+log)))
	m.env.State.Caps = m.env.State.Caps.WithAskHelp(newAskHelp)
	f := startFlowModel(t, m, 120, 34)
	f.send(askServerMsg{server: "prod-1"}).
		wait("Servers › prod-1 › Assistant", "Send redacted status, logs and history from server prod-1", "servers.json")
	f.key("y").wait("Ask about prod-1", "Is everything healthy?")
	f.send(keys("is everything healthy?")...)
	f.key("enter").wait("Run this on prod-1?")
	f.key("n").wait("Ask a follow-up")
	f.key("enter").wait("ask again", "session ended")
	fm, _ := f.end()
	argv, _ := os.ReadFile(log)
	if !strings.Contains(string(argv), "ask --json --server prod-1 --yes -- is everything healthy?") {
		t.Fatalf("argv:\n%s", argv)
	}
	if _, ok := fm.screens["ask:server:prod-1"].(*askScreen); !ok {
		t.Fatalf("screen key: %v", fm.active)
	}
}

func TestServerConsentFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if hasServerConsent("byricky") {
		t.Fatal("consent without a file")
	}
	_ = os.MkdirAll(filepath.Join(home, ".muster", "assistant"), 0o700)
	_ = os.WriteFile(filepath.Join(home, ".muster", "assistant", "servers.json"),
		[]byte(`{"servers":{"byricky":{"consent":true},"box":{"consent":false}}}`), 0o600)
	if !hasServerConsent("byricky") || hasServerConsent("box") || hasServerConsent("other") {
		t.Fatal("servers.json not read correctly")
	}
}
