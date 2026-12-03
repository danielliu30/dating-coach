"""Per-segment labels from the deterministic judge.

Weak labels (``outcome`` / ``reply_received``) assign one score to every
window in a conversation, so a trained model never sees within-conversation
variation — it can't learn that a segment near the end was worse than the
opening. This module emits ``segments[]`` for a row using the exact scoring
the serving heuristic applies: ``review_self_messages`` pairs each self
message with the reply it drew, and each ``chunk`` window's label is the
mean of its self-message scores (0.5 when a window has no self messages —
those windows are dropped by ``to_segment_rows``'s ``self_only`` anyway).

The labels are deterministic-code labels, not human ones, but they vary
within a conversation the way human segment labels do. Applied to
``source="synthetic"`` rows they turn template volume into real
per-segment supervision; rows that already carry ``segments`` (human
labels) are never touched.
"""

from __future__ import annotations

import statistics
from typing import Any, Dict, Iterable, List

from app.schemas import Message
from app.scoring.base import chunk
from app.scoring.heuristic import review_self_messages


def _to_message(raw: Dict[str, Any]) -> Message:
    return Message(
        position=int(raw["position"]),
        sender=raw["sender"],
        body=str(raw["body"]),
        sent_at=raw.get("sent_at"),
    )


def segment_labels(messages: Iterable[Dict[str, Any]], segment_size: int = 4) -> List[Dict[str, Any]]:
    """Score every ``segment_size`` window exactly as ``HeuristicScorer`` does.

    Returns schema-shaped ``{start_position, end_position, engagement_score}``
    entries covering the whole conversation.
    """
    ordered = [_to_message(m) for m in messages]
    reviews = {r.message.position: r for r in review_self_messages(ordered)}
    segments: List[Dict[str, Any]] = []
    for start, end, window in chunk(ordered, segment_size):
        window_scores = [reviews[m.position].score for m in window if m.position in reviews]
        score = max(0.0, min(1.0, statistics.fmean(window_scores))) if window_scores else 0.5
        segments.append(
            {"start_position": start, "end_position": end, "engagement_score": round(score, 4)}
        )
    return segments


def label_row(row: Dict[str, Any], segment_size: int = 4) -> Dict[str, Any]:
    """Add deterministic ``segments`` to a schema row that lacks them.

    Rows with existing ``segments`` (human labels take precedence) and rows
    with too few messages to form a window pass through unchanged.
    """
    if row.get("segments"):
        return row
    messages = row.get("messages") or []
    if not messages:
        return row
    return {**row, "segments": segment_labels(messages, segment_size)}
