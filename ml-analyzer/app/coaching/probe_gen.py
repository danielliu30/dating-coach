"""before_you_send: deterministic probes for a draft before it goes out.

Every output is an open question the client sits with - never a rewrite, never
a suggested alternative, never a verdict. That is the whole design: the client
always writes their own messages; the probe only makes sure they cannot
not-think first. Authored, not generated, so it works on the heuristic path
with no model at all.
"""

import re
from typing import Optional

from ..schemas import Probe, ProbeRequest

_WORD = re.compile(r"[A-Za-z']+")

MAX_PROBES = 4
LONG_DRAFT_WORDS = 60
MULTI_QUESTION = 2
UNANSWERED_STREAK = 2
GOAL_CHARS = 200


def _goal_text(goal: Optional[str]) -> str:
    """The client's stated goal flattened to one bounded line for probe text."""
    if not goal:
        return ""
    return " ".join(goal.split())[:GOAL_CHARS]


def before_you_send(request: ProbeRequest) -> list[Probe]:
    """Open questions worth sitting with before the draft goes out.

    Always leads with the pause question, then adds one probe per observable
    feature of the draft: length relative to a normal send, several questions
    stacked into one message, or a send that would extend an unanswered
    streak. Anchors cite the client's own thread messages where the feature
    lives in the thread rather than the draft. A stated goal adds a
    want-check probe right behind the pause question.
    """
    probes = [
        Probe(
            kind="before-you-send",
            text="Before this goes out: what do you want them to feel reading it?",
        )
    ]

    goal = _goal_text(request.goal)
    if goal:
        probes.append(
            Probe(
                kind="want-check",
                text=(
                    f"You said your goal is \"{goal}\" - does this draft move toward that, "
                    "or is it just filling the silence?"
                ),
            )
        )

    word_count = len(_WORD.findall(request.draft))
    draft_probes: list[Probe] = []
    if word_count >= LONG_DRAFT_WORDS:
        draft_probes.append(
            Probe(
                kind="pattern-probe",
                text="That is a long send - what is the one thing you want them to take from it?",
            )
        )

    if request.draft.count("?") >= MULTI_QUESTION:
        draft_probes.append(
            Probe(
                kind="pattern-probe",
                text="Several questions in one message - which one do you actually want answered?",
            )
        )

    ordered = sorted(request.thread, key=lambda m: m.position)
    tail = [m for m in ordered if m.sender == "self"]
    streak = 0
    for m in reversed(ordered):
        if m.sender == "self":
            streak += 1
        else:
            break
    streak_probe = None
    if streak >= UNANSWERED_STREAK and tail:
        streak_probe = Probe(
            kind="pattern-probe",
            text=(
                f"This would be message {streak + 1} in a row without a reply - "
                "what are you hoping this one changes?"
            ),
            anchor_positions=[m.position for m in ordered[-streak:][:6]],
        )

    # The cap is 4: the anchored streak probe outranks the draft-only feature
    # probes, so overflow trims those first (multi-question, then length).
    while len(probes) + len(draft_probes) + (1 if streak_probe else 0) > MAX_PROBES and draft_probes:
        draft_probes.pop()
    probes.extend(draft_probes)
    if streak_probe is not None:
        probes.append(streak_probe)
    return probes[:MAX_PROBES]
