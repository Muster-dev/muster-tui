package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/Muster-dev/muster-tui/internal/engine"
	"github.com/Muster-dev/muster-tui/internal/registry"
	"github.com/Muster-dev/muster-tui/internal/theme"
	tea "github.com/charmbracelet/bubbletea"
)

// dashboard is the home screen. In a project it shows the services, recent
// activity and a short servers section; with no muster.json it is the
// servers home (or a welcome when there are no servers either).
type dashboard struct {
	env       *Env
	projects  []registry.Project // registered projects, shown when there's no project here
	srv       *serversScreen     // the servers list (home without a project)
	sel       int                // selected row: services, then servers
	filter    lineInput
	filtering bool
}

func newDashboard(env *Env) *dashboard {
	d := &dashboard{env: env, srv: newServers(env), filter: newLineInput()}
	d.filter.Prompt = "Filter  "
	d.filter.Placeholder = "Service or server name"
	d.filter.CharLimit = 100
	d.srv.key = "dashboard"
	if env.Project == nil {
		if pf, err := registry.Load(); err == nil {
			d.projects = pf.Projects
		}
	}
	return d
}

func (d *dashboard) Key() string   { return "dashboard" }
func (d *dashboard) Title() string { return "Home" }
func (d *dashboard) Init() tea.Cmd { return nil }
func (d *dashboard) Hint() string  { return "" }

// serversHome: no project here, so the servers are the home screen.
func (d *dashboard) serversHome() bool {
	st := d.env.State
	return st.Project == nil && (len(st.Fleet.Machines) > 0 || !st.FleetLoaded)
}

// Wide: the servers home goes master-detail on wide terminals.
func (d *dashboard) Wide() bool {
	return d.env.State.Project != nil || (d.serversHome() && d.srv.Wide())
}

func (d *dashboard) Capturing() bool {
	return d.filtering || (d.env.State.Project == nil && d.srv.Capturing())
}

func (d *dashboard) Update(msg tea.Msg) (Screen, tea.Cmd) {
	_, cmd := d.srv.Update(msg)
	return d, cmd
}

// rows are the selectable rows of the project dashboard.
type dashRow struct{ kind, id string }

func (d *dashboard) rows() []dashRow {
	st := d.env.State
	var out []dashRow
	for _, k := range st.ServiceKeys() {
		out = append(out, dashRow{"service", k})
	}
	for _, mc := range st.Fleet.Machines {
		out = append(out, dashRow{"server", mc.Name})
	}
	if q := strings.ToLower(strings.TrimSpace(d.filter.Value())); q != "" {
		matches := out[:0]
		for _, r := range out {
			if strings.Contains(strings.ToLower(r.id), q) {
				matches = append(matches, r)
			}
		}
		return matches
	}
	return out
}

func (d *dashboard) openRow(r dashRow) tea.Cmd {
	if r.kind == "server" {
		return serverAction(d.env, "open", r.id)
	}
	return nav(newServiceScreen(d.env, r.id))
}

func (d *dashboard) HandleKey(k tea.KeyMsg) (Screen, tea.Cmd, bool) {
	st := d.env.State
	if st.Project == nil {
		if d.serversHome() || d.srv.adding != nil {
			_, cmd, ok := d.srv.HandleKey(k)
			return d, cmd, ok
		}
		switch k.String() {
		case "t":
			return d, runLine("demo"), true
		case "s", "enter":
			return d, runLine("setup"), true
		case "a":
			d.srv.startAdd(nil)
			return d, nil, true
		case "c":
			return d, runLine("cloud login"), true
		case "D":
			return d, runLine("docker"), true
		}
		return d, nil, false
	}
	rows := d.rows()
	d.sel = clamp(d.sel, 0, max(0, len(rows)-1))
	if d.filtering {
		switch k.String() {
		case "esc":
			d.filter.SetValue("")
			d.filter.Blur()
			d.sel, d.filtering = 0, false
		case "up":
			d.sel = max(0, d.sel-1)
		case "down":
			d.sel = min(max(0, len(rows)-1), d.sel+1)
		case "enter":
			d.filter.Blur()
			d.filtering = false
		default:
			d.filter, _ = d.filter.Update(k)
			d.sel = 0
		}
		return d, nil, true
	}
	var cur dashRow
	if d.sel < len(rows) {
		cur = rows[d.sel]
	}
	switch k.String() {
	case "f":
		d.filtering = true
		d.filter.Focus()
		d.filter.CursorEnd()
	case "esc":
		if d.filter.Value() == "" {
			return d, nil, false
		}
		d.filter.SetValue("")
		d.sel = 0
	case "home", "g":
		d.sel = 0
	case "end", "G":
		d.sel = max(len(rows)-1, 0)
	case "v":
		if cur.kind == "service" {
			return d, runLine("dry-run " + cur.id), true
		}
	case "H":
		if cur.kind == "service" {
			return d, runLine("history " + cur.id), true
		}
	case "j", "down":
		d.sel = clamp(d.sel+1, 0, len(rows)-1)
	case "k", "up":
		d.sel = clamp(d.sel-1, 0, len(rows)-1)
	case "enter", "right", "l":
		if cur.id != "" {
			return d, d.openRow(cur), true
		}
	case "d":
		if cur.kind == "server" {
			return d, serverAction(d.env, "deploy", cur.id), true
		}
		if cur.kind != "service" {
			return d, nil, true
		}
		// The ordinary project picker can contain hidden services. Show the
		// selected service first while the list is filtered.
		if d.filter.Value() != "" {
			return d, d.openRow(cur), true
		}
		return d, runLine("deploy"), true
	case "L":
		if cur.kind == "service" {
			return d, runLine("logs " + cur.id), true
		}
	case "r":
		return d, tea.Batch(refresh("status"), d.env.loadFleetHealth()), true
	case "D":
		return d, runLine("docker"), true
	case "e":
		return d, runLine("env"), true
	case "o":
		return d, runLine("rollout"), true
	default:
		return d, nil, false
	}
	return d, nil, true
}

func (d *dashboard) Click(id string, double bool) (Screen, tea.Cmd, bool) {
	if d.env.State.Project == nil {
		if arg, ok := zoneArg(id, "home:"); ok {
			return d, runLine(arg), true
		}
		_, cmd, ok := d.srv.Click(id, double)
		return d, cmd, ok
	}
	if arg, ok := zoneArg(id, "dash:history:"); ok {
		return d, runLine("history " + arg), true
	}
	if arg, ok := zoneArg(id, "dash:rollout:"); ok {
		return d, runLine("rollout " + arg), true
	}
	if arg, ok := zoneArg(id, "dash:row:"); ok {
		for i, r := range d.rows() {
			if r.kind+":"+r.id == arg {
				d.filtering = false
				d.filter.Blur()
				if i == d.sel || double {
					d.sel = i
					return d, d.openRow(r), true
				}
				d.sel = i
				return d, nil, true
			}
		}
	}
	return d, nil, false
}

func (d *dashboard) Footer() []KeyHelp {
	if d.env.State.Project == nil {
		if d.serversHome() || d.srv.adding != nil {
			return d.srv.Footer()
		}
		return []KeyHelp{{"s", "setup"}, {"t", "tour"}, {"a", "add server"}, {"q", "quit"}}
	}
	if d.filtering {
		return []KeyHelp{{"enter", "keep filter"}, {"esc", "clear"}}
	}
	if d.filter.Value() != "" {
		return []KeyHelp{{"enter", "open"}, {"f", "edit filter"}, {"esc", "clear"}}
	}
	out := []KeyHelp{{"enter", "open"}, {"f", "filter"}}
	rows := d.rows()
	if d.sel < len(rows) && rows[d.sel].kind == "service" {
		out = append(out, KeyHelp{"v", "preview"}, KeyHelp{"d", "deploy"}, KeyHelp{"L", "logs"})
	} else if len(rows) > 0 {
		out = append(out, KeyHelp{"d", "deploy"})
	}
	if d.env.MainW < 88 {
		// Keep the command palette discoverable on an 80-column terminal.
		return out[:min(len(out), 4)]
	}
	if d.env.MainW >= 108 {
		if len(d.env.State.Rollouts()) > 0 {
			out = append(out, KeyHelp{"o", "rollouts"})
		} else if d.env.State.Caps.EnvFlags {
			out = append(out, KeyHelp{"e", "env"})
		}
	}
	return append(out, KeyHelp{"r", "refresh"})
}

func (d *dashboard) Keys() []KeyHelp {
	if d.env.State.Project == nil {
		if d.serversHome() {
			return d.srv.Keys()
		}
		return []KeyHelp{{"t", "try an offline demo"}, {"s", "set up this folder"}, {"a", "add a server"}, {"c", "sign in to Fleet Cloud"}, {"D", "Docker on this computer"}}
	}
	return []KeyHelp{{"↑ ↓ / j k", "select a service or server"}, {"enter", "open it"}, {"f", "filter services and servers by name"}, {"g / G", "first or last result"}, {"v", "preview the selected service"}, {"H", "history for the selected service"}, {"d", "deploy (opens details while filtered)"}, {"L", "logs of the selected service"}, {"r", "check health now"}, {"o", "rollouts and versions"}, {"e", "env & flags"}, {"D", "Docker"}}
}

// welcome offers a read-only path even before the CLI is installed.
func (d *dashboard) welcome(w, h int) string {
	type opt struct{ id, key, label, desc string }
	opts := []opt{
		{"demo", "t", "Try a sample deploy", "guided tour with sample data"},
		{"setup", "s", "Set up this folder", "review services before writing"},
		{"fleet add", "a", "Add a server", "use SSH or Fleet Cloud"},
	}
	if !d.env.State.Cloud.LoggedIn {
		opts = append(opts, opt{"cloud login", "c", "Sign in to Fleet Cloud", "pair a computer or server"})
	}
	opts = append(opts, opt{"docker", "D", "Docker", "see local containers and images"})
	cw := min(w, 72)
	lines := []string{theme.Brand.Render("m u s t e r"), theme.Dim.Render("Deploy your project and check each service."), ""}
	for _, o := range opts {
		line := fit(theme.Key.Render(o.key), 4) + fit(theme.Title.Render(o.label), 25)
		if cw >= 64 {
			line += theme.Dim.Render(o.desc)
		}
		lines = append(lines, d.env.mark("home:"+o.id, fit(line, cw-4)))
	}
	if len(d.projects) > 0 && h >= 18 {
		lines = append(lines, "", section("Recent projects"))
		n := min(len(d.projects), 4, h-len(lines)-4)
		for _, p := range d.projects[:max(n, 0)] {
			lines = append(lines, fit(p.Name, 22)+theme.Dim.Render(midTrunc(p.Path, cw-26)))
		}
		lines = append(lines, theme.Dim.Render("Open with ")+code("muster-tui -C <path>"))
	}
	if len(lines)+4 <= h {
		lines = append(lines, "", theme.Dim.Render("Open source  ")+code("getmuster.dev/contribute"))
	}
	box := panel(lines, cw, 2, 1)
	out := make([]string, max((h-len(box))/3, 0))
	return block(append(out, column(box, cw, w)...), w, h)
}

// centerIn centres s in a w-cell line (padding both sides).
func centerIn(s string, w int) string { return fit(center(s, w), w) }

func (d *dashboard) warnings() []string {
	st := d.env.State
	var out []string
	if l := st.DeployLock; l != nil && !d.localDeploy() {
		msg := "A deploy is running — started by " + l.Who()
		if l.Started != "" {
			msg += " at " + l.Started
		}
		if l.Services != "" {
			msg += " (" + l.Services + ")"
		}
		out = append(out, msg)
	} else if !d.localDeploy() {
		for _, k := range st.ServiceKeys() {
			if ss := st.Svc(k); ss.LockedBy != nil {
				out = append(out, k+" is being deployed by "+ss.LockedBy.Who())
			}
		}
	}
	if n := len(st.HookChanges); n > 0 {
		out = append(out, fmt.Sprintf("%s changed since approval — %s", plural(n, "hook file"), "approve"))
	}
	if st.DockerErr != nil && usesDocker(d.env) {
		out = append(out, "Docker isn't running — compose services can't deploy")
	}
	if st.Doctor != nil {
		for _, c := range st.Doctor.Checks {
			if c.Status == "fail" {
				out = append(out, c.Name)
			}
		}
		for _, c := range st.Doctor.Checks {
			if c.Status == "warn" && !strings.Contains(strings.ToLower(c.Name), "docker") {
				out = append(out, c.Name)
			}
		}
	}
	if len(out) > 4 {
		out = append(out[:3], fmt.Sprintf("%d more — doctor", len(out)-3))
	}
	return out
}

// localDeploy reports whether this TUI is the one deploying (the lock is ours).
func (d *dashboard) localDeploy() bool {
	for _, k := range d.env.State.ServiceKeys() {
		if d.env.State.Svc(k).Deploying {
			return true
		}
	}
	return false
}

func activityLine(ev engine.HistoryEvent, now time.Time, w int) string {
	t := ev.Time()
	when := t.Format("15:04")
	if t.YearDay() != now.YearDay() || t.Year() != now.Year() {
		when = t.Format("Jan 2")
	}
	status := theme.OK.Render(theme.GlyphOK + " ok")
	if !ev.OK() {
		status = theme.Err.Render(theme.GlyphFail + " " + firstNonEmpty(ev.Status, "failed"))
	}
	line := theme.Dim.Render(fit(when, 6)) + "  " + fit(ev.Service, 10) + " " + fit(ev.Action, 9) + " " + fit(status, 10)
	if v := firstNonEmpty(ev.Version, shortSHA(ev.Commit)); v != "" {
		line += "  " + theme.Dim.Render(midTrunc(v, 24))
	}
	return trunc(line, w)
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}
