# Annotation rubric — per-window engagement labels and judgment voice

The single convention for human-labeled `segments[].engagement_score` and
human-written judgment prose in the eval sets (`data/eval_holdout.jsonl`,
`data/eval_extended.jsonl`) and any future labeled corpus. Both existing eval
sets were labeled before this rubric existed and mix two conventions — score
every window the way this document says, then the labels mean one thing.

This is a **baseline**: it will evolve as more labeled data exposes ambiguous
cases. When a case isn't covered, resolve it by the principles below and add
the case to this document.

## The coaching philosophy every judgment must express

These judgments exist to grow the customer's agency in their own
conversations. That belief has hard edges:

- **We judge reception, not people.** The score says how the customer's
  messages *landed* — never whether they were good, smooth, or worthy.
- **Evidence over interpretation.** Only what is visible counts: no reply,
  a short reply, an engaged reply, a question back, a forward move. We
  cannot know why the match behaved a way — boredom, distraction, and a
  dead phone look identical and are scored identically.
- **The customer always drives.** Judgment never drafts, suggests, or
  rewrites what they could have said — not even by example. It names what
  to *look at* (specificity, disclosure, intention, investment) and asks
  open questions the customer answers for themselves.
- **Honesty without verdict.** A stretch that drew silence is described
  plainly — "no reply" — not softened, and not inflated with speculation
  about what the match felt.

## Scoring rules

1. **Window-local.** Each window is scored only on the messages inside it
   and the replies (or silence) they drew. Do not carry an arc assumption
   across windows: a dying conversation does not make every later window
   low, and a hot conversation does not rescue a flat stretch.
2. **Self only.** The match's messages are evidence, never the scored
   object.
3. **Per-message, then average.** Score each customer message in the window
   by the reception it drew (see anchors), then the window score is the
   **mean of those message receptions**. Silence counts 0 for the message
   that drew it. A window is only as good as its average landing — one
   great line does not rescue two unanswered ones.
4. **Continuous scale.** Scores are any value in [0, 1], not restricted to
   anchor points. Anchors calibrate the *meaning* of reception levels; the
   mean of message scores rarely lands on an anchor.
5. **Latency and effort count.** A same-hour engaged reply is better
   reception than a next-day short one, when timestamps exist.
6. **Determinism.** Two annotators applying this rubric to the same window
   should land within 0.1 of each other. If a window feels ambiguous, pick
   the anchor each message most resembles rather than splitting differences
   differently.

## Reception anchors (per customer message)

| Anchor | Observable reception of that message |
| --- | --- |
| 0.0 | Unanswered. |
| 0.15 | Perfunctory reply: "lol", "yeah", emoji, one word. |
| 0.4 | Minimal-effort reply: answers the question but adds nothing and asks nothing back. "haha you?" without follow-through sits here — a reflexive echo is not engagement. |
| 0.6 | Real reply: some substance, or a question back — the match is participating, not just responding. |
| 0.85 | Engaged: substantive reply, questions, topic-adding — clear momentum. |
| 1.0 | Exceptional: heavy investment — long replies, rapid cadence, a concrete forward move (number, date). |

## Edge cases

- **Window with no customer messages** → `0.5`, comment "nothing of the
  customer's to review" — matches what the contract prompt tells scorers
  to emit for empty stretches.
- **Customer's final message has no recorded reply yet** → the match may
  not have answered yet. Score it on the *preceding* messages in the
  window; do not count the silence as a flaw. If the unreplied message is
  the only one in the window, score `0.5` and note it.
- **Match carries the window** (paragraphs from them, one-liners from the
  customer) → the match's investment is evidence of their interest, not
  the customer's. The customer's thin messages usually mean low-to-mid
  reception credit: they drew replies, but to near-zero effort.
- **Match-initiated windows** (customer only reacts) → score how the
  customer's *reactions* landed; a customer who only answers is judged on
  whether their answers sustained the thread.
- **Out-of-band outcome fields** (`outcome`, `reply_received`) are
  conversation-level metadata — they inform confidence but never override
  per-window observation.

## Judgment prose — writing feedback in the house voice

The `comment` per segment and any `summary`/`improvements`/`strengths`/
`reflection_questions` text must follow the same rules the serving contract
enforces — these labels teach a model to speak:

- **Cite the observable evidence exactly**: `Message 4 ("hey u?") drew a
  one-word reply` — cite messages as `Message N ("brief quote")`, N = the
  message's 1-based position.
- **Name the visible shape, not the motive**: "three consecutive check-ins
  with no thread added" is allowed; "you came on too strong" is not.
- **End every improvement with an open question** naming the lever the
  customer controls — specificity, disclosure, intention, or investment —
  e.g. *"what were you hoping to learn about them, and what of your own
  interest could sit alongside the question?"* Never a bare "is it worth
  thinking about?"
- **Strengths cite wins the same way**: quote the customer's own words that
  drew an engaged reply.
- **Reflection questions turn inward**: "did I actually enjoy this?", "was
  I putting in more than they were — and did that feel okay?" — never
  instructions.
- **Patterns name recurrences only**: observable shapes across the
  conversation (share of questions asked, energy shifts, follow-ups after
  silence). Descriptive, no advice, no causes. `[]` when nothing recurs.
- **Banned everywhere**: drafting replies ("you could say…"), causal claims
  ("they lost interest", "turned them off"), match evaluation, and profile
  critique.

## Worked examples

**Window: messages 0–3.** Customer: `[0] "hey" [2] "whats up"`. Match:
`[1] "hi" [3] "not much"`.
Message receptions: "hey" drew "hi" (0.15 — perfunctory), "whats up" drew
"not much" (0.15). Window score: **0.15**.
Comment: `Messages 1 and 3 ("hey", "whats up") each drew one-word replies —
two openers with no thread to grab; what detail from their profile could a
first message hook onto?`

**Window: messages 4–7.** Customer: `[5] "your photo in Lisbon — did you
live there?" [7] "I spent a summer there too, the bakery on Rua Nova was my
whole personality"`. Match: `[4] (unreplied) [6] "yes! two years — I still
dream about those pastries"`.
Receptions: the Lisbon question drew an engaged reply (0.85); the bakery
follow-up has no reply *yet recorded inside the window* — per the edge
case, do not count unrecorded silence: score on the message that has an
observable reception → **0.85**. (If the next window shows it went
unanswered, that message's reception is scored there by convention — or,
simpler: an unreplied-at-end message is excluded from the window's mean.)
Comment: `Message 6's specific question drew an engaged, warm reply —
grounding an opener in their profile works; what made that question easy
to answer?`

**Window: messages 8–11.** Customer: `[9] "cool"`. Match:
`[8] long enthusiastic story [10] another paragraph [11] "anyway what are
you up to this weekend?"`.
Receptions: "cool" drew a question and continued enthusiasm — but a
one-word message drawing match investment reflects the *match's* effort.
The customer's message landed as thin acknowledgment that the match
happened to push through: reception anchor is the reply's *quality* (0.6 —
real reply, question back), but annotator notes the asymmetry → **0.6**,
comment: `The match's energy carried this window — Message 10 ("cool")
gave them little to work with and they still offered a concrete thread;
what could a reply with one piece of your own weekend in it have given
them to answer?`

## For the eval relabel

1. Read the whole conversation once, then score each window independently —
   do not look at neighboring window scores while labeling one.
2. Per window write: `start_position`, `end_position`,
   `engagement_score`, optional one-line `comment` citing observable
   evidence in the house voice.
3. Keep the boundaries in the file — relabel scores and prose, do not
   re-segment.
