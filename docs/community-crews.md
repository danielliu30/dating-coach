# Crews — peer accountability matching (design)

Design only — implementation lands as the PR stack in §9. Product context and
competitive analysis live in the tracking issue; this doc is the technical
spec.

## 1. Concept

Users opt in to be matched into a small **crew** (3–5 people) of peers at a
similar point in their dating-coaching journey. A crew gets a bounded group
chat and a weekly check-in prompt tied to the goals its members share. The
system introduces members; users never browse or search for people.

The match signal is the differentiator: `coaching_goals` (declared pillars)
+ `goal_scores` trajectories (measured progress) — evidence of where someone
is, not vibes. No competitor matches on measured journey.

Explicit non-goals: no public profiles, no user search/discovery, no open
forums, no feed, no cross-user transcript access. Ever.

## 2. Decisions

| Question | Decision | Why |
|---|---|---|
| Group shape | Crew of 3–5, formed once, dissolves on request/timeout | Small enough for real accountability, large enough to survive one dropout; matches Keepler's private-cohort pattern that works |
| Matching cadence | Nightly worker job proposes crews; members confirm via notification | Batch matching keeps the hot path free; mutual opt-in prevents drive-by adds |
| Match features | `coaching_goals` overlap + `goal_scores` trajectory similarity + activity recency | Goals give topic overlap; trajectories give "where they are"; recency filters ghosts. All data already exists or lands with #464/#465 |
| Chat substrate | Reuse `chat_threads`/`chat_messages` with `kind='crew'` + `crew_id` | WS fan-out, history, presence, offline queueing all already work; DMs stay `kind='dm'` |
| Who sees what | Members see each other's `display_name`, goal labels, and *score deltas* — never transcripts, never raw scores of others beyond coarse band | Score deltas are the social proof; raw per-conversation scores are too revealing and invite comparison/competition |
| Moderation v1 | Report/block per message + member, crew auto-pause on report, admin review queue | Matches existing ops surface; crew size bounds blast radius. Coach-in-crew moderation is v2 |
| Eligibility | Opt-in flag + ≥1 coaching goal + ≥1 completed analysis | A crew with no data to match on or no practice history is just a chat room |
| Dissolution | Any member can leave; crew below 2 members dissolves; 90-day inactivity auto-dissolves | Prevents zombie crews and awkward 2-person leftovers |

Rejected alternatives:

- **Open community/forum** — different product, unbounded moderation,
  dilutes coaching focus; the agency philosophy argues against it.
- **1:1 matching only** — higher match quality but fragile (one ghost kills
  it); crews absorb attrition.
- **Coach-facilitated crews v1** — right long-term monetization, but needs
  coach supply + scheduling first; peer-only proves demand cheaper.
- **Anonymous crews** — kills the accountability loop (you can't follow up
  with "how did it go?" a stranger); pseudonymous-but-persistent is enough.

## 3. Data model — migration `000020_crew` (number TBD at PR time)

```sql
ALTER TABLE chat_threads
    ADD COLUMN kind text NOT NULL DEFAULT 'dm'
        CHECK (kind IN ('dm', 'crew')),
    ADD COLUMN crew_id uuid;

CREATE TABLE crews (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    status       text NOT NULL DEFAULT 'forming'
                 CHECK (status IN ('forming', 'active', 'dissolved')),
    formed_at    timestamptz,
    dissolved_at timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE crew_members (
    crew_id    uuid NOT NULL REFERENCES crews (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    status     text NOT NULL DEFAULT 'invited'
               CHECK (status IN ('invited', 'active', 'declined', 'left')),
    invited_at timestamptz NOT NULL DEFAULT now(),
    joined_at  timestamptz,
    PRIMARY KEY (crew_id, user_id)
);

CREATE TABLE crew_matches (             -- audit + idempotency for the matcher
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    matched_at timestamptz NOT NULL DEFAULT now(),
    crew_id    uuid REFERENCES crews (id) ON DELETE SET NULL,
    PRIMARY KEY (user_id, matched_at)    -- one proposal per user per run is enforced in code
);

CREATE TABLE crew_reports (             -- moderation queue
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    crew_id     uuid NOT NULL REFERENCES crews (id) ON DELETE CASCADE,
    reporter_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    message_id  uuid REFERENCES chat_messages (id) ON DELETE SET NULL,
    reason      text NOT NULL,
    status      text NOT NULL DEFAULT 'open'
                CHECK (status IN ('open', 'reviewed', 'actioned', 'dismissed')),
    created_at  timestamptz NOT NULL DEFAULT now()
);
```

`users` gains `crew_opt_in boolean NOT NULL DEFAULT false` — added in the
same migration (backward-compatible: old code ignores the column, new code
defaults everyone out).

Why separate `crew_members` instead of a members array on `crews`: per-member
lifecycle (invited→declined/left) is queryable, and `crew_reports`/`crew_matches`
join cleanly. `chat_threads.kind` keeps one message store — WS, history,
presence need zero changes.

## 4. Matching algorithm (worker `/tasks/crew-match`, nightly)

```
1. candidates = users WHERE crew_opt_in AND email_verified
               AND coaching_goals != '{}' AND has ≥1 completed analysis
               AND not in an active/forming crew AND not declined in last 30d
2. embed each candidate's journey vector:
     goal one-hot(coaching_goals)                    -- 3 dims today
     + latest goal_scores per pillar (normalized)     -- trajectory-aware once #464 lands
     + delta vs their first analysis (improvement direction)
   → pgvector or plain cosine in Go; corpus is ~10²–10³ rows, brute force fine
3. greedy seed-and-grow:
     pick candidate with fewest prior matches → find 4 nearest neighbors
     with goal overlap ≥ 1 pillar → form crew if mutual-distance below threshold
4. write crew(status='forming') + members(status='invited') + crew_matches rows
5. notify each invitee (existing notifications table + email outbox)
```

Thresholds and weights are config (`CREW_*` env family), not constants —
they'll need tuning against real opt-in data. Matcher is idempotent per run:
`crew_matches` prevents re-proposing the same crew composition.

## 5. API surface (all under `/api/v1`)

```
POST   /crew/opt-in            { enabled: bool }         -- flips users.crew_opt_in
GET    /crew/me                -> { crew: {...members}, pending_invites: [...] }
POST   /crew/invites/:id/respond  { accept: bool }       -- forming → active when ≥3 accept
POST   /crew/leave             -- member leaves; crew dissolves if <2 active
GET    /crew/:id/members       -> display_name, goal labels, score band, joined_at
POST   /crew/:id/report        { message_id?, reason }   -- crew_reports row + crew pause flag
GET    /admin/crew-reports     -- admin queue (existing admin auth)
```

Chat reuses `POST /chat/...` — thread list endpoint filters `kind='crew'`
threads into a "Crews" section alongside DM threads. Message payloads carry
`crew_id` implicitly via `thread_id`; no new WS events.

Score-band sharing: `GET /crew/:id/members` returns each member's *latest*
per-pillar score mapped to a 3-band label (`early` / `building` / `strong`,
thresholds in config). Raw floats stay private — bands are enough for "I'm
behind/ahead of them" without enabling precise comparison.

## 6. Privacy & safety boundaries

- **Transcripts never cross**: crew members cannot call
  `conversationMessages` on each other's data — that endpoint stays
  owner-scoped and crew membership grants no analysis access.
- **Score bands, not scores**: coarse labels only (§5).
- **Report → pause**: first report on a crew sets `status='paused'` (new
  enum value) hiding the thread from non-reporter members until admin review;
  reporter keeps access. Prevents pile-ons and evidence destruction.
- **No screenshots-of-third-parties policy** carried over in community
  guidelines copy (Coachful's checklist flagged this as a real problem).
- **18+ only** — already enforced by birthdate/attestation at signup; crew
  opt-in re-asserts it.
- **Right to dissolve**: any member leaves unilaterally; leaving deletes
  their `crew_members` row but keeps `chat_messages` (they're the crew's
  record; departed member loses read access).

## 7. Weekly check-in

Existing `notifications` + timed worker loop (`/tasks/*` pattern with
advisory locks) posts a prompt to each active crew: rotate through members'
declared goals — "this week: notice one moment you could have asked a
question instead of performing." Prompt is generated from the crew's shared
goal set, not per-user data, so it's cheap and private. Reply is just a
normal crew message — no new machinery.

## 8. Rollout phases

| Phase | Scope | Gate |
|---|---|---|
| **v1** | opt-in flag, matching job, crew chat, report/block, admin queue | internal dogfood only (`crew_opt_in` behind config flag) |
| **v2** | score-band member cards, weekly check-in prompts, crew streaks | v1 moderation queue proven (no unresolved reports >72h) |
| **v3** | coach-facilitated crews (coach as moderator, paid tier) | coach supply exists; revenue decision |

v1 ships dark — the feature flag means zero user-visible change until the
matching quality is validated on synthetic/historical data.

## 9. PR decomposition (per pr-granularity)

1. Migration: `crew_opt_in` column + `kind`/`crew_id` on `chat_threads` (schema only)
2. `crew_opt_in` on profile PATCH + `GET /crew/me` opt-in state (api)
3. `crews`/`crew_members`/`crew_matches`/`crew_reports` tables + sqlc queries
4. Crew invite/respond/leave endpoints (api)
5. Chat `kind='crew'` support in thread list/send paths (api + app)
6. `POST /crew/:id/report` + admin review queue (api)
7. Worker `/tasks/crew-match` nightly matcher
8. App UI: opt-in toggle, crew section in threads, member cards, report flow
9. Weekly check-in task + prompt generation

Each is independently mergeable; 1–3 are pure schema/contract, 4–6 are api
consumers, 7 is worker, 8–9 are app/tasks.

## 10. Open questions

- **Match threshold tuning** — needs real opt-in data; ship v1 dark and log
  match distances to calibrate.
- **Coach-in-crew v3 economics** — free peer crews vs paid coach-moderated;
  likely the monetization hook but deferred.
- **Cross-goal crews** — is overlap ≥1 pillar enough, or require majority
  overlap? A/B once data exists.
- **Under-18 / vulnerable users** — dating-adjacent peer groups attract
  higher-risk members; may need stricter report SLAs than standard ops.
