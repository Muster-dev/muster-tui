package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Muster-dev/muster-tui/internal/proc"
)

// muster env / muster flag (docs/ENGINE-API.md "env and flags", muster ≥
// 0.8). These are local commands; secret values never appear in their
// output (fingerprints only) and muster-tui never asks for --reveal or
// --show-values.

// EnvKey is one key of `muster env list --json`.
type EnvKey struct {
	Key         string `json:"key"`
	Type        string `json:"type"`
	Source      string `json:"source"` // local, base, staging, flag <name>, (not set), …
	Secret      bool   `json:"secret"`
	Value       any    `json:"value"` // null for secrets
	Fingerprint string `json:"fingerprint"`
	Description string `json:"description"`
}

// NotSet reports a required key without a value.
func (k EnvKey) NotSet() bool { return k.Source == "(not set)" }

// EnvList is `muster env list --json`.
type EnvList struct {
	Env  string   `json:"env"`
	Keys []EnvKey `json:"keys"`
}

// EnvDiffKey is one row of `muster env diff A B --json`.
type EnvDiffKey struct {
	Key    string `json:"key"`
	Status string `json:"status"` // added, removed, changed, same, unknown
	Secret bool   `json:"secret"`
	A      any    `json:"a"` // null for secrets
	B      any    `json:"b"`
}

// EnvDiff is `muster env diff A B --json`.
type EnvDiff struct {
	A      string       `json:"a"`
	B      string       `json:"b"`
	Locked []any        `json:"locked"` // reasons the diff couldn't decrypt
	Keys   []EnvDiffKey `json:"keys"`
}

// EnvChange is one change inside a history event. For secrets Before/After
// are {"fp":"hmac:…"}.
type EnvChange struct {
	Key    string `json:"key"`
	Kind   string `json:"kind"` // config, secret, flag
	Op     string `json:"op"`   // add, update, remove, …
	Before any    `json:"before"`
	After  any    `json:"after"`
}

// EnvEvent is one entry of `muster env history --json`.
type EnvEvent struct {
	TS      string      `json:"ts"`
	Actor   string      `json:"actor"`
	Source  string      `json:"source"`
	Action  string      `json:"action"`
	Env     string      `json:"env"`
	Envs    []string    `json:"envs"`
	Message string      `json:"message"`
	GitSHA  string      `json:"git_sha"`
	Changes []EnvChange `json:"changes"`
}

// EnvIssue is an error or warning of `muster env check --json`.
type EnvIssue struct {
	Code    string `json:"code"`
	Key     string `json:"key"`
	Message string `json:"message"`
}

// EnvCheck is `muster env check --json`.
type EnvCheck struct {
	OK        bool       `json:"ok"`
	Env       string     `json:"env"`
	Decrypted bool       `json:"decrypted"`
	Errors    []EnvIssue `json:"errors"`
	Warnings  []EnvIssue `json:"warnings"`
}

// Flag is one flag of `muster flag list --json`.
type Flag struct {
	Name        string         `json:"name"`
	State       string         `json:"state"` // ENABLED, DISABLED
	Variant     string         `json:"variant"`
	Value       any            `json:"value"`
	Variants    map[string]any `json:"variants"`
	Type        string         `json:"type"` // bool, string, number, json
	EnvVar      string         `json:"env_var"`
	Source      string         `json:"source"` // env, base, local override
	Description string         `json:"description"`
}

// Bool reports whether a bool flag is on (false for other types).
func (f Flag) Bool() (on, ok bool) {
	if b, isBool := f.Value.(bool); isBool {
		return b, true
	}
	if f.Type == "bool" {
		switch strings.ToLower(fmt.Sprint(f.Value)) {
		case "true", "on":
			return true, true
		case "false", "off":
			return false, true
		}
	}
	return false, false
}

// LocalOverride reports a value from your own local.override.json.
func (f Flag) LocalOverride() bool { return f.Source == "local override" }

// FlagList is `muster flag list --json`.
type FlagList struct {
	Env   string `json:"env"`
	Flags []Flag `json:"flags"`
}

func envArgs(args []string, env string) []string {
	if env != "" {
		args = append(args, "--env", env)
	}
	return append(args, "--json")
}

// EnvList runs `muster env list [--env E] --json` (never --show-values).
func (e *Engine) EnvList(ctx context.Context, env string) (EnvList, error) {
	var r EnvList
	err := e.runJSON(ctx, &r, false, envArgs([]string{"env", "list"}, env)...)
	return r, err
}

// EnvDiff runs `muster env diff A B --json`.
func (e *Engine) EnvDiff(ctx context.Context, a, b string) (EnvDiff, error) {
	var r EnvDiff
	err := e.runJSON(ctx, &r, false, "env", "diff", a, b, "--json")
	return r, err
}

// EnvHistory runs `muster env history [--env E] --json` (oldest first).
func (e *Engine) EnvHistory(ctx context.Context, env string) ([]EnvEvent, error) {
	var r []EnvEvent
	err := e.runJSON(ctx, &r, false, envArgs([]string{"env", "history"}, env)...)
	return r, err
}

// EnvCheck runs `muster env check [--env E] --json`; it exits 1 when there
// are errors but still answers.
func (e *Engine) EnvCheck(ctx context.Context, env string) (EnvCheck, error) {
	var r EnvCheck
	err := e.runJSON(ctx, &r, true, envArgs([]string{"env", "check"}, env)...)
	return r, err
}

// FlagList runs `muster flag list [--env E] --json`.
func (e *Engine) FlagList(ctx context.Context, env string) (FlagList, error) {
	var r FlagList
	err := e.runJSON(ctx, &r, false, envArgs([]string{"flag", "list"}, env)...)
	return r, err
}

// FlagToggleArgs builds `muster flag toggle NAME [--env E] [--local]`.
func FlagToggleArgs(name, env string, local bool) []string {
	args := []string{"flag", "toggle", name}
	if env != "" {
		args = append(args, "--env", env)
	}
	if local {
		args = append(args, "--local")
	}
	return args
}

// FlagToggle flips a bool flag and returns what the CLI said (the command
// has no --json).
func (e *Engine) FlagToggle(ctx context.Context, name, env string, local bool) (string, error) {
	out, err := proc.Output(e.Command(ctx, FlagToggleArgs(name, env, local)...))
	if err != nil {
		return "", classify(err)
	}
	return strings.TrimSpace(proc.StripANSI(string(out))), nil
}

// Environments lists a project's muster env environments the way the CLI
// does (_env_list_envs): the schema's "environments", then any env with a
// file in .muster/env. There's no
// `env envs --json` yet (docs/ENGINE-GAPS.md).
func Environments(projectDir string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(n string) {
		if n != "" && n != "base" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	if b, err := os.ReadFile(filepath.Join(projectDir, "muster.env.schema.json")); err == nil {
		var sc struct {
			Environments []string `json:"environments"`
		}
		if json.Unmarshal(b, &sc) == nil {
			for _, n := range sc.Environments {
				add(n)
			}
		}
	}
	var files []string
	for _, pat := range []string{"*.config.json", "*.secrets.json", "*.flags.json"} {
		m, _ := filepath.Glob(filepath.Join(projectDir, ".muster", "env", pat))
		files = append(files, m...)
	}
	sort.Strings(files)
	for _, f := range files {
		b := filepath.Base(f)
		add(b[:strings.Index(b, ".")])
	}
	return out
}

// Display renders a non-secret env/flag value for a table: strings as they
// are, everything else as compact JSON, null as "".
func Display(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case map[string]any:
		if fp, ok := x["fp"].(string); ok {
			return SecretMask(fp)
		}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// SecretMask renders a secret by its fingerprint: ‹secret:1a2b3c4d›.
func SecretMask(fp string) string {
	fp = strings.TrimPrefix(fp, "hmac:")
	if len(fp) > 8 {
		fp = fp[:8]
	}
	if fp == "" {
		return "‹secret›"
	}
	return "‹secret:" + fp + "›"
}
