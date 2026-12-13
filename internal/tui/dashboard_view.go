package tui

import (
	"fmt"

	"github.com/Muster-dev/muster-tui/internal/theme"
)

// Keep the selection in view even when a fleet has more rows than the
// terminal. The table and selected-item panel both use the same filtered rows.
func (d *dashboard) View(w, h int) string {
	st := d.env.State
	if st.Project == nil {
		if d.serversHome() || d.srv.adding != nil {
			return d.srv.View(w, h)
		}
		return d.welcome(w, h)
	}
	rows := d.rows()
	sel := clamp(d.sel, 0, max(len(rows)-1, 0))
	total := min(w, 158)
	listW := total
	if total >= splitMin && len(rows) > 0 {
		listW = total - clamp(total/3, 36, 50) - 4
	}
	left := d.projectList(rows, sel, listW, h)
	if listW != total {
		rightW := total - listW - 4
		right := d.inspector(rows[sel], rightW, h)
		for i := 0; i < min(h, len(right)); i++ {
			if i >= len(left) {
				left = append(left, "")
			}
			left[i] = fit(left[i], listW) + "    " + right[i]
		}
	}
	return block(column(left, total, w), w, h)
}

func (d *dashboard) projectList(rows []dashRow, sel, w, h int) []string {
	st := d.env.State
	now := d.env.Now()
	var lines []string
	add := func(ss ...string) { lines = append(lines, ss...) }
	if d.filtering || d.filter.Value() != "" {
		input := d.filter
		input.Width = w - 15
		add(spread(input.View(), theme.Dim.Render(plural(len(rows), "result")), w))
	}
	check := ""
	switch {
	case st.AuthErr != nil:
		check = theme.Warning.Render("health unavailable")
	case st.StatusErr != nil:
		check = theme.Warning.Render("last check failed")
	case !st.StatusAt.IsZero():
		check = theme.Dim.Render("checked " + ago(st.StatusAt, now))
	case !st.StatusLoaded && d.env.Engine != nil:
		check = theme.AccentFg.Render(d.env.Spin()) + theme.Dim.Render(" checking")
	}
	if len(rows) == 0 {
		if d.filter.Value() != "" {
			add("", section("No matching services or servers"), theme.Dim.Render("Press esc to clear the filter."))
		} else {
			add("", section("No services yet"), theme.Dim.Render("Run muster setup --update --scan to add services."))
		}
		return lines
	}
	active := st.Rollouts()
	warns := d.warnings()
	// Leave space for the section headers, a rollout and any warnings.
	keep := min(len(warns)+1, 5)
	if len(active) > 0 {
		keep += min(len(active), 2) + 2
	}
	room := max(h-len(lines)-5-keep, 1)
	first := clamp(sel-room/2, 0, max(len(rows)-room, 0))
	end := min(first+room, len(rows))
	nameW := 7
	for _, r := range rows {
		nameW = max(nameW, width(r.id))
	}
	nameW = min(nameW, 18)
	if len(rows) > room {
		check = theme.Dim.Render(fmt.Sprintf("%d–%d of %d", first+1, end, len(rows)))
	}
	if h >= 19 && !d.filtering && d.filter.Value() == "" {
		add("")
	}
	lastW := min(20, max(12, w-nameW-20))
	versionW := w - nameW - lastW - 22
	showVersion := versionW >= 10
	previous := ""
	for i := first; i < end; i++ {
		r := rows[i]
		if r.kind != previous {
			if previous != "" {
				add("")
			}
			if r.kind == "service" {
				add(spread(section("Services"), check, w))
				header := "    " + fit("Service", nameW) + "  " + fit("Health", 12) + "  " + fit("Last deploy", lastW)
				if showVersion {
					header += "  Version"
				}
				add(theme.Dim.Render(header))
			} else {
				if previous != "" && len(rows) <= room {
					check = d.srv.statusLine()
				}
				add(spread(section("Servers"), check, w))
			}
			previous = r.kind
		}
		var line string
		if r.kind == "service" {
			ss := st.Svc(r.id)
			glyph, health := healthGlyph(ss.Shown()), healthWord(ss.Shown())
			if ss.Deploying {
				glyph, health = theme.AccentFg.Render(d.env.Spin()), theme.AccentFg.Render("deploying")
			} else if ss.LockedBy != nil {
				glyph, health = theme.Warning.Render(theme.GlyphWarn), theme.Warning.Render("deploying")
			}
			last := theme.Dim.Render("never deployed")
			if !st.HistoryLoaded && ss.LastDeploy == nil {
				last = theme.Dim.Render("—")
			}
			if ev := ss.LastDeploy; ev != nil {
				verb := ev.Action
				if verb == "deploy" {
					verb = "deployed"
				} else if verb == "rollback" {
					verb = "rolled back"
				}
				if !ev.OK() {
					verb = theme.Err.Render("failed")
				}
				last = verb + theme.Dim.Render(" "+ago(ev.Time(), now))
			}
			line = glyph + " " + fit(r.id, nameW) + "  " + fit(health, 12) + "  " + fit(last, lastW)
			if showVersion {
				version := midTrunc(firstNonEmpty(ss.Running(), "—"), versionW)
				if ro := ss.Rollout; ro.InProgress() {
					if c := ro.Candidate(); c != nil && c.Version != "" {
						next := theme.AccentFg.Render(midTrunc(c.Version, versionW-5)) + theme.Dim.Render(" "+pct(candidateShare(ro)))
						if width(version)+width(next)+3 <= versionW {
							version += theme.Dim.Render(" → ") + next
						} else {
							version = next
						}
					}
				}
				line += "  " + version
			}
		} else if mc, ok := st.Fleet.Find(r.id); ok {
			ss := d.env.serverStatus(mc)
			line = ss.Glyph + " " + fit(mc.Name, nameW) + "  " + fit(ss.Word, 14) + "  " + theme.Dim.Render(connection(mc))
			if ss.Services != "" {
				line += "  " + ss.Services
			}
		}
		if i == sel {
			line = band(line, w)
		} else {
			line = fit("  "+line, w)
		}
		add(d.env.mark("dash:row:"+r.kind+":"+r.id, line))
	}
	if len(active) > 0 {
		add("", spread(section("Rollouts"), theme.Dim.Render(plural(len(active), "rollout")+" in progress"), w))
		for _, k := range active {
			if len(lines) >= h-keep+1 {
				break
			}
			ss := st.Svc(k)
			line := compactRollout(k, ss.Rollout, ss.RolloutAt, now, d.env.Spin(), nameW, w-4)
			add(d.env.mark("dash:rollout:"+k, "    "+line))
		}
	}
	if len(warns) > 0 {
		add("", section("Needs attention"))
		for _, l := range warns {
			add(theme.Warning.Render(theme.GlyphWarn) + " " + trunc(l, w-2))
		}
	}
	if d.filter.Value() == "" && !d.filtering && len(lines) < h-4 {
		add("", section("Recent activity"))
		if st.HistoryErr != nil {
			add(theme.Warning.Render("History unavailable"))
		} else if len(st.History) == 0 {
			if st.HistoryLoaded {
				add(theme.Dim.Render("No deploys yet. Press v to preview a service."))
			} else {
				add(theme.Dim.Render("Loading history…"))
			}
		}
		n := min(len(st.History), h-len(lines)-2, 6)
		for i := len(st.History) - 1; i >= len(st.History)-n; i-- {
			ev := st.History[i]
			row := "  " + activityLine(ev, now, w-2)
			if st.Project.HasService(ev.Service) {
				row = d.env.mark("dash:history:"+ev.Service, row)
			}
			add(row)
		}
	}
	if len(warns) == 0 && len(lines) < h-1 && d.filter.Value() == "" {
		add("", trunc(stateHint(d.env), w))
	}
	return lines
}

// The inspector only uses the most recent snapshot. Selecting rows never
// launches a check, reads a hook, or starts another command.
func (d *dashboard) inspector(row dashRow, w, h int) []string {
	st := d.env.State
	in := w - 4
	var lines []string
	field := func(k, v string) { lines = append(lines, theme.Dim.Render(fit(k, 12))+trunc(v, in-12)) }
	add := func(v ...string) { lines = append(lines, v...) }
	if row.kind == "service" {
		ss := st.Svc(row.id)
		cfg := st.Project.Service(row.id)
		health := healthWord(ss.Shown())
		if ss.Deploying || ss.LockedBy != nil {
			health = theme.AccentFg.Render("deploying")
		}
		add(spread(theme.Title.Render(row.id), health, in), "")
		check := cfg.HealthLabel()
		if cfg.Health.Enabled && cfg.Health.Type == "http" && cfg.Health.Endpoint != "" {
			check += " " + cfg.Health.Endpoint
		}
		field("Check", check)
		field("Version", midTrunc(firstNonEmpty(ss.Running(), "—"), in-12))
		if ss.Stack != "" {
			field("Stack", ss.Stack)
		}
		if ss.Replicas != nil {
			field("Replicas", fmt.Sprintf("%d/%d ready", ss.Replicas.Ready, ss.Replicas.Desired))
		}
		if cfg.Remote.Enabled {
			field("Target", cfg.Remote.Host)
		} else {
			field("Target", "Local")
		}
		if ss.LastDeploy != nil {
			field("Last deploy", ago(ss.LastDeploy.Time(), d.env.Now()))
		}
		if ss.Shown() == "unhealthy" && !ss.Deploying && ss.LockedBy == nil {
			add("", theme.Warning.Render("Health check failed."))
		}
		add("", section("Selected service"))
		for _, a := range []KeyHelp{{"enter", "Open details"}, {"v", "Preview deploy"}, {"L", "Read logs"}, {"H", "View history"}} {
			add(d.env.mark("key:"+a.Key, fit(theme.Key.Render(a.Key), 8)+a.Desc))
		}
	} else if mc, ok := st.Fleet.Find(row.id); ok {
		state := d.env.serverStatus(mc)
		add(spread(theme.Title.Render(mc.Name), state.Word, in), "", theme.Dim.Render(trunc(connection(mc), in)))
		if state.Services != "" {
			add(state.Services)
		}
		if state.Detail != "" {
			add("")
			add(wrap(state.Detail, in)...)
		}
		add("", d.env.mark("key:enter", keyHint("enter", "Open server")))
	}
	return append([]string{""}, panel(lines[:min(len(lines), max(h-3, 0))], w, 2, 1)...)
}
