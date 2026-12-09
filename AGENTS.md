# Agent Guide

Instructions for every coding agent working in this repository (Claude, DeepSeek, or any
other). Read this file completely before you change anything.

## What this project is

Solar View is a self-hosted solar/battery monitoring and forecasting app: a single Go
binary (`cmd/solarview`) with an embedded Vue 3 UI (`web/`) and embedded JavaScript plugins
(`plugins/`), storing data in SQLite through GORM.

| Where | What it is |
|---|---|
| `README.md` | Human-readable introduction for users: features, setup, bundled plugins |
| `docs/spec/` | **Source of truth** for what the system does and how it is built. If code and spec disagree, the spec wins. Start with `docs/spec/system-overview.md`, then `docs/spec/00-overview.md`. |
| `tickets/` | Work items. One Markdown file per ticket. See `tickets/README.md`. |
| `CHANGELOG.md` | One entry per closed ticket, newest first |

The project is fully built. The "Boilerplate status" and "Build order (milestones)" sections
of `docs/spec/00-overview.md` are historical. Ignore the `M1`–`M12` milestone references.

## Commands

| Command | Use it to |
|---|---|
| `make check` | **Run before every commit.** Checks gofmt, `go vet`, `go test` and the TypeScript/Vue typecheck. Must pass. |
| `make test` | Run only `go vet` and the Go tests |
| `make build` | Build `bin/solarview` (without the UI) |
| `make ui` | Install the UI dependencies and build `web/dist` |
| `make dev` | Run locally with `./data` as the data directory |
| `make ticket TITLE="..."` | Create a new ticket file from the template |

If `web/node_modules` is missing, run `cd web && npm ci` first.

## Rules that apply to all code

The full list is in `docs/spec/00-overview.md` § Conventions. Here are the rules agents
break most often:

- **Units go in names:** `CapacityW`, `ReservePct`, `capacity_wh`. `W` means power and `Wh` means energy.
- **Time:** use `time.Time` in UTC in Go, Unix **milliseconds** in the database, and RFC 3339 UTC in JSON.
- **Pure core:** `internal/solar`, `internal/profile` and `internal/forecast/engine.go`
  must not do any I/O. Don't import `store` or `net/http` there.
- **Package dependency rules** are in `00-overview.md`. Never create an import cycle.
  When a package must call "up" the graph, declare a small interface and wire it up in `internal/app`.
- **No new dependencies** (Go modules or npm packages) unless the ticket plan explicitly allows them.
- Wrap errors with `fmt.Errorf("doing x: %w", err)`. Never `panic` outside `main` and tests.
  Log with `log/slog` and include `plant_id` / `instance_id`.
- Write table-driven tests with the standard `testing` package. Every bug fix gets a test that would have failed before the fix.
- If the spec doesn't cover something, pick the simplest option and leave a
  `// DECISION: ...` comment explaining your choice.

## Ticket workflow

```
open ──► planned ──► in-review ──► done
  (you)   (Claude)    (DeepSeek)   (Claude)
                        ▲     │
                        │     ▼
                   changes-requested  (Claude review → DeepSeek fixes)

Any stage can set status to `blocked` with a question in the ticket.
```

| Step | Who | Does what | Commit subject |
|---|---|---|---|
| 1 | Human | Writes `## Request` in a new ticket | `2026-12-09.battery-temp: open` (optional) |
| 2 | Planner (Claude) | Updates `docs/spec/` (and the README if needed), writes `## Plan`, sets `planned` | `2026-12-09.battery-temp: plan` |
| 3 | Implementer (DeepSeek) | Implements the plan and logs progress in `## Implementation notes`, then sets `in-review` | `2026-12-09.battery-temp: <what changed>` (one or more) |
| 4 | Reviewer (Claude) | Adds a `### Review N` section, then sets `changes-requested` or moves to step 6 | `2026-12-09.battery-temp: review N` |
| 5 | Implementer | Addresses every review item, then sets `in-review` | `2026-12-09.battery-temp: address review N` |
| 6 | Reviewer (Claude) | Writes `## Summary`, adds a `CHANGELOG.md` entry, sets `done` | `2026-12-09.battery-temp: close` |

**Ticket IDs** look like `YYYY-MM-DD.<slug>`: the creation date, a dot, then a slugified
name chosen by the person who created the ticket (for example `2026-12-09.battery-temp`).
The ticket file is `tickets/<id>.md`, and the ID is also the `id:` field in its front matter.
In the examples here, `2026-12-09.battery-temp` stands for the real ID of your ticket.

**Every commit for a ticket starts with its ID followed by a colon, like `2026-12-09.battery-temp: `.** That
prefix is how the reviewer finds the work, even when other people's commits are mixed in,
so commits without it don't get reviewed. Don't mix changes for two tickets in one commit.

## If you are the implementer

You were given a ticket file such as `tickets/2026-12-09.battery-temp.md`. Work through these steps
in order:

1. Read the whole ticket, then every spec section the `## Plan` references. Read the existing
   code you will touch before changing it.
2. Check the ticket's `status`:
   - `planned`: implement the `## Plan`.
   - `changes-requested`: address the newest `### Review N`. Skip the rest of this list and follow the review rules below.
   - Anything else: stop. The ticket isn't ready for you.
3. Follow the plan's steps in order. After each step that changes code:
   - Run `make check`. Fix any failure before you continue. Never commit failing code.
   - Commit only that step's files, with the subject `2026-12-09.battery-temp: <short imperative description>`.
4. Write the tests the plan lists **exactly as specified**, including the inputs and expected
   values. You may add more tests, but don't drop any.
5. Under `## Implementation notes`, log what you did for each step. Also record every deviation from the plan and every `// DECISION:` you made, and why.
6. When all steps are done and `make check` passes, tick the plan's acceptance criteria that
   you have verified. Set `status: in-review` and commit the ticket file with the subject
   `2026-12-09.battery-temp: ready for review`.
7. Make sure `git status` is clean when you finish. Commit all of your work.

**Addressing a review:**
- Fix every unchecked item in the newest `### Review N`.
- Tick each fixed item (`- [x]`) and add a one-line reply indented under it, saying what you
  changed. If you disagree with an item, leave it unticked, reply with your reason, and move on.
- Run `make check`, commit the fixes as `2026-12-09.battery-temp: address review N`, then set
  `status: in-review` and commit.

**Never do any of these:**
- Edit the `## Request`, `## Plan` or `### Review N` text. The only exceptions are ticking checkboxes and adding indented replies.
- Edit `docs/spec/`. If the spec or plan looks wrong or contradictory, or you can't finish a step, write
  your question under `## Questions`, set `status: blocked`, commit, and stop.
- Delete, skip or weaken tests to make them pass.
- Refactor, rename or reformat code outside what the plan asks for.
- Add dependencies, change exported signatures that the plan doesn't mention, or edit
  `CHANGELOG.md`.
- Use `git commit --amend`, rebase or force-push. Only add new commits.

## If you are the planner or reviewer (Claude)

Use the project skills `/ticket-plan`, `/ticket-review` and `/ticket-close` in
`.claude/skills/`. They contain the detailed procedure for each step.
