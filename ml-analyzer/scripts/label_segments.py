"""Add deterministic per-segment labels to a training JSONL.

    python -m scripts.label_segments --in data/synthetic.jsonl --out data/synthetic_labeled.jsonl

Each row without ``segments`` gets them from ``training.labeler`` — the
same per-self-message scoring ``HeuristicScorer`` serves, so synthetic
conversations carry within-conversation score variation that weak outcome
labels can't express. Rows with existing ``segments`` (human labels) pass
through untouched.
"""

from __future__ import annotations

import argparse
import json
import logging
import sys
from pathlib import Path

from training.dataset import DEFAULT_WINDOW_SIZE
from training.labeler import label_row

logger = logging.getLogger(__name__)


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--in", dest="in_path", type=Path, required=True)
    parser.add_argument("--out", dest="out_path", type=Path, required=True)
    parser.add_argument("--segment-size", type=int, default=DEFAULT_WINDOW_SIZE)
    args = parser.parse_args(argv)

    logging.basicConfig(level=logging.INFO, format="%(levelname)s %(name)s: %(message)s")

    labeled = skipped = 0
    out_lines = []
    for line in args.in_path.read_text(encoding="utf-8").splitlines():
        if not line.strip():
            continue
        row = json.loads(line)
        had = bool(row.get("segments"))
        row = label_row(row, args.segment_size)
        if row.get("segments") and not had:
            labeled += 1
        else:
            skipped += 1
        out_lines.append(json.dumps(row))

    args.out_path.parent.mkdir(parents=True, exist_ok=True)
    args.out_path.write_text("\n".join(out_lines) + "\n", encoding="utf-8")
    logger.info(
        "%s -> %s: %d rows labeled, %d already had segments or no messages",
        args.in_path, args.out_path, labeled, skipped,
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
