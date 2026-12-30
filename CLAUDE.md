# screentime

Screen time software for Linux (KDE Plasma first), modelled on Microsoft Family Safety screen
time, with remote control by the parent. Go module `github.com/gentoomaniac/screentime`.

## Where things live

- `docs/brief.md`: the user's request and starting notes. Read it first.
- `design/`: the living design, one file per topic, updated and committed with each decision.
- Tasks: the Lanes board **screentime** (`SC`, through the `lanes` MCP). One card per task with
  its full brief; progress and review results as card comments; questions for the user move the
  card to Questions. `TASKS.md` only points there; `docs/tasks-done.md` holds T1 from before.
- `QUESTIONS.md`: questions asked while the user was away, with the default taken; answered ones
  move into `design/`.

Everything that should outlast a session goes into these files, not into Claude's memory: this
repo is the project's memory. `~/.claude/.../memory/` keeps only a pointer here. Scratch and
temp files go under `~/.cache/screentime-work/` (never `/tmp`).

Sessions may start in `~/git` (Remote Control runs there): work only in `~/git/screentime`.

## Rules

- The global rules in `~/.claude/CLAUDE.md` and `~/git/claude/docs/` apply.
- Remotes: `origin` (ssh://git@git.srv.gentoomaniac.net:222/marco/screentime.git) and `github`
  (git@github.com:gentoomaniac/screentime.git). Push `main` to both after a merge, with the
  git-ignored deploy key: `GIT_SSH_COMMAND="ssh -i /home/marco/git/screentime/.deploy/deploy_key -o IdentitiesOnly=yes"`.
  Workers never push; never force-push.
