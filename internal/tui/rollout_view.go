package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Muster-dev/muster-tui/internal/engine"
	"github.com/Muster-dev/muster-tui/internal/theme"
)

// The rollout card: what's rolling out, how far it got, where traffic goes
// and what lets it continue. Used by the rollout screen, the service
// detail, the dashboard (one compact line per rollout) and the deploy
// screen (bar + steps under the service).

// Rollout glyphs. The bar's two halves differ in shape, not only colour.
const (
	barNew   = "█"
	barOld   = "░"
	dotDone  = "●"
	dotTodo  = "○"
	dotLink  = "─"
	glyphTgt = "▲"
)

func strategyLabel(s string) string {
	switch s {
	case "canary":
		return "Canary"
	case "blue-green":
		return "Blue-green"
	case "rolling", "":
		return "Rolling update"
	}
	return capitalize(s)
}

func pct(f float64) string { return fmt.Sprintf("%.0f%%", f) }

// imageTag is the last path segment of an image reference
// ("registry.acme.dev/api:v1.4.1" → "api:v1.4.1"); digests are shortened.
func imageTag(img string) string {
	if img == "" {
		return ""
	}
	if i := strings.LastIndex(img, "/"); i >= 0 {
		img = img[i+1:]
	}
	if i := strings.Index(img, "@sha256:"); i >= 0 && len(img) > i+15 {
		img = img[:i+15]
	}
	return img
}

// midTrunc shortens s to w cells keeping both ends ("api:v1.4.2-rc…a1f").
func midTrunc(s string, w int) string {
	if w <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	if w < 5 {
		return trunc(s, w)
	}
	left := (w - 1) * 2 / 3
	return string(r[:left]) + "…" + string(r[len(r)-(w-1-left):])
}

// versionLabel is a short version for lists: the version, else the image
// tag, else the short commit.
func versionLabel(version, image, commit string, w int) string {
	v := firstNonEmpty(version, imageTag(image), shortSHA(commit))
	return midTrunc(v, w)
}

// rolloutStateText is the state half of the headline ("paused at 25%").
func rolloutStateText(ro *engine.Rollout) string {
	switch ro.State {
	case "paused":
		return "paused at " + pct(ro.Weight)
	case "awaiting_promotion":
		return "preview ready"
	case "degraded":
		return "degraded — a check failed"
	case "progressing":
		if ro.Strategy == "rolling" {
			if c := ro.Candidate(); c != nil && c.Replicas != nil {
				return fmt.Sprintf("%d of %d new pods ready", c.Replicas.Ready, c.Replicas.Desired)
			}
			return "in progress"
		}
		if ro.Strategy == "blue-green" {
			return "starting the preview"
		}
		return "shifting to " + pct(ro.Weight)
	case "idle", "":
		if ro.LastState != "" && ro.LastState != "complete" {
			return "idle · last " + strings.ReplaceAll(ro.LastState, "_", " ")
		}
		return "idle"
	}
	return strings.ReplaceAll(ro.State, "_", " ")
}

// rolloutHeadline: "Canary · paused at 25%", styled.
func rolloutHeadline(ro *engine.Rollout, spin string) string {
	st := rolloutStateText(ro)
	var s string
	switch ro.State {
	case "degraded":
		s = theme.Err.Render(st)
	case "paused", "awaiting_promotion":
		s = theme.AccentFg.Render(st)
	case "progressing":
		s = theme.AccentFg.Render(spin + " " + st)
	default:
		s = theme.Dim.Render(st)
	}
	return theme.Title.Render(strategyLabel(ro.Strategy)) + theme.Dim.Render(" · ") + s
}

// roleLabel names a track for people: Stable/Canary, Live/Preview
// (blue-green, with the colour), Old/New (rolling).
func roleLabel(ro *engine.Rollout, t engine.RolloutTrack) string {
	switch ro.Strategy {
	case "blue-green":
		role := "Live"
		if t.Role != "stable" {
			role = "Preview"
		}
		if t.Track != "" {
			role += " · " + t.Track
		}
		return role
	case "rolling":
		role := "New"
		if t.Role == "stable" {
			role = "Old"
		}
		if t.Track != "" {
			role += " · " + t.Track
		}
		return role
	}
	if t.Role == "stable" {
		return "Stable"
	}
	return capitalize(firstNonEmpty(t.Role, "candidate"))
}

func trackGlyph(health, spin string) string {
	switch health {
	case "healthy":
		return theme.OK.Render(theme.GlyphHealthy)
	case "progressing":
		return theme.AccentFg.Render(spin)
	case "scaled_down":
		return theme.Dim.Render(theme.GlyphUnknown)
	case "unhealthy", "failed":
		return theme.Err.Render(theme.GlyphUnhealthy)
	}
	return theme.Dim.Render(theme.GlyphUnknown)
}

// trackWeight is the share a track actually serves (effective first).
func trackWeight(t engine.RolloutTrack) (float64, bool) {
	if t.EffectiveWeight != nil {
		return *t.EffectiveWeight, true
	}
	if t.Weight != nil {
		return *t.Weight, true
	}
	return 0, false
}

// candidateShare is the candidate's effective traffic share.
func candidateShare(ro *engine.Rollout) float64 {
	if ro.Strategy == "blue-green" {
		if c := ro.Candidate(); c != nil {
			if w, ok := trackWeight(*c); ok {
				return w
			}
		}
		return 0
	}
	if ro.EffectiveWeight > 0 || ro.Weight == 0 {
		return ro.EffectiveWeight
	}
	return ro.Weight
}

// trafficBar draws the candidate's share (filled, from the left) against
// the rest (shaded) in w cells.
func trafficBar(share float64, w int) string {
	if w <= 0 {
		return ""
	}
	n := int(math.Round(clampF(share, 0, 100) / 100 * float64(w)))
	if share > 0 && n == 0 {
		n = 1
	}
	if share < 100 && n == w && w > 1 {
		n = w - 1
	}
	return theme.AccentFg.Render(strings.Repeat(barNew, n)) + theme.Rule.Render(strings.Repeat(barOld, w-n))
}

func clampF(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

// stepDots: "●─●─○─○" for step 2 of 4.
func stepDots(step, total int) string {
	if total <= 0 {
		return ""
	}
	var b strings.Builder
	for i := 1; i <= total; i++ {
		if i > 1 {
			l := theme.Rule.Render(dotLink)
			if i <= step {
				l = theme.AccentFg.Render(dotLink)
			}
			b.WriteString(l)
		}
		if i <= step {
			b.WriteString(theme.AccentFg.Render(dotDone))
		} else {
			b.WriteString(theme.Rule.Render(dotTodo))
		}
	}
	return b.String()
}

// rolloutElapsed counts on from when the object was read.
func rolloutElapsed(ro *engine.Rollout, at, now time.Time) time.Duration {
	d := time.Duration(ro.ElapsedSeconds) * time.Second
	if !at.IsZero() && now.After(at) {
		d += now.Sub(at)
	}
	return d
}

// gateText says what lets the rollout continue, with the key that does it.
func gateText(ro *engine.Rollout, at, now time.Time) (key, text string) {
	if ro.State == "degraded" {
		return "a", "abort — or fix it and promote"
	}
	g := ro.NextGate
	if g == nil {
		return "", ""
	}
	switch g.Type {
	case "manual":
		if g.NextWeight != nil {
			if *g.NextWeight >= 100 {
				return "p", "promote to 100%"
			}
			return "p", "promote to " + pct(*g.NextWeight)
		}
		return "p", "promote to the next step"
	case "promotion":
		to := "the new version"
		if c := ro.Candidate(); c != nil && c.Track != "" {
			to = c.Track
		}
		return "p", "promote — switch all traffic to " + to
	case "timer":
		if g.RemainingSeconds != nil {
			left := time.Duration(*g.RemainingSeconds)*time.Second - now.Sub(at)
			if at.IsZero() {
				left = time.Duration(*g.RemainingSeconds) * time.Second
			}
			next := "next step"
			if g.NextWeight != nil {
				next = "to " + pct(*g.NextWeight)
			}
			if left <= 0 {
				return "", next + " any moment"
			}
			return "", fmt.Sprintf("%s in %s", next, dur(left.Round(time.Second)))
		}
		return "", "next step soon"
	}
	return "", ""
}

// analysisText: "✓ pod_stability  ✓ health".
func analysisText(a *engine.RolloutAnalysis) string {
	if a == nil || len(a.Checks) == 0 {
		return ""
	}
	var parts []string
	for _, c := range a.Checks {
		if c.OK {
			parts = append(parts, theme.OK.Render(theme.GlyphOK)+" "+c.Name)
		} else {
			parts = append(parts, theme.Err.Render(theme.GlyphFail)+" "+c.Name)
		}
	}
	return strings.Join(parts, "  ")
}

// rolloutCard holds what the card needs to draw itself.
type rolloutCard struct {
	ro      *engine.Rollout
	at, now time.Time
	spin    string
	// share overrides the candidate's drawn traffic share while it
	// animates toward the real value (<0 = draw the real value).
	share   float64
	compact bool // fewer rows (service detail on short terminals)
	hints   func([]KeyHelp) string
}

// lines renders the card body (no surface) in w cells.
func (c rolloutCard) lines(w int) []string {
	ro := c.ro
	var out []string
	right := ""
	if ro.InProgress() && ro.Strategy != "rolling" && (ro.ElapsedSeconds > 0 || !c.at.IsZero()) {
		right = theme.Dim.Render(dur(rolloutElapsed(ro, c.at, c.now).Round(time.Second)))
	}
	out = append(out, spread(rolloutHeadline(ro, c.spin), right, w))
	if !c.compact {
		out = append(out, "")
	}

	// One row per version: glyph, role, version, image tag, pods, share.
	labelW := 7
	for _, t := range ro.Versions {
		labelW = max(labelW, width(roleLabel(ro, t)))
	}
	labelW = min(labelW, 16)
	verW := 8
	for _, t := range ro.Versions {
		verW = max(verW, width(t.Version))
	}
	verW = min(verW, 18)
	podsW, shareW := 9, 5
	// "  ● " label "  " version "  " tag "  " pods " " share
	tagW := w - 4 - labelW - 2 - verW - 2 - 2 - podsW - 1 - shareW
	for _, t := range ro.Versions {
		pods := ""
		if r := t.Replicas; r != nil {
			pods = fmt.Sprintf("%d/%d pods", r.Ready, r.Desired)
			if r.Ready < r.Desired {
				pods = theme.Warning.Render(pods)
			}
		}
		share := ""
		if sw, ok := trackWeight(t); ok {
			share = pct(sw)
		}
		row := "  " + trackGlyph(t.Health, c.spin) + " " + fit(theme.Dim.Render(roleLabel(ro, t)), labelW) + "  " +
			fit(theme.Base.Render(midTrunc(t.Version, verW)), verW) + "  "
		if tagW >= 8 {
			row += fit(theme.Dim.Render(midTrunc(imageTag(t.Image), tagW)), tagW)
		} else {
			row += strings.Repeat(" ", max(tagW, 0))
		}
		row += "  " + fit(pods, podsW) + " " + fitLeft(share, shareW)
		out = append(out, row)
	}
	if ro.State == "idle" || ro.State == "" {
		return out
	}

	key := func(k string) int { return width(k) }
	labW := 9
	kv := func(k, v string) { out = append(out, "  "+fit(theme.Dim.Render(k), labW)+v) }
	barW := clamp(w-2-labW-1, 10, 56)

	if !c.compact {
		out = append(out, "")
	}
	share := candidateShare(ro)
	drawn := share
	if c.share >= 0 {
		drawn = c.share
	}
	label := "Traffic"
	if ro.Strategy == "rolling" {
		label = "Pods"
	}
	if ro.Strategy == "blue-green" {
		// Traffic is all on one colour: say which.
		live := "the live version"
		if drawn >= 50 {
			if c := ro.Candidate(); c != nil && c.Track != "" {
				live = c.Track
			}
		} else if st := ro.Stable(); st != nil && st.Track != "" {
			live = st.Track
		}
		kv(label, trafficBar(drawn, clamp(barW-16, 10, 40))+theme.Dim.Render("  all on "+live))
	} else {
		kv(label, trafficBar(drawn, barW))
	}
	// Target vs effective, when they differ (canary with few replicas).
	if ro.Strategy == "canary" && math.Abs(ro.Weight-ro.EffectiveWeight) >= 0.5 {
		col := int(math.Round(clampF(ro.Weight, 0, 100) / 100 * float64(barW)))
		col = clamp(col-1, 0, barW-1)
		note := theme.AccentFg.Render(glyphTgt) + theme.Dim.Render(" target "+pct(ro.Weight)+" · serving "+pct(ro.EffectiveWeight))
		if c := ro.Candidate(); c != nil && c.Replicas != nil {
			total := c.Replicas.Ready
			if s := ro.Stable(); s != nil && s.Replicas != nil {
				total += s.Replicas.Ready
			}
			if total > 0 {
				note += theme.Dim.Render(fmt.Sprintf(" (%d of %d pods)", c.Replicas.Ready, total))
			}
		}
		room := w - 2 - labW
		if col+key(note) <= room {
			out = append(out, "  "+strings.Repeat(" ", labW+col)+note)
		} else {
			// No room after the marker: the words go before it.
			words := strings.TrimPrefix(stripANSI(note), glyphTgt+" ")
			left := max(col-width(words)-1, 0)
			out = append(out, "  "+strings.Repeat(" ", labW+left)+theme.Dim.Render(trunc(words, col-left))+" "+theme.AccentFg.Render(glyphTgt))
		}
	}
	if ro.Strategy == "blue-green" && ro.PreviewService != "" {
		kv("Preview", theme.Base.Render(ro.PreviewService)+theme.Dim.Render("  try the new version here first"))
	}
	if ro.TotalSteps > 0 {
		kv("Step", stepDots(ro.Step, ro.TotalSteps)+"  "+fmt.Sprintf("%d of %d", ro.Step, ro.TotalSteps))
	}
	if k, t := gateText(ro, c.at, c.now); t != "" {
		v := theme.Base.Render(t)
		if k != "" && c.hints != nil {
			v = c.hints([]KeyHelp{{k, t}})
		}
		kv("Next", v)
	}
	if a := ro.LastAnalysis; a != nil && !c.compact {
		v := analysisText(a)
		if t, err := time.Parse(time.RFC3339, a.CheckedAt); err == nil && !c.now.IsZero() {
			v += theme.Dim.Render("   " + ago(t, c.now))
		}
		if a.Status == "fail" {
			for _, ch := range a.Checks {
				if !ch.OK && ch.Detail != "" {
					v += theme.Dim.Render(" — " + ch.Detail)
					break
				}
			}
		}
		kv("Checks", v)
	}
	return out
}

// compactRollout is one dashboard line: "api  Canary · paused at 25%
// ██░░░░ 20%  step 1/4  next: promote to 50%".
func compactRollout(svc string, ro *engine.Rollout, at, now time.Time, spin string, nameW, w int) string {
	head := rolloutHeadline(ro, spin)
	bar := trafficBar(candidateShare(ro), 12) + " " + theme.Dim.Render(fitLeft(pct(candidateShare(ro)), 4))
	line := fit(svc, nameW) + "  " + fit(head, 34) + "  " + bar
	if ro.TotalSteps > 0 {
		line += theme.Dim.Render(fmt.Sprintf("  step %d/%d", ro.Step, ro.TotalSteps))
	}
	if _, t := gateText(ro, at, now); t != "" && width(line)+4+width(t) <= w {
		line += theme.Dim.Render("  · " + t)
	}
	return trunc(line, w)
}

// idleVersion is the compact "v1.4.1  api:v1.4.1 · rev 13 · canary" line
// for a service that isn't rolling anything out.
func idleVersion(ss *SvcState) string {
	v := ss.Running()
	if v == "" {
		return ""
	}
	var parts []string
	if tag := imageTag(ss.Image); tag != "" {
		parts = append(parts, midTrunc(tag, 40))
	}
	if ss.Revision > 0 {
		parts = append(parts, fmt.Sprintf("rev %d", ss.Revision))
	}
	if ss.Strategy != "" {
		parts = append(parts, strategyLabel(ss.Strategy))
	}
	out := theme.Base.Render(v)
	if len(parts) > 0 {
		out += "  " + theme.Dim.Render(strings.Join(parts, " · "))
	}
	return out
}
