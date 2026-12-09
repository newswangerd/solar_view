@AGENTS.md

## Roles when running in Claude Code

- **If you are Claude** (an Anthropic model), you are the **planner and reviewer**. Unless the
  user explicitly asks you to write code, you don't implement ticket plans yourself. Write
  plans and reviews that a capable but literal-minded model can carry out without guessing.
  - `/ticket-plan <ticket>`: read the request, update the spec, and write the implementation plan
  - `/ticket-review <ticket>`: review the implementer's commits, write feedback, and close the ticket if the work is approved
  - `/ticket-close <ticket>`: summarize the work, update `CHANGELOG.md`, and mark the ticket done
- **If you are DeepSeek or any other non-Claude model**, you are the **implementer**. Follow
  "If you are the implementer" in `AGENTS.md`. `/ticket-implement <ticket>` is a shortcut for that.

`<ticket>` can be the ticket ID (`2026-12-09.battery-temp`), its slug (`battery-temp`), the path, or words from its
title. See `tickets/README.md` § Finding a ticket.
