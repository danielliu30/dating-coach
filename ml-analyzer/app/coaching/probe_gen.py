"""before_you_send: deterministic probes for a draft before it goes out.

Every output is an open question the client sits with - never a rewrite, never
a suggested alternative, never a verdict. That is the whole design: the client
always writes their own messages; the probe only makes sure they cannot
not-think first. Authored, not generated, so it works on the heuristic path
with no model at all.
"""

import re

from ..schemas import Probe, ProbeRequest

_WORD = re.compile(r"[A-Za-z']+")

MAX_PROBES = 4
LONG_DRAFT_WORDS = 60
MULTI_QUESTION = 2
UNANSWERED_STREAK = 2


def before_you_send(request: ProbeRequest) -> list[Probe]:
    """Open questions worth sitting with before the draft goes out.

    Always leads with the pause question, then adds one probe per observable
    feature of the draft: length relative to a normal send, several questions
    stacked into one message, or a send that would extend an unanswered
    streak. Anchors cite the client's own thread messages where the feature
    lives in the thread rather than the draft.
    """
    probes = [
        Probe(
            kind="before-you-send",
            text="Before this goes out: what do you want them to feel reading it?",
        )
    ]

    word_count = len(_WORD.findall(request.draft))
    if word_count >= LONG_DRAFT_WORDS:
        probes.append(
            Probe(
                kind="pattern-probe",
                text="That is a long send - what is the one thing you want them to take from it?",
            )
        )

    if request.draft.count("?") >= MULTI_QUESTION:
        probes.append(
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
    if streak >= UNANSWERED_STREAK and tail:
        probes.append(
            Probe(
                kind="pattern-probe",
                text=(
                    f"This would be message {streak + 1} in a row without a reply - "
                    "what are you hoping this one changes?"
                ),
                anchor_positions=[m.position for m in ordered[-streak:][:6]],
            )
        )

    return probes[:MAX_PROBES]
