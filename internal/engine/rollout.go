package engine

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
)

// FlexInt is an integer that may arrive as a number, a numeric string or
// null (revisions come from kubectl annotations).
type FlexInt int

// UnmarshalJSON accepts 13, "13" and null.
func (f *FlexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		*f = 0
		return nil
	}
	*f = FlexInt(n)
	return nil
}

// Rollout is the rollout object of `status --json` (services.<svc>.rollout),
// `rollout status --json` and the rollout_state stream (docs/ENGINE-API.md
// "Rollout object", muster ≥ 0.8).
type Rollout struct {
	// State: progressing, paused (canary manual step), awaiting_promotion
	// (blue-green preview up), degraded, or idle (rollout status only).
	State     string `json:"state"`
	LastState string `json:"last_state"` // idle objects: complete, aborted, …
	// Strategy: blue-green, canary, or rolling (a plain rolling update with
	// several live ReplicaSets).
	Strategy         string           `json:"strategy"`
	TrafficMechanism string           `json:"traffic_mechanism"` // replicas, service-selector
	Step             int              `json:"step"`
	TotalSteps       int              `json:"total_steps"`
	Weight           float64          `json:"weight"`           // target candidate weight
	EffectiveWeight  float64          `json:"effective_weight"` // canary: share of ready pods
	StartedAt        string           `json:"started_at"`
	ElapsedSeconds   int              `json:"elapsed_seconds"`
	PreviewService   string           `json:"preview_service"`
	NextGate         *RolloutGate     `json:"next_gate"`
	Versions         []RolloutTrack   `json:"versions"`
	LastAnalysis     *RolloutAnalysis `json:"last_analysis"`
}

// RolloutGate is what lets the rollout continue.
type RolloutGate struct {
	Type             string   `json:"type"` // manual, promotion, timer
	NextWeight       *float64 `json:"next_weight"`
	RemainingSeconds *int     `json:"remaining_seconds"`
}

// RolloutTrack is one version taking part in a rollout (stable, canary,
// candidate; for rolling updates one per ReplicaSet).
type RolloutTrack struct {
	Role            string    `json:"role"`  // stable, canary, candidate
	Track           string    `json:"track"` // stable, canary, blue, green, rs-<rev>
	Deployment      string    `json:"deployment"`
	ReplicaSet      string    `json:"replicaset"`
	Version         string    `json:"version"`
	Image           string    `json:"image"`
	Revision        FlexInt   `json:"revision"`
	Replicas        *Replicas `json:"replicas"`
	Weight          *float64  `json:"weight"`
	EffectiveWeight *float64  `json:"effective_weight"`
	Health          string    `json:"health"` // healthy, progressing, scaled_down
}

// RolloutAnalysis is the last gate evaluation.
type RolloutAnalysis struct {
	Status    string         `json:"status"` // pass, fail
	CheckedAt string         `json:"checked_at"`
	Checks    []RolloutCheck `json:"checks"`
}

// RolloutCheck is one analysis check.
type RolloutCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// InProgress reports whether a rollout is running (not idle).
func (r *Rollout) InProgress() bool {
	return r != nil && r.State != "" && r.State != "idle"
}

// Promotable reports a blue-green or canary rollout in progress (promote
// and abort act on it; a plain rolling update finishes on its own).
func (r *Rollout) Promotable() bool {
	return r.InProgress() && (r.Strategy == "blue-green" || r.Strategy == "canary")
}

// Stable returns the serving (old) version, nil when there is none.
func (r *Rollout) Stable() *RolloutTrack {
	if r == nil {
		return nil
	}
	for i := range r.Versions {
		if r.Versions[i].Role == "stable" {
			return &r.Versions[i]
		}
	}
	return nil
}

// Candidate returns the new version (canary track or blue-green preview).
func (r *Rollout) Candidate() *RolloutTrack {
	if r == nil {
		return nil
	}
	for i := range r.Versions {
		if role := r.Versions[i].Role; role == "canary" || role == "candidate" {
			return &r.Versions[i]
		}
	}
	return nil
}

// RolloutStatusResult is `muster rollout status --json`.
type RolloutStatusResult struct {
	Project   string             `json:"project"`
	CheckedAt string             `json:"checked_at"`
	Services  map[string]Rollout `json:"services"`
}

// RolloutStatus runs `muster rollout status [svc…] --json`.
func (e *Engine) RolloutStatus(ctx context.Context, services ...string) (RolloutStatusResult, error) {
	var r RolloutStatusResult
	args := append([]string{"rollout", "status"}, services...)
	err := e.runJSON(ctx, &r, false, append(args, "--json")...)
	return r, err
}

// RolloutWatch runs `muster rollout status <svc> --watch --json`: one
// rollout_state event per service per poll, ending when no rollout is in
// progress.
func (e *Engine) RolloutWatch(ctx context.Context, svc string, interval int) (*DeployStream, error) {
	args := []string{"rollout", "status"}
	if svc != "" {
		args = append(args, svc)
	}
	args = append(args, "--watch", "--json")
	if interval > 0 {
		args = append(args, "--interval", strconv.Itoa(interval))
	}
	return e.Stream(ctx, args...)
}

// PromoteOptions picks how far `muster promote` goes.
type PromoteOptions struct {
	To   int  // canary: go to this weight and pause (0 = next step)
	Full bool // straight to 100%
}

// PromoteArgs builds the `muster promote` command line.
func PromoteArgs(svc string, opt PromoteOptions) []string {
	args := []string{"promote", svc, "--json"}
	switch {
	case opt.Full:
		args = append(args, "--full")
	case opt.To > 0:
		args = append(args, "--to", strconv.Itoa(opt.To))
	}
	return args
}

// Promote runs `muster promote <svc> --json [--to N | --full]` (NDJSON
// rollout events and a final done; --json implies --yes).
func (e *Engine) Promote(ctx context.Context, svc string, opt PromoteOptions) (*DeployStream, error) {
	return e.Stream(ctx, PromoteArgs(svc, opt)...)
}

// AbortRollout runs `muster abort <svc> --json`: 100% traffic back to
// stable, candidate to 0.
func (e *Engine) AbortRollout(ctx context.Context, svc string) (*DeployStream, error) {
	return e.Stream(ctx, "abort", svc, "--json")
}

// RolloutOf decodes the "rollout" field of a rollout_state event.
func (ev DeployEvent) RolloutOf() *Rollout {
	if ev.Rollout != nil {
		return ev.Rollout
	}
	var m struct {
		Rollout *Rollout `json:"rollout"`
	}
	if json.Unmarshal(ev.Raw, &m) == nil {
		return m.Rollout
	}
	return nil
}

// PauseText is the pause of a rollout_step event: "manual", "30s" or "".
func (ev DeployEvent) PauseText() string {
	s := strings.TrimSpace(string(ev.PauseRaw))
	if s == "" || s == "null" {
		return ""
	}
	if n, err := strconv.Atoi(s); err == nil {
		return strconv.Itoa(n) + "s"
	}
	return strings.Trim(s, `"`)
}
