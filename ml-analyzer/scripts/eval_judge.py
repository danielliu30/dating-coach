"""Score a generative judge adapter against a labeled eval set.

    python -m scripts.eval_judge --model-dir artifacts/judge-v3 \
        --data data/eval_holdout.jsonl --out artifacts/judge-v3/holdout_raw.jsonl

For each conversation the adapter is asked for the full analysis contract at
the serving-time boundaries; every raw completion is written per-row so
failed outputs stay inspectable. The summary reports how many completions
were valid contract JSON, how many used exactly the injected boundaries, and
the MAE of emitted scores against human segment labels on windows where
boundaries coincide. Torch/peft are imported lazily so the metric helpers
are testable without the training dependencies.
"""

from __future__ import annotations

import argparse
import json
import logging
import sys
from pathlib import Path
from typing import Any, Dict, Iterator, List, Optional, Sequence, Tuple

from app.config import get_settings
from app.schemas import AnalyzeRequest, Message
from app.scoring.base import chunk
from app.scoring.judge import JUDGE_PROMPT_TEMPLATE, JUDGE_SYSTEM, judge_transcript
from training.dataset import TrainingExample, load_jsonl

logger = logging.getLogger(__name__)

# Completion classification, most-informative first.
OK = "ok"
INVALID_JSON = "invalid_json"
BOUNDARY_MISMATCH = "boundary_mismatch"
CONTRACT_FAIL = "contract_fail"


def _request(example: TrainingExample) -> AnalyzeRequest:
    return AnalyzeRequest(
        conversation_id=example.conversation_id,
        messages=[
            Message(position=m.position, sender=m.sender, body=m.body, sent_at=m.sent_at)
            for m in example.messages
        ],
    )


def classify(raw: str, boundaries: Sequence[Tuple[int, int]]) -> str:
    """Classify one raw completion the way serving would experience it."""
    from app.scoring.llm import parse_contract

    try:
        parse_contract(raw, list(boundaries), model_version="eval")
    except Exception:
        try:
            payload = json.loads(raw.strip())
            emitted = [(int(s["start_position"]), int(s["end_position"])) for s in payload["segments"]]
            return BOUNDARY_MISMATCH if emitted != list(boundaries) else CONTRACT_FAIL
        except Exception:
            return INVALID_JSON
    return OK


def summarize(records: Sequence[Dict[str, Any]]) -> Dict[str, Any]:
    """Aggregate per-row eval records into headline metrics.

    Each record carries ``raw`` (the model's completion), ``boundaries`` (the
    injected segment boundaries) and ``human`` ({(start, end): score} labels).
    """
    counts = {OK: 0, INVALID_JSON: 0, BOUNDARY_MISMATCH: 0, CONTRACT_FAIL: 0}
    boundary_exact = 0
    diffs: List[float] = []
    for record in records:
        status = classify(record["raw"], record["boundaries"])
        counts[status] += 1
        try:
            emitted = {
                (int(s["start_position"]), int(s["end_position"])): float(s["engagement_score"])
                for s in json.loads(record["raw"].strip())["segments"]
            }
        except Exception:
            continue
        if list(emitted) == list(record["boundaries"]):
            boundary_exact += 1
        diffs.extend(abs(emitted[b] - h) for b, h in record["human"].items() if b in emitted)
    n = len(records)
    return {
        "n": n,
        "valid": counts[OK],
        "invalid_json": counts[INVALID_JSON],
        "boundary_mismatch": counts[BOUNDARY_MISMATCH],
        "contract_fail": counts[CONTRACT_FAIL],
        "boundary_exact": boundary_exact,
        "scored_windows": len(diffs),
        "mae": round(sum(diffs) / len(diffs), 4) if diffs else None,
    }


def load_adapter(model_dir: Path):
    """Load the LoRA adapter + tokenizer; training deps are optional."""
    import torch
    from peft import AutoPeftModelForCausalLM
    from transformers import AutoTokenizer

    tokenizer = AutoTokenizer.from_pretrained(str(model_dir))
    model = AutoPeftModelForCausalLM.from_pretrained(
        str(model_dir), torch_dtype=torch.bfloat16 if torch.cuda.is_available() else torch.float32,
        device_map="auto" if torch.cuda.is_available() else None,
    )
    model.eval()
    return tokenizer, model


def generate(
    tokenizer: Any,
    model: Any,
    example: TrainingExample,
    segment_size: int,
    max_new_tokens: int,
) -> Tuple[str, List[Tuple[int, int]]]:
    """One completion plus the boundaries the model was asked to use."""
    import torch

    request = _request(example)
    boundaries = [(s, e) for s, e, _ in chunk(request.messages, segment_size)]
    user = JUDGE_PROMPT_TEMPLATE.format(transcript=judge_transcript(request, boundaries))
    prompt = tokenizer.apply_chat_template(
        [{"role": "system", "content": JUDGE_SYSTEM}, {"role": "user", "content": user}],
        tokenize=False,
        add_generation_prompt=True,
    )
    inputs = tokenizer(prompt, return_tensors="pt").to(model.device)
    with torch.no_grad():
        out = model.generate(
            **inputs, max_new_tokens=max_new_tokens, do_sample=False, pad_token_id=tokenizer.eos_token_id
        )
    return tokenizer.decode(out[0][inputs["input_ids"].shape[1] :], skip_special_tokens=True), boundaries


def iter_records(
    model_dir: Path,
    rows: Sequence[TrainingExample],
    segment_size: int,
    max_new_tokens: int,
) -> Iterator[Dict[str, Any]]:
    tokenizer, model = load_adapter(model_dir)
    for row in rows:
        try:
            raw, boundaries = generate(tokenizer, model, row, segment_size, max_new_tokens)
        except Exception:
            logger.exception("generation failed for %s", row.conversation_id)
            continue
        yield {
            "conversation_id": row.conversation_id,
            "raw": raw,
            "boundaries": boundaries,
            "human": {
                (s.start_position, s.end_position): s.engagement_score for s in row.segments
            },
        }


def main(argv: Optional[List[str]] = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--model-dir", type=Path, required=True)
    parser.add_argument("--data", type=Path, required=True)
    parser.add_argument("--out", type=Path, default=None, help="write per-row raws here (jsonl)")
    parser.add_argument("--limit", type=int, default=None)
    parser.add_argument("--segment-size", type=int, default=None, help="default: ML_SEGMENT_SIZE")
    parser.add_argument("--max-new-tokens", type=int, default=4096)
    args = parser.parse_args(argv)

    logging.basicConfig(level=logging.INFO, format="%(levelname)s %(name)s: %(message)s")
    segment_size = args.segment_size or get_settings().segment_size
    rows = load_jsonl(str(args.data))[: args.limit]
    logger.info("evaluating %s on %d conversations", args.model_dir, len(rows))

    records = list(iter_records(args.model_dir, rows, segment_size, args.max_new_tokens))
    if args.out:
        args.out.parent.mkdir(parents=True, exist_ok=True)
        args.out.write_text(
            "\n".join(
                json.dumps({"conversation_id": r["conversation_id"], "raw": r["raw"]}, ensure_ascii=False)
                for r in records
            )
            + "\n",
            encoding="utf-8",
        )

    report = summarize(records)
    report.update({"model_dir": str(args.model_dir), "data": str(args.data)})
    print(json.dumps(report, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
