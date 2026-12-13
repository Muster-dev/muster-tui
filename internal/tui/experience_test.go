package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Muster-dev/muster-tui/internal/config"
	"github.com/Muster-dev/muster-tui/internal/fleet"
	tea "github.com/charmbracelet/bubbletea"
)

func TestStandaloneDemoIsSelfContained(t *testing.T) {
	for _, size := range [][2]int{{18, 3}, {60, 16}, {80, 24}, {120, 40}, {210, 62}} {
		d := NewDemo(true)
		if d.Init() != nil {
			t.Fatal("a demo should not start any tasks")
		}
		d.input(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		checkFrame(t, "demo", d.View(), size[0], size[1])
		if size[0] < minW {
			continue
		}
		for _, step := range []struct{ key, text string }{
			{"1", "muster deploy --dry-run"},
			{"enter", "build failed"},
			{"right", "muster explain web"},
			{"4", "All checks pass"},
			{"left", "package-lock.json"},
			{"r", "planned"},
		} {
			_, cmd := d.Update(keyFromString(step.key))
			if cmd != nil {
				t.Fatalf("demo launched a command on %q", step.key)
			}
			v := d.View()
			checkFrame(t, "demo", v, size[0], size[1])
			for _, want := range []string{"sample data only", step.text, "esc exit"} {
				if !strings.Contains(plain(v), want) {
					t.Fatalf("missing %s at %v:\n%s", want, size, plain(v))
				}
			}
		}
		_, exit := d.Update(keyFromString("q"))
		if exit == nil {
			t.Fatal("standalone demo should quit")
		}
	}
}

func TestDemoInterceptsActionsAndReturnsToSameScreen(t *testing.T) {
	m := feed(New(serverDeps(t)), tea.WindowSizeMsg{Width: 80, Height: 24}, fleetMsg{})
	m = feedRun(m, keyFromString("t"))
	if m.tour == nil {
		t.Fatal("try sample shortcut did not open the tour")
	}
	for _, key := range []string{"d", "ctrl+k", ":", "s", "a", "D", "r", "enter"} {
		m = feedRun(m, keyFromString(key))
		if m.tour == nil || m.overlay != nil || m.env.Tasks.Len() != 0 || m.active != "dashboard" {
			t.Fatalf("%q reached the app under the tour", key)
		}
	}
	m = feed(m, tea.WindowSizeMsg{Width: 138, Height: 32}, keyFromString("esc"))
	if m.tour != nil || !strings.Contains(plain(m.View()), "Set up this folder") {
		t.Fatal("did not return to the launcher")
	}
	checkFrame(t, "after demo", m.View(), 138, 32)
	m = feed(m, runLineMsg{"demo"})
	if m.tour == nil {
		t.Fatal("command did not open the tour")
	}
}

func TestDashboardFilterAndPreview(t *testing.T) {
	m := New(baseDeps(t))
	defer m.Shutdown()
	m = feed(m, append([]tea.Msg{tea.WindowSizeMsg{Width: 120, Height: 30}}, anyMsgs(fixtures())...)...)
	m = feed(m, keyFromString("f"))
	m = feed(m, keys("dqr")...)
	if m.active != "dashboard" || m.env.Tasks.Len() != 0 || !strings.Contains(plain(m.View()), "No matching services") {
		t.Fatalf("text triggered a shortcut:\n%s", plain(m.View()))
	}
	m = feed(m, keyFromString("ctrl+u"))
	m = feed(m, keys("API")...)
	m = feed(m, keyFromString("enter"))
	screen := m.screens["dashboard"].(*dashboard)
	rows := screen.rows()
	if len(rows) != 1 || rows[0].id != "api" || !strings.Contains(plain(m.View()), "http :8080 /health") {
		t.Fatalf("bad match: %v\n%s", rows, plain(m.View()))
	}
	m = feedRun(m, keyFromString("d"))
	if m.active != "service:api" || m.env.Tasks.Len() != 0 {
		t.Fatalf("filtered deploy should open the service for review, got %s", m.active)
	}
	m = feed(m, keyFromString("esc"))
	m = feedRun(m, keyFromString("v"))
	deploy, ok := m.screens["deploy"].(*deployScreen)
	if !ok || !deploy.dry || len(deploy.runs) != 1 || deploy.runs[0].key != "api" {
		t.Fatal("preview should be scoped to api")
	}
}

func TestLargeListsKeepSelectionVisible(t *testing.T) {
	d := baseDeps(t)
	m := New(d)
	var machines []fleet.Machine
	for i := 0; i < 52; i++ {
		machines = append(machines, fleet.Machine{Name: fmt.Sprintf("edge-%02d", i), Host: "example.test", Mode: "muster", Transport: "cloud"})
	}
	m = feed(m, fleetMsg{inv: fleet.Inventory{Machines: machines}})
	for _, w := range []int{60, 80, 116, 170} {
		m = feed(m, tea.WindowSizeMsg{Width: w, Height: 16}, keyFromString("G"))
		checkFrame(t, "long dashboard", m.View(), w, 16)
		if !strings.Contains(plain(m.View()), "edge-51") {
			t.Fatalf("last row at %d:\n%s", w, plain(m.View()))
		}
		m = feed(m, keyFromString("g"))
		if !strings.Contains(plain(m.View()), "redis") {
			t.Fatal("first service is hidden")
		}
		servers := newServers(m.env)
		servers.sel = 51
		v := plain(servers.View(w-2, 14))
		if !strings.Contains(v, "edge-51") {
			t.Fatalf("last server at %d:\n%s", w, v)
		}
	}
	m = feed(m, keyFromString("f"))
	m = feed(m, keys("edge-3")...)
	m = feed(m, keyFromString("enter"))
	if len(m.screens["dashboard"].(*dashboard).rows()) != 10 {
		t.Fatal("server filter missing or wrong")
	}
	m = feed(m, keyFromString("esc"))
	if len(m.screens["dashboard"].(*dashboard).rows()) != 56 {
		t.Fatal("Esc must restore all rows")
	}
}

func TestLargeOnboardingKeepsCreateAndEditingVisible(t *testing.T) {
	o := newOnboarding(New(baseDeps(t)).env, t.TempDir())
	for i := 0; i < 65; i++ {
		o.plan.Services = append(o.plan.Services, config.PlannedService{Key: fmt.Sprintf("app-%02d", i), Include: true})
	}
	o.phase = obReview
	for i := 0; i < 69; i++ {
		o.HandleKey(keyFromString("down"))
	}
	v := plain(o.View(58, 14))
	if !strings.Contains(v, "app-64") || !strings.Contains(v, "[Create]") {
		t.Fatalf("cannot inspect and create:\n%s", v)
	}
	o.phase = obCustomize
	v = plain(o.View(58, 14))
	if !strings.Contains(v, "app-64") || !strings.Contains(v, "Editing") {
		t.Fatalf("lost active row:\n%s", v)
	}
}

func TestServerFormMatchesBothTransports(t *testing.T) {
	s := newServers(New(serverDeps(t)).env)
	s.startAdd([]string{"edge-1"})
	f := s.adding
	if _, err := serverAddArgs(f); err == nil {
		t.Fatal("missing SSH address accepted")
	}
	f.field("key").value = "private-key-path"
	f.field("port").value = "70000"
	f.sel = 1
	s.HandleKey(keyFromString("right"))
	args, err := serverAddArgs(f)
	if err != nil || strings.Join(args, " ") != "fleet add edge-1 muster@edge-1 --mode muster --transport cloud" {
		t.Fatalf("cloud defaults: %v %v", args, err)
	}
	if !f.field("key").hidden || !f.field("port").hidden || f.field("target").label != "Agent name" {
		t.Fatal("SSH fields must disappear in Cloud mode")
	}
	f.field("target").value = "edge-east"
	f.field("path").value = "/srv/shop"
	args, err = serverAddArgs(f)
	if err != nil || !strings.Contains(strings.Join(args, " "), "muster@edge-east") || args[len(args)-1] != "/srv/shop" {
		t.Fatalf("alias/path: %v %v", args, err)
	}
	s.HandleKey(keyFromString("left"))
	f.field("target").value = "deploy@example.test"
	if _, err = serverAddArgs(f); err == nil {
		t.Fatal("invalid SSH port accepted")
	}
	f.field("port").value = "2202"
	args, err = serverAddArgs(f)
	if err != nil || f.field("key").hidden || !strings.Contains(strings.Join(args, " "), "--port 2202 --key private-key-path") {
		t.Fatalf("switch back to ssh: %v %v", args, err)
	}
}
