# Changelog

## [1.3.0] - 2026-12-13

- Try `muster-tui --demo` before setting up a project. The four-step tour uses sample data and runs entirely in memory.
- Press `f` on the project dashboard to filter services and servers. Use `v` to preview the selected service or `H` to read its history.
- Wide terminals show health, version, target and actions for the selection. Long service, server and setup lists keep the current row visible.
- Fleet Cloud setup uses the paired agent’s name and hides SSH-only fields. An SSH port must be between 1 and 65535.
- The command palette is easier to read with `NO_COLOR`. The quit prompt stays visible on compact screens.
- New contribution instructions cover the local tour, focused tests and snapshot reviews.
