# Agent Guide

Instructions for every coding agent working in this repository, whatever the model or tool. Read this file completely before you change anything.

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
(human)  (planner)  (implementer)  (reviewer)
                        ▲     │
                        │     ▼
                   changes-requested  (reviewer → implementer fixes)

Any stage can set status to `blocked` with a question in the ticket.
```

| Step | Who | Does what | Commit subject |
|---|---|---|---|
| 1 | Human | Writes `## Request` in a new ticket | `2026-12-09.battery-temp: open` (optional) |
| 2 | Planner | Updates `docs/spec/` (and the README if needed), writes `## Plan`, sets `planned` | `2026-12-09.battery-temp: plan` |
| 3 | Implementer | Implements the plan and logs progress in `## Implementation notes`, then sets `in-review` | `2026-12-09.battery-temp: <what changed>` (one or more) |
| 4 | Reviewer | Adds a `### Review N` section, then sets `changes-requested` or moves to step 6 | `2026-12-09.battery-temp: review N` |
| 5 | Implementer | Addresses every review item, then sets `in-review` | `2026-12-09.battery-temp: address review N` |
| 6 | Reviewer | Writes `## Summary`, adds a `CHANGELOG.md` entry, sets `done` | `2026-12-09.battery-temp: close` |

**Ticket IDs** look like `YYYY-MM-DD.<slug>`: the creation date, a dot, then a slugified
name chosen by the person who created the ticket (for example `2026-12-09.battery-temp`).
The ticket file is `tickets/<id>.md`, and the ID is also the `id:` field in its front matter.
In the examples here, `2026-12-09.battery-temp` stands for the real ID of your ticket.

**Every commit for a ticket starts with its ID followed by a colon, like `2026-12-09.battery-temp: `.** That
prefix is how the reviewer finds the work, even when other people's commits are mixed in,
so commits without it don't get reviewed. Don't mix changes for two tickets in one commit.

## Roles

Any agent or model can take any role. Your role comes from the step you were asked to do,
not from which model you are. Before you act, read that role's procedure **in full**. The
procedures are plain Markdown files, so any agent can follow them. Agents that support
skills, such as Claude Code, can also run them as slash commands.

| Role | Step | Procedure | Slash command |
|---|---|---|---|
| Planner | Plan a ticket | `.claude/skills/ticket-plan/SKILL.md` | `/ticket-plan <ticket>` |
| Implementer | Implement a plan, or address a review | `.claude/skills/ticket-implement/SKILL.md` | `/ticket-implement <ticket>` |
| Reviewer | Review the implementation | `.claude/skills/ticket-review/SKILL.md` | `/ticket-review <ticket>` |
| Reviewer | Close an approved ticket | `.claude/skills/ticket-close/SKILL.md` | `/ticket-close <ticket>` |

`<ticket>` can be the full ID, the slug, the path, or words from the title (see
`tickets/README.md` § Finding a ticket). When a procedure contains `$ARGUMENTS`, replace it
with the ticket you were given.

Stick to your role's procedure even when you could do more. For example, a reviewer writes
feedback instead of fixing the code, and an implementer asks a question instead of editing the
spec. The ticket file is the only channel between roles, and the next agent may have none of
your context.
