# Coaching-engine revision plan

The analyzer today is a scoring service: one-shot transcripts in, scores and
feedback prose out. The revision turns it into a coaching engine - analysis
becomes the evidence layer under a longitudinal, agency-preserving coaching
relationship that ends in a human coach when a pattern exceeds what text
feedback can fix.

Everything below is shaped by `app/coaching/brain.py` (the pillars are the
spec) and `app/coaching/agency.py` (the enforcement gate every generated text
passes through). Nothing in this plan drafts messages for the client: the
FEEDBACK pillar forbids it. Open-ended prompts that hand the thinking back are
the deliverable; reps constrain behaviour, never words.

## Workstream A - Longitudinal coaching

The gap that defines the revision: `similar_conversations` already gives
*transcript* memory (retrieval of what past conversations looked like), but
nothing carries *coaching* memory (what this client has already been told, and
whether it landed).

### A1. `prior_state` on AnalyzeRequest

```python
class CoachingState(BaseModel):
    open_patterns: List[str]        # patterns flagged in the last N analyses
    focus_areas: List[str]          # pillars the client is actively working on
    last_assessed_at: Optional[str] = None
    trend: Optional[Dict[str, Literal["improving", "stable", "worsening"]]] = None
    open_reps: List[Rep] = []       # see B3

prior_state: Optional[CoachingState] = None   # on AnalyzeRequest
```

- The worker digests persisted `profile_evidence` rows into this digest and
  attaches it to the request. Digest, not raw history: keeps the request
  small, keeps the analyzer stateless.
- Scorer prompt gains one rule: "open_patterns are things this client has
  already been told. If one recurs, say so plainly - recurrence is the
  finding." Heuristic gets the same comparison from its pattern table.
- `Overall` gains `trajectory: Dict[str, Literal["improving","stable",
  "recurring"]]` keyed by pattern.
- Verification: unit test feeding a fixed prior_state asserts the scorer
  names recurrence; worker test asserts the digest shape.

### A2. `coach_referral` - structured human handoff

```python
class CoachReferral(BaseModel):
    recommended: bool
    reason: Literal["beyond_text_feedback", "repeated_ignored_constraint",
                    "feelings_not_messages", "stalled_trajectory"]
    summary_for_coach: str   # agency-safe evidence packet
```

- Trigger conditions mirror the SUPPORT pillar verbatim: the pattern is about
  wants/fears/history rather than messages, or `trajectory` stays
  `recurring`/`worsening` across N analyses (stalled practice).
- `summary_for_coach` is generated under `enforce_agency` like every other
  text; it cites client messages, never mind-reads the match.
- App renders a booking CTA on `recommended=true`; the coach product receives
  the packet as session prep. The referral is the analyzer's ceiling made
  into a product path, not a failure state.

### A3. Trajectory-aware `goal_scores`

- `focus_areas` already exist per request; A3 makes them *persist*: worker
  keeps the client's active pillars on the profile and re-attaches them to
  each analysis until cleared, so `goal_scores` reports a per-pillar arc
  rather than one-off numbers.

## Workstream B - The coaching voice

### B1. Typed `prompts[]`

`reflection_questions` exists as `List[str]`; upgrade to typed probes so the
app can render them as interactions and measure engagement:

```python
class Probe(BaseModel):
    kind: Literal["pattern-probe", "want-check", "before-you-send",
                  "feeling-surface"]
    text: str                     # open question; never a drafted reply
    anchor_positions: List[int]   # the client's own messages it cites
```

Kinds and their stances (all open-ended; all cite the client's own words):

- `pattern-probe`: "Your last three messages each asked a question she had
  not asked back. What does that ratio tell you?"
- `want-check`: "You said you want someone who invests. What is her reply
  showing you - and what are you doing with it?"
- `before-you-send`: "Before the next one goes out: what do you want her to
  walk away feeling?"
- `feeling-surface`: names the client's own feeling as something to notice,
  never a diagnosis (SUPPORT: mixed feelings are information).

Backward compatible: `reflection_questions` stays emitted alongside until
clients migrate.

### B2. `POST /coach/probe` ("before you send")

The real-time surface: client holds a drafted message; the endpoint returns a
probe, never a rewrite.

```python
class ProbeRequest(BaseModel):
    thread_excerpt: List[Message]   # capped like AnalyzeRequest
    draft: str                      # the unsent message being examined
    preferences: Optional[str] = None
class ProbeResponse(BaseModel):
    prompts: List[Probe]
    # explicitly no suggested text - the field does not exist by design
```

- First generative endpoint: gated behind the D-batch guardrails (budget
  breaker, semaphore) and its own rate tier on the api side.
- Every prompt passes `enforce_agency`; draft and thread travel wrapped in
  `<untrusted_data>` markers exactly like #447.

### B3. `reps` - the practice loop

The loop-closer: a pattern without a rep is commentary. A rep is assigned
practice on the client's *own* behaviour - the same class of intervention a
human coach assigns between sessions.

```python
class Rep(BaseModel):
    pattern: str                    # what it targets
    constraint: str                 # the drill, e.g. "one question max per
                                    #  message, next 3 sends" - agency-safe:
                                    #  constrains behaviour, never drafts words
    verify_positions: int           # how many future messages it spans
    status: Literal["assigned", "in_progress", "met", "lapsed"]
```

Loop:

    analysis flags pattern -> rep assigned -> stored on profile
        ^                                          |
        +-- next /analyze: prior_state.open_reps ---+
            scorer verifies met/lapsed -> trajectory updates

- Rep catalogue: a small code table mapping issue codes
  (`repeated_ignored_constraint`, over-investing ratios, etc.) to drill
  templates - authored, not generated, so drills never drift from the pillars.
- Pillar check: "ask at most one question in your next three messages"
  constrains what the client *does*, never what they *say*.
- Every analysis answers "did the practice work?" - the coaching arc.

## Workstream C - Practice / simulation

### C1. `POST /sim/*` - practice matches

- Simulated partners from `data/personas.jsonl` (the eval personas are
  exactly what a sim partner needs - built to stand in for real matches).
- Session state lives in Postgres, owned by the api; the analyzer stays
  stateless and receives the full practice thread each turn - same shape as
  /analyze already accepts, zero new request model.
- LLM backend only; the heaviest LLM-cost surface on the map, so its own
  rate tier and the daily budget breaker are hard prerequisites.
- The turn output also passes `enforce_agency` where it speaks to the client
  (the persona's in-character messages are exempt but wrapped as untrusted
  data on the next turn - the persona itself is an injection vector and must
  never be treated as instructions).

### C2. Sim debrief

- When a sim ends, the practice thread runs through `/analyze` with persona
  context. The existing pipeline is the report card: scores, patterns,
  probes, reps - the whole coaching surface applied to practice.
- Sim transcripts carry the same privacy/consent treatment as real threads.

## Workstream D - Model roadmap (unchanged, re-motivated)

eval-in-image -> labeled agreement gate -> golden files -> fallback verify ->
observability (backend/latency/tokens/fell_back log) -> concurrency cap ->
daily budget breaker -> canary pct -> trained checkpoint -> LLM-as-tail.

Generative surfaces (B2, C1) make D non-optional: sim is the first feature
where cost scales with engagement, and the first where the model can be made
to *say* things rather than score things.

## Workstream E - Safety, woven into every generative PR

- `<untrusted_data>` markers on all user/persona text in generative prompts
  (extends the #447 discipline; sim personas are untrusted input, not system
  text).
- `enforce_agency` on every client-facing generated string.
- `/coach/probe` and `/sim/*` get their own api-side rate tiers; sim gets
  message-count caps per session.
- Sim/persona consent + persistence rules match real conversations.
- Pentest probes: add sim/probe injection cases to `pt-injection` once those
  endpoints land.

## Build order

    A1 prior_state        - the coaching memory; B3 and C2 read it
    B3 reps               - depends on A1's open_patterns; closes the loop
    A2 coach_referral     - the marketplace hook
    A3 goal-score arcs    - thin; rides A1's worker digest
    B1 typed prompts      - schema upgrade on an existing field
    D-batch               - eval gate, breaker, observability; before any gen
    B2 coach/probe        - first generative surface; needs D live
    C1+C2 sim             - needs the session-state call + LLM budget
    E inside every generative PR

Heuristic-first: A1 + B3 work without the LLM at all (the rep catalogue and
recurrence checks are deterministic), so "actual coaching" does not wait on
the model roadmap.

## Open decisions

1. `prior_state` shape: worker-digested `CoachingState` (proposed) vs raw
   evidence rows - digest keeps requests small and stateless.
2. Sim session-state owner: api/Postgres (proposed) vs analyzer-side - the
   former preserves scale-to-zero.
3. `before_you_send` UX: synchronous inline probe vs held-draft screen.
4. Rep catalogue: authored table (proposed) vs LLM-proposed drills under
   agency enforcement - authored is safer and cheaper; LLM proposals can
   come later once eval data exists.
