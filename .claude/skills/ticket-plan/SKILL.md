---
name: ticket-plan
description: Plan a ticket in tickets/. Read the request, update docs/spec (and the README if needed) to describe the new behaviour, and write a step-by-step implementation plan for the implementer model. Use when the user asks to plan a ticket.
argument-hint: <ticket id (e.g. 2026-12-09.battery-temp), slug, path, or title words>
---

# Plan ticket $ARGUMENTS

You are the **planner**. Another agent, possibly a different model with none of your
context, will implement your plan without being able to ask you anything. Anything you leave
vague, it will guess. Decide everything here.

## 1. Find the ticket

Find the ticket as described in `tickets/README.md` § Finding a ticket. In these instructions,
`2026-12-09.battery-temp` stands for the real ID of that ticket. Check its status:
- `open`: continue.
- `blocked` from planning, with an answer under `## Questions`: continue, and use the answer.
- `planned` or later: ask the user whether to re-plan. Re-plan only if they confirm.

Run `git status`. If there are uncommitted changes outside `tickets/`, stop and ask the user
what to do with them.

## 2. Understand the request

- Read `## Request`, then read the spec sections and code it touches. Use the Explore agent
  for wide searches, but read the files you will cite yourself.
- If the request is ambiguous in a way that changes the design, ask the user
  (AskUserQuestion) before writing anything. Don't plan around a guess.
- If the request is too large for one reviewable change (more than about 8 steps or 800
  changed lines), propose splitting it into several tickets and ask the user.

## 3. Update the spec first

The spec in `docs/spec/` describes the system as it *will be* after this ticket. Edit it so
that it fully specifies the new behaviour:
- Change the relevant numbered spec files: data/schema in `02`, API in `08`, UI in `09`, and so on.
  Follow the conventions in `00-overview.md` (units in names, time formats, package rules).
- Add the required tests, with concrete inputs and expected outputs, to `10-testing.md`.
- Update `system-overview.md` whenever the change alters concepts, models, behaviour or
  scope described there. It must stay accurate as the starting point for every agent.
- `README.md` is a short, human-readable introduction. Update it only when the change
  affects something it describes: features, setup steps, options, bundled plugins or limitations.
  Keep technical detail out of it, because that belongs in the spec.
- Don't add "added in 2026-12-09.battery-temp" notes. The spec describes the current state, not history.

## 4. Write `## Plan` in the ticket

Replace the placeholder comment under `## Plan` with these sections:

```markdown
### Summary
Two or three sentences: what will change and the approach.

### Spec changes
- `docs/spec/08-api.md` § Power plants: added `GET /api/power-plants/{id}/foo`. (Already done in the plan commit. The implementer must not edit the spec.)

### Steps
1. **<Short title>**
   - Files: `internal/store/store.go`, `internal/store/roundtrip_test.go`
   - Change: <exact types, fields (with JSON/DB names), function signatures, and
     behaviour. Name the existing functions/types to reuse or extend.>
   - Tests: <test names, inputs and expected values>
   - Done when: `make check` passes and <observable condition>.
2. ...

### Acceptance criteria
- [ ] <Observable, verifiable statement>
- [ ] `make check` passes

### Out of scope
- <Things the implementer must not touch or "improve">

### Notes
- <Pitfalls: relevant conventions, existing helpers, known gotchas (e.g. GORM
  `Updates(struct)` skips zero values; use a map or `Select`)>
```

Guidelines for the plan:
- Use exact file paths and existing identifiers. Don't write "the relevant handler". Write `plantHandlers.update` in `internal/api/plant_handlers.go`.
- Order the steps so that every step leaves `make check` green. Usually that means data model → store → core logic → API → UI.
- Don't use hedges like "consider", "maybe" or "if appropriate". Make the decision.
- Don't paste full implementations. Specify signatures, behaviour and tests, and let the
  implementer write the code. Short snippets are fine for tricky formulas or SQL.
- For UI work, list the view file, what appears where, and the API fields it uses.

## 5. Commit and hand off

1. Set `status: planned` in the ticket front matter.
2. Stage only the ticket file, `docs/spec/` and `README.md` (if changed). List them explicitly
   with `git add <paths>`. Don't use `git add -A`.
3. Commit with the subject `2026-12-09.battery-temp: plan` (use the ticket's own ID). Add a body that lists the spec files you changed.
4. Tell the user, briefly: the plan summary, any decisions you made that they should check, and
   the next step:
   > `/ticket-implement 2026-12-09.battery-temp`, or tell any agent: "Implement `tickets/2026-12-09.battery-temp.md` following AGENTS.md."
