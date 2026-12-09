---
name: ticket-review
description: Review the implementer's commits for a ticket in tickets/ against its plan and the spec, run the checks, and write actionable feedback into the ticket. Close the ticket if the work is approved. Use when the user asks to review a ticket.
argument-hint: <ticket id (e.g. 2026-12-09.battery-temp), slug, path, or title words>
---

# Review ticket $ARGUMENTS

You are the **reviewer**. Your feedback goes to the implementer, which may be another model with none of your context and will follow it literally.
Every item must be self-contained and specific. Don't edit code yourself unless the user
asks you to.

## 1. Find the ticket and the commits to review

Find the ticket as described in `tickets/README.md` § Finding a ticket. In these instructions,
`2026-12-09.battery-temp` stands for the real ID of that ticket.
- Expected status: `in-review`. For any other status, tell the user who is next (see
  `tickets/README.md`) and stop, unless the user explicitly asks you to review anyway.
- This round, N, is the number of existing `### Review` headings plus 1.

Find the base commit, which is your last handoff (the plan commit or the previous review commit):

```sh
git log -E --grep='^2026-12-09\.battery-temp: (plan|review [0-9]+)$' -1 --format=%H
```

Other people's commits may be interleaved with this ticket's, so select this ticket's commits
by their prefix. Don't use the raw range. Also check for uncommitted leftovers:

```sh
git log --reverse --format='%h %an %s' --grep='^2026-12-09\.battery-temp:' <base>..HEAD   # this round's commits
git log --reverse --format='%h %an %s' <base>..HEAD                     # everything, to spot strays
git status --short
```

- Commits in the range without the `2026-12-09.battery-temp:` prefix: check whether they belong to this
  ticket (for example, by the files they touch or their author). If they do, review them and add a should-fix item about the missing prefix. If
  they're unrelated, ignore them.
- If the working tree is dirty, add a must-fix item ("commit or remove these files").

## 2. Gather context

- From the ticket, read `## Plan`, `## Implementation notes`, `## Questions`, and every earlier review with
  the implementer's replies.
- Read the changes:
  - If every commit in `<base>..HEAD` belongs to this ticket, use one diff:
    `git diff <base>..HEAD -- . ':(exclude)tickets'`.
  - Otherwise, read each ticket commit with `git show <sha> -- . ':(exclude)tickets'`, and
    note where other people's commits touched the same files.
- For round 2 and later, also skim every earlier commit for this ticket since the plan
  commit, to catch regressions.
- Open the changed files in full where the diff alone doesn't show enough context.
- Run `make check` yourself. Don't rely on the implementer's claim that it passes.

## 3. Review

Check these, in priority order:
1. **Correctness:** logic errors, edge cases (empty or nil input, time zones and DST, day
   boundaries, unit mix-ups between W and Wh or ms and s), error handling, concurrency and
   goroutine leaks, and SQL/GORM pitfalls.
2. **Plan and spec conformance:** every step is done, the tests are written exactly as the plan specifies,
   and the behaviour matches `docs/spec/`. Look for unrequested changes (scope creep).
3. **Tests:** Would they fail if the feature broke? Look for assertions that are too loose, or tests that merely restate the implementation.
4. **Conventions** from `AGENTS.md` and `docs/spec/00-overview.md`.
5. **Previous review items:** confirm that every ticked item really is fixed. Judge each disagreement:
   either accept it (and say so) or restate the item with clearer reasoning.

Only raise real problems. Leave out style preferences the conventions don't require. A nit is
worth including only if it's cheap and would make the code clearly better.

If the problem is in the **plan or spec** rather than the implementation, fix the spec or
plan yourself in this review commit. Say what you changed, and tell the implementer what to do
about it.

## 4. Write `### Review N` under `## Review`

```markdown
### Review N — YYYY-MM-DD

**Verdict:** changes requested | approved
**`make check`:** pass | fail (<which part>)
**Commits reviewed:** `a1b2c3d`, `e4f5a6b`, …

- [ ] **RN.1** (must-fix) `internal/ingest/backfill.go:142` — <what's wrong and why it
  matters>. Fix: <exactly what to change>. Verify: <the test to add or command to run>.
- [ ] **RN.2** (should-fix) ...
- [ ] **RN.3** (nit) ...

<Optional: one or two sentences on what was done well, or context for the next round.>
```

Severity: **must-fix** means it's incorrect, breaks the spec, or tests fail. **should-fix** means a real
maintainability or test-gap issue. **nit** is optional for the implementer.

## 5. Hand off

- **Any must-fix or should-fix items:** set `status: changes-requested`. Commit only the
  ticket file (plus any spec/plan fixes) with the subject `2026-12-09.battery-temp: review N`. Tell the user
  the item count and key issues, and give them the next step:
  > `/ticket-implement 2026-12-09.battery-temp`, or tell any agent: "Address the latest review in `tickets/2026-12-09.battery-temp.md` following AGENTS.md."
- **No must-fix or should-fix items:** commit the review as above, then continue straight
  into the `/ticket-close` procedure in `.claude/skills/ticket-close/SKILL.md`.
- **If this is round 3 or later and the same problems keep coming back**, tell the user. The
  plan may be underspecified, or the task may be beyond the implementer. Suggest either
  re-planning, or switching to a different implementer (another agent or model) for this ticket.
