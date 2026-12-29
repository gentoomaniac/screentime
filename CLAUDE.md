# screentime

Screen time software for Linux (KDE Plasma first), modelled on Microsoft Family Safety screen
time, with remote control by the parent. Go module `github.com/gentoomaniac/screentime`.

## Where things live

- `docs/brief.md`: the user's request and starting notes. Read it first.
- `design/`: the living design, one file per topic, updated and committed with each decision.
- `TASKS.md`: open tasks, new ones at the end; a merged task moves with its full text to
  `docs/tasks-done.md` in its last commit. Every task has status, created/started/done times and a
  history line per change, so it can move to a Lanes board one to one once the user connects its
  MCP.
- `QUESTIONS.md`: questions asked while the user was away, with the default taken; answered ones
  move into `design/`.

Everything that should outlast a session goes into these files, not into Claude's memory: this
repo is the project's memory. `~/.claude/.../memory/` keeps only a pointer here. Scratch and
temp files go under `~/.cache/screentime-work/` (never `/tmp`).

Sessions may start in `~/git` (Remote Control runs there): work only in `~/git/screentime`.

## Rules

- The global rules in `~/.claude/CLAUDE.md` and `~/git/claude/docs/` apply.
- The uncommitted `cmd/agent/main.go`, `go.mod`, `go.sum` and `script.sh` are the user's
  experiment: don't commit, change or drop them without asking.
- No remote yet: don't push.
