# Tickets

Every unit of work is a Markdown file in this directory, named `<id>.md`. The
whole history of a ticket stays in its file: the request, plan, implementation notes, every
review round and the summary. `git log --grep '^2026-12-09\.battery-temp:'` lists every commit for ticket `2026-12-09.battery-temp`.

The workflow, roles and commit conventions are in [`../AGENTS.md`](../AGENTS.md#ticket-workflow).

## Ticket IDs

An ID is `YYYY-MM-DD.<slug>`. The date is the day the ticket was created. The slug is a short
name you choose, which `make ticket` slugifies: it lowercases the name, turns runs of other
characters into `-`, and caps the slug at 50 characters. So `Battery Temp!` becomes `battery-temp`.

- Two people can work at the same time without coordinating. IDs only collide if they pick
  the same slug on the same day. `make ticket` refuses an ID that already exists locally, and in the
  rare case that two branches both create the same one, git reports an add/add conflict on merge, so it can't go unnoticed.
- `ls tickets/` lists tickets in creation order.
- In `git log --grep`, escape the dot: `'^2026-12-09\.battery-temp:'`.

## Creating a ticket

```console
$ make ticket
Ticket id (short name, e.g. battery-temp): Battery temp
Title [Battery temp]: Show battery temperature on the dashboard
tickets/2026-12-09.battery-temp.md
```

To create one without prompts (for scripts, or an agent creating a ticket for you), pass both values:
`make ticket ID=battery-temp TITLE="Show battery temperature on the dashboard"`. Agents must
ask you for the ID instead of inventing one.

Fill in `## Request`. Then run the steps. Use any agent or model for any step, and mix them
as you like. In agents with skills, use the slash command. Otherwise, give the plain instruction.

| Step | Slash command | Plain instruction |
|---|---|---|
| Plan | `/ticket-plan battery-temp` | *"Plan tickets/2026-12-09.battery-temp.md following AGENTS.md."* |
| Implement | `/ticket-implement battery-temp` | *"Implement tickets/2026-12-09.battery-temp.md following AGENTS.md."* |
| Review | `/ticket-review battery-temp` | *"Review tickets/2026-12-09.battery-temp.md following AGENTS.md."* |
| Fix | `/ticket-implement battery-temp` | *"Address the latest review in tickets/2026-12-09.battery-temp.md following AGENTS.md."* |
| Close | `/ticket-close battery-temp` (a clean review closes the ticket automatically) | *"Close tickets/2026-12-09.battery-temp.md following AGENTS.md."* |

## Finding a ticket

Agents resolve the argument you give them like this:
1. A path to an existing file: use it.
2. A full ID (`2026-12-09.battery-temp`): use `tickets/<id>.md`.
3. A slug without the date (`battery-temp`): use `tickets/*.<slug>.md`.
4. Anything else: treat it as words and match them against the ticket filenames and `title:`
   fields (case-insensitive).

If exactly one ticket matches, use it. If several match, or none, list the candidates (ID, title, status) and ask
which one you mean. So `/ticket-review battery-temp` and `/ticket-review battery temperature` both work.

## Status values

| Status | Meaning | Next actor |
|---|---|---|
| `open` | Request written, not planned yet | Planner |
| `planned` | Spec updated, plan written | Implementer |
| `in-review` | Implementation (or fixes) committed | Reviewer |
| `changes-requested` | Review has unchecked items | Implementer |
| `blocked` | Someone needs an answer. See `## Questions` | Human |
| `done` | Closed and added to `CHANGELOG.md` | — |
| `wontfix` | Abandoned. Write the reason under `## Summary` | — |

To unblock a ticket, answer under `## Questions`, set the status back to the stage it was
blocked from, and run that step again.

## Writing good requests

- Describe the **behaviour** you want and **why**. Let the planner decide where in the code it goes.
- Give concrete examples: inputs, expected outputs, numbers, screens.
- Say what is out of scope.
- Split a large request into several tickets. Each one should be reviewable in one sitting.
