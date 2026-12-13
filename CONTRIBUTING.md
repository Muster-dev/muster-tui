# Contributing to the terminal app

The fastest way to see the interface is the in-memory tour. Use the Go version in
[go.mod](go.mod) or newer. You can try the tour without a muster installation,
a server or a token.

```bash
git clone https://github.com/Muster-dev/muster-tui.git
cd muster-tui
go run . --demo
```

Use Enter to move forward, the left arrow to go back, and `q` to quit. Try
`NO_COLOR=1 go run . --demo` to check that the labels and focus still make sense.

## Choose a change

- **First run** lives in [demo.go](internal/tui/demo.go) and [screen_dashboard.go](internal/tui/screen_dashboard.go). Add a narrow-screen test for a label that wraps.
- **Dashboard** rows and the detail panel live in [dashboard_view.go](internal/tui/dashboard_view.go). Try a project with a long service name or more services than rows.
- **Commands** start in [the prompt registry](internal/prompt/commands.go). Add a parser test and a keyboard test when changing shortcuts.
- **Engine behavior** comes from the [muster CLI](https://github.com/Muster-dev/muster). Include a sanitized fixture and keep older CLI responses working.

## Check your patch

```bash
go test ./internal/tui -run 'Test(StandaloneDemo|DashboardFilter|Large)'
go vet ./...
go test ./...
```

Tests use sample projects and fake commands. For intentional visual changes,
regenerate only the affected snapshots, then inspect the diff.

```bash
go test ./internal/tui -run 'TestGolden/dashboard-' -update
git diff -- internal/tui/testdata
```

Check 80×24, 120×40 and a wide terminal. Include keyboard, mouse, dark,
light and no-color behavior where relevant. Share the shell, terminal size,
CLI version and test results in the pull request. Use synthetic names and
remove credentials, user paths and private hosts from logs and screenshots.

[Open an issue](https://github.com/Muster-dev/muster-tui/issues) for a larger
change or a missing workflow. The app is licensed under [Apache 2.0](LICENSE).
