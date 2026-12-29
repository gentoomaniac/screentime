# screentime

Screen time software for Linux (KDE Plasma first), modelled on Microsoft Family Safety screen
time, with remote control by the parent. Go module `github.com/gentoomaniac/screentime`.

## Where things live

- `docs/brief.md`: the user's request and starting notes. Read it first.
- `design/`: the living design, one file per topic, updated and committed with each decision.
- `TASKS.md`: open tasks, new ones at the end; a merged task moves with its full text to
  `docs/tasks-done.md` in its last commit. (Created once the plan has tasks.)
- `QUESTIONS.md`: questions asked while the user was away, with the default taken; answered ones
  move into `design/`.

Everything that should outlast a session goes into these files, not only into Claude's memory.

## Rules

- The global rules in `~/.claude/CLAUDE.md` and `~/git/claude/docs/` apply.
- The uncommitted `cmd/agent/main.go`, `go.mod`, `go.sum` and `script.sh` are the user's
  experiment: don't commit, change or drop them without asking.
- No remote yet: don't push.
