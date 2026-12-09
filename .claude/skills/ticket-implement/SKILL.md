---
name: ticket-implement
description: For the implementer model (DeepSeek) only. Implement a planned ticket, or address its latest review, following AGENTS.md. Claude should use ticket-plan and ticket-review instead.
argument-hint: <ticket id (e.g. 2026-12-09.battery-temp), slug, path, or title words>
---

# Implement ticket $ARGUMENTS

Find the ticket as described in `tickets/README.md` § Finding a ticket. In these instructions,
`2026-12-09.battery-temp` stands for the real ID of that ticket.

Follow the section **"If you are the implementer"** in `AGENTS.md` exactly. In short:
- `status: planned`: implement the `## Plan` step by step. After each step, run
  `make check` and commit with the subject `2026-12-09.battery-temp: <description>`.
- `status: changes-requested`: address every item in the newest `### Review N`. Tick each one and add a one-line reply,
  then commit with the subject `2026-12-09.battery-temp: address review N`.
- When you finish, set `status: in-review`, commit, and leave `git status` clean.
- If you're stuck or the plan looks wrong, write the question under `## Questions`, set
  `status: blocked`, commit, and stop.
