# Global rules — apply to every session, every code change

## PR granularity (strictest standard — no exceptions)

- One function OR one self-contained piece of logic per PR. If a feature is
  bigger than that, it becomes multiple stacked PRs — even when the pieces
  serialize on a shared dependency (schema, helper, query).
- Schema/contract changes are their own PR; each consumer (scorer, worker,
  route) is a separate stacked PR.
- Tests ship in the same PR as the code they cover — never separate, never deferred.
- Stacked PRs branch off the parent's head branch and declare `Depends on: #N`
  in the body. Merge order: dependencies first.

## Workflow skills are mandatory, not optional

- Invoke the repo's workflow skills at the start of every code-change task,
  without being asked: `dev-cycle`, `coding-efficiency`, `pr-granularity`,
  `dating-coach-verify`, `review` (self-review before reporting). Equivalent
  skills in other repos likewise.
- Never pause to ask permission — operate autonomously; report, don't ask.

## Verification

- Verify with the cheapest sufficient check before reporting; fix CI red
  rather than reporting around it.
