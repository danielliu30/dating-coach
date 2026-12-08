"""Rescore saved judge eval raws against relabeled (rubric) eval sets.

No generation: replays the serving-path contract parse on each saved raw
completion, then computes the same overlap-weighted MAE eval_compare uses —
once against the original labels and once against the rubric labels.

Usage:
    python scripts/rescore_judge_raws.py \
        --raws artifacts/judge-v3/eval_holdout_raw.jsonl \
        --eval data/eval_holdout.jsonl --eval data/eval_holdout_rubric.jsonl
"""

import argparse
import json
import math
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))

from app.config import get_settings
from app.schemas import Message
from app.scoring.base import chunk
from app.scoring.llm import parse_contract


def mae(a, b):
    diffs = [abs(x - y) for x, y in zip(a, b)]
    return sum(diffs) / len(diffs) if diffs else math.nan


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--raws", type=Path, required=True)
    p.add_argument("--eval", type=Path, action="append", required=True,
                   help="Eval JSONL with labeled segments; repeatable (old + rubric)")
    args = p.parse_args()

    settings = get_settings()
    raws = {json.loads(l)["conversation_id"]: json.loads(l)["raw"]
            for l in args.raws.read_text().splitlines() if l.strip()}

    for eval_path in args.eval:
        labels = {}
        conversations = {}
        for line in eval_path.read_text().splitlines():
            if not line.strip():
                continue
            row = json.loads(line)
            cid = row["conversation_id"]
            labels[cid] = [(s["start_position"], s["end_position"], s["engagement_score"])
                           for s in row.get("segments", [])]
            conversations[cid] = row["messages"]

        valid = 0
        humans, preds = [], []
        for cid, raw in raws.items():
            if cid not in labels:
                continue
            msgs = conversations[cid]
            boundaries = [(s, e) for s, e, _ in chunk(
                [Message(position=m["position"], sender=m["sender"],
                         body=m["body"], sent_at=m.get("sent_at")) for m in msgs],
                settings.segment_size,
            )]
            try:
                resp = parse_contract(raw, boundaries, model_version="rescore",
                                      require_exact_boundaries=False)
            except Exception:
                continue
            valid += 1
            pred_by_pos = {}
            for s in resp.segments:
                for pos in range(s.start_position, s.end_position + 1):
                    pred_by_pos.setdefault(pos, s.engagement_score)
            for hs, he, hscore in labels[cid]:
                window_scores = [pred_by_pos[pos] for pos in range(hs, he + 1)
                                 if pos in pred_by_pos]
                if len(window_scores) == (he - hs + 1):
                    humans.append(hscore)
                    preds.append(sum(window_scores) / len(window_scores))

        print(f"{args.raws.parent.name} x {eval_path.name}: "
              f"valid {valid}/{len(raws)}  windows {len(humans)}  MAE {mae(humans, preds):.3f}")


if __name__ == "__main__":
    main()
