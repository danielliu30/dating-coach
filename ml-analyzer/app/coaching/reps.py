"""The rep catalogue: authored drills a flagged pattern gets assigned.

Drills are written by hand, never generated - a pattern cannot smuggle a
suggestion into the response, and every rep stays inside the pillars because it
constrains what the client *does*, never what they *say*. Keys are lowercase
fragments matched against the pattern's fingerprint (see
``scoring.base.pattern_fingerprint``), so a detector's changing counts do not
break the match; unmatched patterns simply get no rep.
"""

from __future__ import annotations

from typing import Optional

# fragment -> drill constraint (agency-safe: behavioural bounds, no wording)
REP_CATALOGUE = {
    "none came back":
        "Send at most one message, then wait for a reply before the next send; hold this for your next 3 sends.",
    "not one came back":
        "Send at most one message, then wait for a reply before the next send; hold this for your next 3 sends.",
    "as many words":
        "Keep each of your next 3 messages under 20 words.",
    "unanswered messages":
        "Send at most one message, then wait for a reply before the next send; hold this for your next 3 sends.",
}


def rep_for_pattern(fingerprint: str) -> Optional[str]:
    """The catalogue drill for a pattern fingerprint, or None when no rep exists yet."""
    for fragment, drill in REP_CATALOGUE.items():
        if fragment in fingerprint:
            return drill
    return None
