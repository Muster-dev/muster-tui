package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/Muster-dev/muster-tui/internal/engine"
	"github.com/Muster-dev/muster-tui/internal/theme"
)

// Rollout events inside a deploy (blue-green / canary services): each step
// becomes a step row, traffic shifts and analysis land in the log, and the
// service gets a traffic bar with its step dots.

// rolloutStepLabel names a rollout_step for the step list.
func rolloutStepLabel(ev engine.DeployEvent) string {
	switch ev.Strategy {
	case "blue-green":
		if ev.Status == "awaiting_promotion" || ev.Step <= 1 {
			return "preview up — waiting for promote"
		}
		return "switch traffic"
	}
	label := fmt.Sprintf("%s %s", strings.ToLower(strategyLabel(ev.Strategy)), pct(ev.Weight))
	if ev.TotalSteps > 0 {
		label += fmt.Sprintf(" · step %d of %d", ev.Step, ev.TotalSteps)
	}
	return label
}

// onRolloutEvent folds a rollout event into the service's run; false when
// ev isn't one.
func (r *svcRun) onRolloutEvent(ev engine.DeployEvent, now time.Time) bool {
	ensure := func() *engine.Rollout {
		if r.ro == nil {
			cand := "canary"
			if ev.Strategy == "blue-green" {
				cand = "candidate"
			}
			r.ro = &engine.Rollout{Strategy: ev.Strategy, State: "progressing", Versions: []engine.RolloutTrack{
				{Role: "stable", Version: ev.StableVersion}, {Role: cand, Version: firstNonEmpty(ev.Version, ev.CandidateVersion)},
			}}
		}
		if r.ro.Strategy == "" {
			r.ro.Strategy = ev.Strategy
		}
		return r.ro
	}
	finishRunning := func() {
		for _, s := range r.steps {
			if s.state == rsRunning {
				s.state, s.end = rsOK, now
			}
		}
	}
	switch ev.Event {
	case "rollout_step":
		ro := ensure()
		ro.Step, ro.Weight, ro.ElapsedSeconds = ev.Step, ev.Weight, ev.ElapsedSeconds
		ro.TotalSteps = max(ro.TotalSteps, ev.TotalSteps)
		r.roAt = now
		if ev.Status == "starting" {
			return true
		}
		label := rolloutStepLabel(ev)
		s := r.step(label)
		switch ev.Status {
		case "paused", "awaiting_promotion":
			ro.State = ev.Status
			if s.state != rsOK {
				if s.start.IsZero() {
					finishRunning()
					s.start = now
				}
				s.state, s.end = rsOK, now
			}
			r.paused = true
		default:
			ro.State = "progressing"
			if s.state == rsPending {
				finishRunning()
				s.state, s.start = rsRunning, now
			}
		}
	case "traffic_shift":
		ro := ensure()
		ro.Weight, ro.EffectiveWeight = ev.CandidateWeight, ev.EffectiveCandidateWeight
		if ev.Mechanism != "replicas" {
			ro.EffectiveWeight = ev.CandidateWeight
		}
		ro.PreviewService = ev.PreviewService
		line := fmt.Sprintf("traffic → %s %s · %s %s", firstNonEmpty(ev.CandidateVersion, "new"), pct(ev.CandidateWeight),
			firstNonEmpty(ev.StableVersion, "stable"), pct(ev.StableWeight))
		if ev.Mechanism == "replicas" && ev.EffectiveCandidateWeight != ev.CandidateWeight {
			line += fmt.Sprintf(" (serving %s)", pct(ev.EffectiveCandidateWeight))
		}
		r.addLog(line)
	case "analysis":
		ro := ensure()
		ro.LastAnalysis = &engine.RolloutAnalysis{Status: ev.Status, Checks: ev.Checks}
		var parts []string
		for _, c := range ev.Checks {
			g := "✓"
			if !c.OK {
				g = "✕"
			}
			parts = append(parts, g+" "+c.Name+firstNonEmpty(": "+c.Detail, ""))
		}
		r.addLog("analysis " + ev.Status + " — " + strings.Join(parts, "; "))
	case "promoted":
		ro := ensure()
		ro.State, ro.Weight, ro.EffectiveWeight = "idle", 100, 100
		r.paused = false
		r.addLog("promoted " + ev.Version + firstNonEmpty(" (was "+ev.PreviousVersion+")", ""))
	case "aborted":
		ro := ensure()
		ro.State = "idle"
		ro.LastState = "aborted"
		why := strings.ReplaceAll(firstNonEmpty(ev.Reason, "aborted"), "_", " ")
		r.reason = "The rollout was aborted (" + why + ")" + firstNonEmpty(": "+ev.Detail, "") +
			firstNonEmpty(" — traffic is back on "+ev.RestoredVersion, "") + "."
		r.addLog("aborted: " + why + firstNonEmpty(" — "+ev.Detail, ""))
	default:
		return false
	}
	return true
}

// rolloutLines are the bar and steps drawn under a service in the deploy.
func (r *svcRun) rolloutLines(w int, spin string, now time.Time) []string {
	ro := r.ro
	if ro == nil || ro.Strategy == "" || ro.Strategy == "rolling" {
		return nil
	}
	barW := clamp(w-40, 10, 32)
	share := candidateShare(ro)
	line := "     " + trafficBar(share, barW) + " " + theme.Dim.Render(pct(share))
	if c := ro.Candidate(); c != nil && c.Version != "" {
		line += theme.Dim.Render(" " + c.Version)
	}
	if ro.TotalSteps > 0 {
		line += "   " + stepDots(ro.Step, ro.TotalSteps)
	}
	out := []string{trunc(line, w)}
	if r.paused && ro.State != "idle" {
		what := "paused at " + pct(ro.Weight)
		if ro.State == "awaiting_promotion" {
			what = "preview ready"
		}
		out = append(out, "     "+theme.AccentFg.Render("‖ "+what)+theme.Dim.Render(" — p promotes, w watches"))
	}
	return out
}

// pausedRuns are the services whose rollout stopped at a step.
func (d *deployScreen) pausedRuns() []*svcRun {
	var out []*svcRun
	for _, r := range d.runs {
		if r.paused && r.state == rsOK {
			out = append(out, r)
		}
	}
	return out
}

// adoptRollout gives shared state the rollout the deploy saw, until the
// next status refresh brings the real one (so promote can ask right away).
func (d *deployScreen) adoptRollout(r *svcRun) {
	ss := d.env.State.Svc(r.key)
	if ss.Rollout.InProgress() || r.ro == nil {
		return
	}
	ro := *r.ro
	if ro.NextGate == nil && ro.State == "paused" {
		ro.NextGate = &engine.RolloutGate{Type: "manual"}
	}
	ss.Rollout, ss.RolloutAt = &ro, r.roAt
}
