# Done tasks

Merged tasks from TASKS.md, with their full text, oldest first.

---

## T1 Clean up the repo and set up two programs

- **Status:** done
- **Created:** 2026-12-29 21:43
- **Started:** 2026-12-29 21:55
- **Done:** 2026-12-29 22:20
- **Depends on:** –
- **History:**
  - 2026-12-29 21:43: created from the first planning session (coordinator).
  - 2026-12-29 21:55: started; small enough for the coordinator to do itself, then a Sonnet
    review (coordinator).
  - 2026-12-29 22:05: Sonnet review: local goreleaser build broken outside GitHub, gofumpt
    unpinned, branch filter missed names with slashes; all fixed (coordinator).
  - 2026-12-29 22:10: go.mod raised to Go 1.27 at the user's request (user).
  - 2026-12-29 22:15: Haiku re-review of the fixes: approved (coordinator).
  - 2026-12-29 22:20: merged into main (coordinator).

### Brief

The repo holds the Go template (Kong CLI, zerolog, goreleaser, GitHub workflows) and an
uncommitted experiment of the user's. The user agreed on 2026-12-29 to drop the experiment in
`cmd/agent/main.go` and to keep `script.sh` as a note.

- Restore `cmd/agent/main.go`, `go.mod`, `go.sum` to the committed state (dropping the
  experiment), then remove `cmd/agent` and the placeholder `pkg/screentime`.
- Move `script.sh` to `docs/notes/kwin-window-list.sh` with a two-line comment on what it shows.
- Add `cmd/screentime-server` and `cmd/screentime-client`, each a Kong CLI with the template's
  logging and `--version`, doing nothing else yet.
- Update `.goreleaser.yaml`, the workflows and `README.md` for the two binaries.
- Done when: both build, `go vet` and the existing tests pass, `--version` works on both.
