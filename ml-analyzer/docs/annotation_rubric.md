# Annotation rubric — per-window engagement labels

The single convention for human-labeled `segments[].engagement_score` in the
eval sets (`data/eval_holdout.jsonl`, `data/eval_extended.jsonl`) and any
future labeled corpus. Both existing eval sets were labeled before this
rubric existed and mix two conventions — score every window the way this
document says, then the labels mean one thing.

## The score answers one question

> **How did the customer's messages in this window land, judged only by what
> the match did next?**

Score the *reception*, not the quality of the writing, the person's worthiness,
or where the conversation is heading. A well-written message that got a
one-word reply scores on the reply it drew.

## Rules

1. **Window-local.** Each window is scored only on the messages inside it and
   the replies (or silence) they drew. Do not carry an arc assumption across
   windows: a dying conversation does not make every later window low, and a
   hot conversation does not rescue a flat stretch.
2. **Self only.** The match's messages are evidence, never the scored object.
   A match's charming message in a window where the customer wrote nothing
   contributes no signal (see edge cases).
3. **Observable outcomes only.** Use what is visible: no reply, a short/low-
   effort reply, a substantive reply, a question back, a date proposal.
   Never guess *why* — boredom, distraction, and a match who left the app
   look identical and must be scored identically.
4. **Latency and effort count.** A same-hour engaged reply is better
   reception than a next-day short one, when timestamps exist.
5. **Determinism.** Two annotators applying this rubric to the same window
   should land within 0.1 of each other. If a window feels ambiguous, pick
   the anchor it most resembles, not the midpoint.

## Anchors (per window)

| Score | Observable reception |
| --- | --- |
| 0.0 | Customer's messages went completely unanswered. |
| 0.15 | Only perfunctory reply: "lol", "yeah", emoji, one-word answers. |
| 0.4 | Short replies with minimal effort: answers the question but adds nothing, no question back. |
| 0.6 | Real reply: answers and continues the thread (some substance, or a question back some of the time). |
| 0.85 | Engaged: substantive replies, asks questions, adds topics, clear momentum. |
| 1.0 | Exceptional: match is investing heavily — long replies, rapid cadence, concrete forward move (number, date). |

## Edge cases

- **Window with no customer messages** → score `0.5` and note "nothing of the
  customer's to review" — matches what the contract prompt tells scorers to
  emit for empty stretches.
- **Customer's final message has no recorded reply yet** → the match may
  simply not have answered. Score it on the *preceding* messages in the
  window; do not count the silence as a flaw.
- **Match writes paragraphs while the customer sends one-word messages** →
  score on how the *customer's* messages landed — usually the match is
  carrying the conversation and the customer's engagement is thin; that is a
  low-to-mid score, not a high one.
- **A window that is mostly match talk** → judge only the customer's messages
  in it; the volume of match text is evidence of *their* investment, not the
  customer's.
- **Out-of-band outcome hints** (`outcome`, `reply_received` fields) are
  conversation-level metadata — they may inform the annotator's confidence
  but never override per-window observation.

## For the eval relabel

1. Read the whole conversation once, then score each window independently —
  do not look at neighboring window scores while labeling one.
2. Write scores in this order: `start_position`, `end_position`,
   `engagement_score`, optional one-line `comment` citing the observable
   evidence (e.g. `"Message 4 drew 'lol'; Message 5 unanswered"`).
3. Windows keep the boundaries in the file — relabel scores, do not
   re-segment.
