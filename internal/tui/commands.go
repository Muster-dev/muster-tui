package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/Muster-dev/muster-tui/internal/engine"
	"github.com/Muster-dev/muster-tui/internal/fleet"
	"github.com/Muster-dev/muster-tui/internal/prompt"
	tea "github.com/charmbracelet/bubbletea"
)

// needsArg reports whether line names a command that still needs its
// required argument (so Enter on a completion shouldn't run it yet).
func needsArg(line string) bool {
	f := strings.Fields(strings.TrimPrefix(line, "/"))
	if len(f) != 1 {
		return false
	}
	c, ok := prompt.Lookup(strings.ToLower(f[0]))
	if !ok {
		return false
	}
	switch c.Args {
	case prompt.ArgMachine, prompt.ArgContainer, prompt.ArgSub:
		return true
	}
	return false
}

// execute parses and runs a command line.
func (m *Model) execute(line string, fromPrompt bool) tea.Cmd {
	ctx := m.env.State.PromptContext()
	p, err := prompt.Parse(line, ctx)
	if err != nil {
		var pe *prompt.Error
		if errors.As(err, &pe) {
			if fromPrompt {
				// Show the problem (and the fix) in the palette.
				pal := newPalette(m.env, m.activeScreen(), m.hist, line)
				pal.errMsg, pal.suggestion = pe.Msg, pe.Suggestion
				m.overlay = pal
				return nil
			}
			return m.setToast(lvlErr, pe.Error())
		}
		return m.setToast(lvlErr, err.Error())
	}
	if fromPrompt {
		m.hist.Add(line)
	}
	return m.run(p)
}

func (m *Model) needProject() tea.Cmd {
	if m.env.State.Project != nil {
		return nil
	}
	return m.setToast(lvlWarn, "No muster.json here — type setup to create one")
}

func (m *Model) needEngine() tea.Cmd {
	if m.env.Engine != nil {
		return nil
	}
	msg := "The muster CLI isn't installed"
	if m.env.EngineErr != nil {
		msg = m.env.EngineErr.Error()
	}
	return m.setToast(lvlErr, msg)
}

// needV07 refuses a feature the installed muster CLI is too old for.
func (m *Model) needV07(feature string) tea.Cmd {
	c := m.env.State.Caps
	if c.EngineAPI || m.env.Engine == nil {
		return nil
	}
	have := "an older muster"
	if c.Known {
		have = "muster " + c.Version.String()
	}
	return m.setToast(lvlWarn, "`"+feature+"` needs muster "+engine.EngineAPIVersion+" or newer (you have "+have+") — update with: muster update")
}

// pickService resolves the single service a command acts on.
func (m *Model) pickService(p prompt.Parsed) (string, tea.Cmd) {
	if len(p.Args) > 0 {
		return p.Args[0], nil
	}
	keys := m.env.State.ServiceKeys()
	if len(keys) == 1 {
		return keys[0], nil
	}
	// Use the service whose screen is open.
	if s, ok := m.activeScreen().(*serviceScreen); ok {
		return s.svc, nil
	}
	// Ask in the palette, which lists the services.
	return "", m.openPalette(p.Cmd.Name + " ")
}

func (m *Model) run(p prompt.Parsed) tea.Cmd {
	e := m.env
	switch p.Cmd.Name {
	case "demo":
		if e.Tasks.Foreground() != nil {
			return m.setToast(lvlInfo, "Finish the current task before starting the tour")
		}
		m.tour = NewDemo(e.NoMouse)
		m.tour.w, m.tour.h = m.w, m.h
		return nil
	case "quit":
		if t := e.Tasks.Foreground(); t != nil {
			m.overlay = newConfirm(e, confirmMsg{title: "Quit while “" + t.Label + "” is running?", body: []string{"It will be cancelled."}, yes: "Quit", onYes: func() tea.Msg { e.Tasks.CancelAll(); return tea.QuitMsg{} }})
			return nil
		}
		e.Tasks.CancelAll()
		return tea.Quit
	case "help":
		m.overlay = newHelp(e, m.activeScreen())
		return nil
	case "palette":
		return m.openPalette("")
	case "back":
		return m.back()
	case "dashboard":
		return m.open(m.screens["dashboard"])

	case "deploy", "dry-run":
		if c := firstCmd(m.needProject(), m.needEngine()); c != nil {
			return c
		}
		svcs := p.Args
		if len(svcs) == 1 && (svcs[0] == "all" || svcs[0] == "everything") {
			svcs = nil
		}
		if n := len(e.State.HookChanges); n > 0 && !p.Has("--dry-run") {
			return m.open(newApproval(e, "deploy "+strings.Join(p.Args, " ")))
		}
		if d, ok := m.screens["deploy"].(*deployScreen); ok && d.running() {
			return m.setToast(lvlWarn, "A deploy is already running — Esc cancels it")
		}
		return m.open(newDeploy(e, svcs, p.Has("--dry-run"), p.Has("--force"), len(svcs) > 0))
	case "retry", "skip", "abort":
		if d, ok := m.screens["deploy"].(*deployScreen); ok {
			m.active = "deploy"
			ns, cmd := d.recover(p.Cmd.Name)
			m.screens["deploy"] = ns
			return cmd
		}
		if p.Cmd.Name == "abort" {
			if t := e.Tasks.Foreground(); t != nil {
				e.Tasks.Cancel(t.ID)
				return m.setToast(lvlWarn, "Cancelled: "+t.Label)
			}
		}
		return m.setToast(lvlInfo, "Nothing to "+p.Cmd.Name)
	case "rollback":
		if c := firstCmd(m.needProject(), m.needEngine()); c != nil {
			return c
		}
		svc, c := m.pickService(p)
		if svc == "" {
			return c
		}
		if d, ok := m.screens["deploy"].(*deployScreen); ok && d.failedService() == svc {
			m.active = "deploy"
			ns, cmd := d.recover("rollback")
			m.screens["deploy"] = ns
			return cmd
		}
		m.overlay = newConfirm(e, confirmMsg{
			title: "Roll back " + svc + "?",
			body:  []string{"Runs .muster/hooks/" + svc + "/rollback.sh to restore the previous version."},
			yes:   "Roll back",
			onYes: nav(rollbackOutput(e, svc)),
		})
		return nil
	case "restart":
		if c := m.needProject(); c != nil {
			return c
		}
		svc, c := m.pickService(p)
		if svc == "" {
			return c
		}
		if e.V07() && e.Engine != nil {
			m.overlay = newConfirm(e, confirmMsg{
				title: "Restart " + svc + "?",
				body: []string{"Runs muster restart " + svc + ": its restart hook, or kubectl rollout restart / docker compose restart / docker restart for its stack.",
					"Stacks without a restart are redeployed instead (no rollback)."},
				yes:   "Restart",
				onYes: nav(restartOutput(e, svc)),
			})
			return nil
		}
		return m.restart(svc)
	case "rollout":
		if c := firstCmd(m.needProject(), m.needEngine()); c != nil {
			return c
		}
		if len(p.Args) > 0 {
			return m.open(newRolloutScreen(e, p.Args[0], nil))
		}
		if r := e.State.Rollouts(); len(r) == 1 {
			return m.open(newRolloutScreen(e, r[0], nil))
		}
		return m.open(newRolloutScreen(e, "", nil))
	case "promote", "abort rollout":
		if c := firstCmd(m.needProject(), m.needEngine()); c != nil {
			return c
		}
		svc := ""
		if len(p.Args) > 0 {
			svc = p.Args[0]
		} else if r := e.State.Rollouts(); len(r) == 1 {
			svc = r[0]
		} else if s, ok := m.activeScreen().(*rolloutScreen); ok && s.cur() != "" {
			svc = s.cur()
		} else if s, ok := m.activeScreen().(*serviceScreen); ok {
			svc = s.svc
		} else {
			return m.openPalette(p.Cmd.Name + " ")
		}
		if p.Cmd.Name == "promote" {
			if p.Has("--full") {
				if c := needRollouts(e, "promote"); c != nil {
					return c
				}
				return func() tea.Msg {
					return rolloutRunMsg{svc: svc, action: rolloutAction{kind: "promote", opt: engine.PromoteOptions{Full: true}}}
				}
			}
			return promoteFlow(e, svc)
		}
		return abortFlow(e, svc)
	case "env", "flags":
		if c := firstCmd(m.needProject(), m.needEngine()); c != nil {
			return c
		}
		tab := envTabKeys
		if p.Cmd.Name == "flags" {
			tab = envTabFlags
		}
		envName := ""
		if len(p.Args) > 0 {
			envName = p.Args[0]
		}
		if s, ok := m.screens["env"].(*envScreen); ok {
			s.tab = tab
			if envName != "" {
				s.setEnv(envName)
			}
			return tea.Batch(m.open(s), s.loadTab())
		}
		return m.open(newEnvScreen(e, tab, envName))
	case "flag toggle":
		if c := firstCmd(m.needProject(), m.needEngine(), needEnvFlags(e, "flag toggle")); c != nil {
			return c
		}
		if len(p.Args) == 0 {
			return m.openPalette("flag toggle ")
		}
		f := p.Args
		envName := ""
		if len(f) > 1 {
			envName = f[1]
		} else if s, ok := m.screens["env"].(*envScreen); ok {
			envName = s.name
		} else if fl := e.State.Flags; fl != nil {
			envName = fl.Env
		}
		return toggleFlagFlow(e, f[0], envName, false)
	case "explain":
		if c := firstCmd(m.needProject(), m.needEngine(), m.needV07("explain")); c != nil {
			return c
		}
		svc := ""
		if len(p.Args) > 0 {
			svc = p.Args[0]
		}
		return m.open(newExplainScreen(e, svc))
	case "ask":
		if c := firstCmd(m.needProject(), m.needEngine(), m.needV07("ask")); c != nil {
			return c
		}
		q := ""
		if len(p.Args) > 0 {
			q = p.Args[0]
		}
		// A running session is still there: go back to it.
		if a, ok := m.screens["ask"].(*askScreen); ok && a.live() && q == "" {
			return m.open(a)
		}
		if a, ok := m.screens["ask"].(*askScreen); ok && a.live() {
			return m.setToast(lvlWarn, "The assistant is still answering — type ask to go back to it, Esc there stops it")
		}
		return m.open(newAsk(e, q))
	case "logs":
		if c := m.needProject(); c != nil {
			return c
		}
		svc, c := m.pickService(p)
		if svc == "" {
			return c
		}
		return m.open(newServiceLogs(e, svc))
	case "open":
		if c := m.needProject(); c != nil {
			return c
		}
		svc, c := m.pickService(p)
		if svc == "" {
			return c
		}
		return m.open(newServiceScreen(e, svc))
	case "status":
		if c := m.needProject(); c != nil {
			return c
		}
		return tea.Batch(e.loadStatus(), m.setToast(lvlInfo, "Checking health…"), m.open(m.screens["dashboard"]))
	case "history":
		if c := m.needProject(); c != nil {
			return c
		}
		s := newHistoryScreen(e)
		if len(p.Args) > 0 {
			s.svcFilter = p.Args[0]
		}
		return m.open(s)
	case "doctor":
		if c := firstCmd(m.needProject(), m.needEngine()); c != nil {
			return c
		}
		return m.open(newDoctorScreen(e, p.Has("--fix")))
	case "docker":
		return m.open(newDockerScreen(e, 0))
	case "images":
		return m.open(newDockerScreen(e, 1))
	case "volumes":
		return m.open(newDockerScreen(e, 2))
	case "prune":
		s := newDockerScreen(e, 3)
		what := "images"
		if len(p.Args) > 0 {
			what = p.Args[0]
		}
		s.pendingPrune = what
		return m.open(s)
	case "exec":
		if e.Docker == nil {
			return m.setToast(lvlErr, "Docker isn't installed")
		}
		return m.execProcess(e.Docker.ShellCmd(p.Args[0]), func(err error) tea.Msg {
			return execDone("Shell in "+p.Args[0], err)
		})
	case "servers":
		return m.open(newServers(e))
	case "server":
		if _, ok := e.State.Fleet.Find(p.Args[0]); !ok {
			return m.setToast(lvlErr, "No server called "+p.Args[0])
		}
		return m.open(newServerScreen(e, p.Args[0]))
	case "pair", "fleet pair":
		if c := m.needEngine(); c != nil {
			return c
		}
		if _, ok := e.State.Fleet.Find(p.Args[0]); !ok {
			return m.setToast(lvlErr, "No server called "+p.Args[0])
		}
		return m.open(newPairScreen(e, p.Args[0]))
	case "ssh":
		mc, ok := e.State.Fleet.Find(p.Args[0])
		if !ok {
			return m.setToast(lvlErr, "No server called "+p.Args[0])
		}
		if !canShell(mc) {
			return m.setToast(lvlWarn, mc.Name+" connects through Fleet Cloud, so there's no SSH shell — try fleet status "+mc.Name)
		}
		return m.execProcess(fleet.SSHCmd(mc), func(err error) tea.Msg { return execDone("SSH to "+mc.Name, err) })
	case "fleet status", "fleet test":
		if c := m.needEngine(); c != nil {
			return c
		}
		return m.open(newFleetResult(e, strings.TrimPrefix(p.Cmd.Name, "fleet "), strings.Join(p.Args, " ")))
	case "fleet deploy", "fleet rollback":
		if c := m.needEngine(); c != nil {
			return c
		}
		return m.open(fleetOutput(e, strings.TrimPrefix(p.Cmd.Name, "fleet "), p.Args))
	case "fleet add":
		s := newServers(e)
		s.startAdd(p.Args)
		return m.open(s)
	case "cloud login", "cloud logout":
		if c := m.needEngine(); c != nil {
			return c
		}
		args := strings.Fields(p.Cmd.Name)
		return m.execProcess(e.Eng().Interactive(args...), func(err error) tea.Msg {
			return tea.Batch(refresh("fleet"), func() tea.Msg { return execDone("muster "+p.Cmd.Name, err) })()
		})
	case "cloud status":
		if c := m.needEngine(); c != nil {
			return c
		}
		eng := e.Eng()
		return m.open(newOutput(e, "cloud", "Fleet Cloud", false, func(ctx context.Context) (<-chan string, func() error, error) {
			return rawLines(ctx, eng.Command(ctx, "cloud", "status"))
		}))
	case "setup":
		if e.State.Project != nil {
			return m.setToast(lvlInfo, "This folder already has "+shortPath(e.State.Project.Path)+" — settings changes it")
		}
		return m.open(newOnboarding(e, e.Cwd))
	case "settings":
		s := newSettings(e)
		if len(p.Args) > 0 {
			s.focusService(p.Args[0])
		}
		return m.open(s)
	case "approve":
		if c := m.needProject(); c != nil {
			return c
		}
		return m.open(newApproval(e, ""))
	case "edit":
		if c := m.needProject(); c != nil {
			return c
		}
		svc, c := m.pickService(p)
		if svc == "" {
			return c
		}
		hook := "deploy"
		if len(p.Args) > 1 {
			hook = p.Args[1]
		}
		return m.editFile(e.State.Project.HookPath(svc, hook))
	case "cleanup":
		if c := firstCmd(m.needProject(), m.needEngine()); c != nil {
			return c
		}
		eng := e.Eng()
		return m.open(newOutput(e, "cleanup", "Cleanup", true, func(ctx context.Context) (<-chan string, func() error, error) {
			return rawLines(ctx, eng.Command(ctx, "cleanup"))
		}))
	}
	return m.setToast(lvlWarn, "`"+p.Cmd.Name+"` isn't available here yet")
}

func firstCmd(cmds ...tea.Cmd) tea.Cmd {
	for _, c := range cmds {
		if c != nil {
			return c
		}
	}
	return nil
}

// execDone reports the result of a suspended interactive process.
func execDone(what string, err error) tea.Msg {
	if err != nil {
		var xe *exec.ExitError
		if errors.As(err, &xe) {
			return toastMsg{level: lvlWarn, text: fmt.Sprintf("%s exited with %d", what, xe.ExitCode())}
		}
		return toastMsg{level: lvlErr, text: what + ": " + err.Error()}
	}
	return toastMsg{level: lvlOK, text: what + " finished"}
}

// editFile suspends the TUI and opens path in $EDITOR.
func (m *Model) editFile(path string) tea.Cmd {
	editor := firstNonEmpty(os.Getenv("VISUAL"), os.Getenv("EDITOR"), "vi")
	parts := strings.Fields(editor)
	cmd := exec.Command(parts[0], append(parts[1:], path)...)
	return m.execProcess(cmd, func(err error) tea.Msg {
		if err != nil {
			return toastMsg{level: lvlErr, text: "Editor: " + err.Error()}
		}
		return reloadConfigMsg{}
	})
}

// restart restarts the service's container when one exists, else redeploys.
func (m *Model) restart(svc string) tea.Cmd {
	e := m.env
	if e.Docker != nil {
		for _, c := range e.State.Containers {
			if c.ComposeService() == svc || c.Name() == svc {
				id, name := c.ID, c.Name()
				d := e.Docker
				_, cmd := e.Tasks.Run("restarting "+name, "", true, func(ctx context.Context) tea.Msg {
					if err := d.Do(ctx, "restart", id); err != nil {
						return toastMsg{level: lvlErr, text: "Restart failed: " + err.Error()}
					}
					return toastMsg{level: lvlOK, text: "Restarted " + name}
				})
				return tea.Batch(cmd, m.setToast(lvlInfo, "Restarting "+name+"…"))
			}
		}
	}
	return tea.Batch(m.setToast(lvlInfo, "No container found for "+svc+" — redeploying it instead"), runLine("deploy "+svc))
}
