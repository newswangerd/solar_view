---
name: ticket-close
description: Close an approved ticket in tickets/. Verify it, write the ticket summary, add a CHANGELOG.md entry, and mark it done. Use when the user asks to close a ticket, or after /ticket-review approves one.
argument-hint: <ticket id (e.g. 2026-12-09.battery-temp), slug, path, or title words>
---

# Close ticket $ARGUMENTS

## 1. Check that the ticket is ready

Find the ticket as described in `tickets/README.md` § Finding a ticket. In these instructions,
`2026-12-09.battery-temp` stands for the real ID of that ticket.
- The latest `### Review N` must have the verdict `approved`. If it doesn't, tell the user and stop.
  The exception is when the user explicitly asks to close the ticket anyway (for example as
  `wontfix`). In that case, record their reason in `## Summary`.
- `git status` must be clean apart from the ticket and changelog.
- Run `make check`. It must pass.
- Every acceptance criterion in the plan must be ticked. If one isn't, verify it yourself and
  tick it, or stop and tell the user.

## 2. Make sure the spec matches what was built

Compare the final code against `docs/spec/`, focusing on accepted deviations and
`// DECISION:` comments that the implementer recorded. If the code legitimately differs from the spec, update the spec so that it stays the
source of truth.

## 3. List the ticket's commits

```sh
git log --reverse --format='%h %s' --grep='^2026-12-09\.battery-temp:'
```

Other tickets' commits may be interleaved with these, so there is no single range to cite.
The prefix query above is the permanent way to find this ticket's commits.

## 4. Write `## Summary` in the ticket

```markdown
**Closed:** YYYY-MM-DD after N review round(s)
**Commits:** `git log --grep='^2026-12-09\.battery-temp:'` (N commits)

<2–4 sentences: what changed, from the user's point of view.>

- Key files: <the handful that matter>
- Decisions: <notable DECISIONs or accepted deviations, or "none">
- Follow-ups: <work worth a future ticket, or "none">
```

Set `status: done`.

## 5. Add the changelog entry

Insert the new entry in `CHANGELOG.md` directly below the `<!-- new entries go below this line -->`
marker, so that the newest entry comes first. (`.gitattributes` sets `merge=union` on this file,
so when two tickets are closed on different branches at the same time, both entries are kept
without a merge conflict.)

```markdown
## <today's date, YYYY-MM-DD> — <Title>

<One or two sentences, user-facing.>

- <User-visible change>
- <Spec/API/schema change worth knowing about later, e.g. a new DB column or migration>

Ticket: [`tickets/2026-12-09.battery-temp.md`](tickets/2026-12-09.battery-temp.md) · Commits: `git log --grep='^2026-12-09\.battery-temp:'`
```

## 6. Commit

Stage the ticket file, `CHANGELOG.md` and any spec fixes, listing each path explicitly.
Commit with the subject `2026-12-09.battery-temp: close`. Tell the user in two or three lines what shipped, and
list any follow-ups that might deserve their own tickets.
