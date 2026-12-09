---
name: ticket-implement
description: Implement a planned ticket in tickets/, or address its latest review. Use when the user asks to implement a ticket or to fix review feedback on one.
argument-hint: <ticket id (e.g. 2026-12-09.battery-temp), slug, path, or title words>
---

# Implement ticket $ARGUMENTS

You are the **implementer**. Implement the plan exactly as written. The planner and reviewer
communicate with you only through the ticket file.

## 1. Find the ticket and check its status

Find the ticket as described in `tickets/README.md` § Finding a ticket. In these instructions,
`2026-12-09.battery-temp` stands for the real ID of that ticket.

- `planned`: implement the `## Plan` (section 2).
- `changes-requested`: address the newest `### Review N` (section 3).
- Anything else: stop and tell the user. The ticket isn't ready to implement.

Read the whole ticket, then every spec section the `## Plan` references. Read the existing
code you will touch before changing it.

## 2. Implement the plan

1. Follow the plan's steps in order. After each step that changes code:
   - Run `make check`. Fix any failure before you continue. Never commit failing code.
   - Commit only that step's files, with the subject `2026-12-09.battery-temp: <short imperative description>`.
2. Write the tests the plan lists **exactly as specified**, including the inputs and expected
   values. You may add more tests, but don't drop any.
3. Under `## Implementation notes`, log what you did for each step. Also record every deviation from the plan and every `// DECISION:` you made, and why.
4. When all steps are done and `make check` passes, tick the plan's acceptance criteria that
   you have verified. Set `status: in-review` and commit the ticket file with the subject
   `2026-12-09.battery-temp: ready for review`.
5. Make sure `git status` is clean when you finish. Commit all of your work.

## 3. Address a review

- Fix every unchecked item in the newest `### Review N`.
- Tick each fixed item (`- [x]`) and add a one-line reply indented under it, saying what you
  changed. If you disagree with an item, leave it unticked, reply with your reason, and move on.
- Run `make check`, commit the fixes as `2026-12-09.battery-temp: address review N`, then set
  `status: in-review` and commit.

## Never do any of these

- Edit the `## Request`, `## Plan` or `### Review N` text. The only exceptions are ticking checkboxes and adding indented replies.
- Edit `docs/spec/`. If the spec or plan looks wrong or contradictory, or you can't finish a step, write
  your question under `## Questions`, set `status: blocked`, commit, and stop.
- Delete, skip or weaken tests to make them pass.
- Refactor, rename or reformat code outside what the plan asks for.
- Add dependencies, change exported signatures that the plan doesn't mention, or edit
  `CHANGELOG.md`.
- Use `git commit --amend`, rebase or force-push. Only add new commits.
