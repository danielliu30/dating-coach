"""Emit (transcript -> analysis JSON) pairs for generative judge fine-tuning.

    python -m scripts.gen_judge_dataset --in data/synthetic.jsonl --out data/judge_train.jsonl

For each conversation row, ``HeuristicScorer`` produces a full analysis;
this script writes it back in the exact JSON contract ``LLMScorer._parse``
validates, so a small instruct model can be fine-tuned to author the same
judgements. Input is the boundary directive serving will send (same phrasing
as ``LLMScorer._user_prompt``) plus the ``training.dataset.transcript``
rendering — the ``[meta]`` line plus numbered messages — so the trained judge
segments at given boundaries rather than inventing its own.
``trajectory``/``reps``/``coach_referral`` are deliberately excluded:
those are computed in code after scoring, not model output.

Output rows: {"conversation_id", "user_id", "input": <transcript>,
"target": <contract JSON string>}.
"""

from __future__ import annotations

import argparse
import asyncio
import json
import logging
import sys
from pathlib import Path
from typing import Any, Dict, List

from app.config import get_settings
from app.schemas import AnalyzeRequest, Message, UserProfile
from app.scoring.base import chunk
from app.scoring.heuristic import HeuristicScorer
from training.dataset import transcript

logger = logging.getLogger(__name__)


def _contract(response) -> Dict[str, Any]:
    """Map an AnalyzeResponse to the JSON shape the LLM contract mandates."""
    return {
        "segments": [
            {
                "start_position": s.start_position,
                "end_position": s.end_position,
                "engagement_score": s.engagement_score,
                "comment": s.comment,
            }
            for s in response.segments
        ],
        "overall": {
            "engagement_score": response.overall.engagement_score,
            "summary": response.overall.summary,
            "strengths": response.overall.strengths,
            "improvements": response.overall.improvements,
            "reflection_questions": response.overall.reflection_questions,
            "patterns": response.overall.patterns,
            "probes": [
                {"kind": p.kind, "text": p.text, "anchor_positions": list(p.anchor_positions)}
                for p in response.overall.probes
            ],
            "goal_scores": [
                {"goal": g.goal, "score": g.score, "comment": g.comment}
                for g in response.overall.goal_scores
            ],
        },
    }


def _request(row: Dict[str, Any]) -> AnalyzeRequest:
    return AnalyzeRequest(
        conversation_id=row.get("conversation_id", ""),
        messages=[
            Message(
                position=int(m["position"]),
                sender=m["sender"],
                body=str(m["body"]),
                sent_at=m.get("sent_at"),
            )
            for m in row.get("messages", [])
        ],
        preferences=row.get("preferences"),
        profile=UserProfile(**row["profile"]) if row.get("profile") else None,
        focus_areas=list(row.get("focus_areas") or []),
        platform=row.get("platform") or "unknown",
    )


def judge_input(request: AnalyzeRequest, segment_size: int) -> str:
    """Prompt text: the serving-time boundary directive plus the transcript.

    Mirrors ``LLMScorer._user_prompt`` so a trained judge learns to segment
    at the boundaries serving will hand it, not invent its own.
    """
    boundaries = [(start, end) for start, end, _ in chunk(request.messages, segment_size)]
    segment_spec = ", ".join(f"[{start}-{end}]" for start, end in boundaries)
    return (
        f"Use exactly these segment boundaries (start-end message positions): {segment_spec}\n\n"
        f"{transcript(request.messages)}"
    )


async def judge_rows(rows: List[Dict[str, Any]], segment_size: int) -> List[Dict[str, Any]]:
    scorer = HeuristicScorer(segment_size=segment_size)
    out = []
    for row in rows:
        request = _request(row)
        response = await scorer.analyze(request)
        emitted = [(s.start_position, s.end_position) for s in response.segments]
        expected = [(start, end) for start, end, _ in chunk(request.messages, segment_size)]
        if emitted != expected:
            raise ValueError(
                f"{row.get('conversation_id')}: scorer segment boundaries {emitted} "
                f"do not match chunk boundaries {expected}"
            )
        out.append(
            {
                "conversation_id": row.get("conversation_id"),
                "user_id": row.get("user_id"),
                "input": judge_input(request, segment_size),
                "target": json.dumps(_contract(response), ensure_ascii=False),
            }
        )
    return out


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--in", dest="in_path", type=Path, required=True)
    parser.add_argument("--out", dest="out_path", type=Path, required=True)
    parser.add_argument("--segment-size", type=int, default=None, help="default: ML_SEGMENT_SIZE")
    args = parser.parse_args(argv)

    logging.basicConfig(level=logging.INFO, format="%(levelname)s %(name)s: %(message)s")
    segment_size = args.segment_size or get_settings().segment_size

    rows = [json.loads(line) for line in args.in_path.read_text(encoding="utf-8").splitlines() if line.strip()]
    pairs = asyncio.run(judge_rows(rows, segment_size))

    args.out_path.parent.mkdir(parents=True, exist_ok=True)
    args.out_path.write_text("\n".join(json.dumps(p, ensure_ascii=False) for p in pairs) + "\n", encoding="utf-8")
    logger.info("%s -> %s: %d judge pairs", args.in_path, args.out_path, len(pairs))
    return 0


if __name__ == "__main__":
    sys.exit(main())
