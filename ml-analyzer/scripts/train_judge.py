#!/usr/bin/env python
"""LoRA fine-tune a small instruct model to author the /analyze JSON contract.

    pip install -r requirements-train.txt   # with peft uncommented
    python -m scripts.train_judge --data data/judge_train.jsonl --out artifacts/judge

Each row of ``--data`` is a ``scripts.gen_judge_dataset`` pair: ``input`` is
the serving transcript rendering, ``target`` is the exact JSON contract
``LLMScorer._parse`` validates. Training is standard causal-LM SFT with the
loss masked to the target (JSON) tokens only, so the model learns to emit
the contract, not to recite the transcript.

Saves a PEFT adapter + tokenizer plus ``training_meta.json``; serving parses
the generated text through the same validation as the LLM backend before it
is allowed to stand in for a judgement.
"""

from __future__ import annotations

import argparse
import json
import logging
import math
import random
import time
from pathlib import Path
from typing import Any, Dict, List

logger = logging.getLogger(__name__)

SYSTEM = """You are the conversation analyst for a dating coach. Given a transcript \
where [N] is the position and "self" is the coached customer, return the analysis \
as STRICT JSON only: {"segments": [{"start_position", "end_position", \
"engagement_score", "comment"}], "overall": {"engagement_score", "summary", \
"strengths", "improvements", "reflection_questions", "patterns", "probes", \
"goal_scores"}}. Judge only the customer's messages; use the match's replies \
as evidence of reception."""

PROMPT_TEMPLATE = "Analyze this conversation and return the JSON analysis.\n\n{transcript}"


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--data", required=True, help="judge_train.jsonl from gen_judge_dataset")
    parser.add_argument("--out", default="artifacts/judge")
    parser.add_argument("--base-model", default="Qwen/Qwen2.5-1.5B-Instruct")
    parser.add_argument("--epochs", type=float, default=2.0)
    parser.add_argument("--batch-size", type=int, default=4)
    parser.add_argument("--grad-accum", type=int, default=4)
    parser.add_argument("--learning-rate", type=float, default=1e-4)
    parser.add_argument("--lora-r", type=int, default=16)
    parser.add_argument("--lora-alpha", type=int, default=32)
    parser.add_argument("--qlora", action="store_true",
                        help="load the base model in 4-bit NF4 (bitsandbytes) for tight-VRAM cards")
    parser.add_argument("--max-length", type=int, default=2048)
    parser.add_argument("--eval-fraction", type=float, default=0.05)
    parser.add_argument("--seed", type=int, default=42)
    parser.add_argument("--step-throttle", type=float, default=0.0,
                        help="seconds to sleep after each optimizer step — bounds GPU duty "
                             "cycle; slower but leaves headroom and avoids sustained max load")
    parser.add_argument("--cpu-threads", type=int, default=0,
                        help="cap torch CPU threads (0 = library default); bounds host CPU use")
    return parser.parse_args()


def load_pairs(path: str) -> List[Dict[str, Any]]:
    pairs = []
    for line in Path(path).read_text(encoding="utf-8").splitlines():
        if line.strip():
            row = json.loads(line)
            pairs.append({"input": row["input"], "target": row["target"]})
    return pairs


def build_features(pairs, tokenizer, max_length):
    """Tokenize chat-templated (prompt, target) with loss on target tokens only."""
    features = []
    for pair in pairs:
        prompt_text = tokenizer.apply_chat_template(
            [
                {"role": "system", "content": SYSTEM},
                {"role": "user", "content": PROMPT_TEMPLATE.format(transcript=pair["input"])},
            ],
            tokenize=False,
            add_generation_prompt=True,
        )
        target_text = pair["target"] + tokenizer.eos_token
        prompt_ids = tokenizer(prompt_text, add_special_tokens=False)["input_ids"]
        target_ids = tokenizer(target_text, add_special_tokens=False)["input_ids"]
        input_ids = (prompt_ids + target_ids)[:max_length]
        labels = ([-100] * len(prompt_ids) + target_ids)[:max_length]
        features.append({"input_ids": input_ids, "labels": labels})
    return features


def _step_throttle(seconds: float):
    """TrainerCallback that sleeps after each optimizer step to bound GPU
    duty cycle: sustained 100% utilization leaves the card no scheduler slack
    for the desktop and precedes the transient CUDA crashes we've seen; a
    short idle gap per step trades wall time for stability."""
    from transformers import TrainerCallback

    class _Throttle(TrainerCallback):
        def on_step_end(self, args, state, control, **kwargs):
            if seconds > 0:
                time.sleep(seconds)

    return _Throttle()


def collate(batch, pad_id):
    width = max(len(b["input_ids"]) for b in batch)
    input_ids, labels, attention = [], [], []
    for b in batch:
        pad = width - len(b["input_ids"])
        input_ids.append(b["input_ids"] + [pad_id] * pad)
        labels.append(b["labels"] + [-100] * pad)
        attention.append([1] * len(b["input_ids"]) + [0] * pad)
    import torch

    return {
        "input_ids": torch.tensor(input_ids),
        "labels": torch.tensor(labels),
        "attention_mask": torch.tensor(attention),
    }


def main() -> None:
    args = parse_args()
    logging.basicConfig(level=logging.INFO, format="%(levelname)s %(name)s: %(message)s")

    import torch
    from datasets import Dataset
    from peft import LoraConfig, get_peft_model

    if args.cpu_threads > 0:
        torch.set_num_threads(args.cpu_threads)
    from transformers import AutoModelForCausalLM, AutoTokenizer, Trainer, TrainingArguments
    from transformers.trainer_utils import get_last_checkpoint

    random.seed(args.seed)
    pairs = load_pairs(args.data)
    random.shuffle(pairs)
    n_eval = max(1, int(len(pairs) * args.eval_fraction))
    eval_pairs, train_pairs = pairs[:n_eval], pairs[n_eval:]
    logger.info("pairs=%d train=%d eval=%d base=%s", len(pairs), len(train_pairs), n_eval, args.base_model)

    tokenizer = AutoTokenizer.from_pretrained(args.base_model)
    if tokenizer.pad_token is None:
        tokenizer.pad_token = tokenizer.eos_token

    if args.qlora:
        from peft import prepare_model_for_kbit_training
        from transformers import BitsAndBytesConfig

        model = AutoModelForCausalLM.from_pretrained(
            args.base_model,
            torch_dtype=torch.bfloat16 if torch.cuda.is_available() else torch.float32,
            device_map="auto" if torch.cuda.is_available() else None,
            quantization_config=BitsAndBytesConfig(
                load_in_4bit=True,
                bnb_4bit_quant_type="nf4",
                bnb_4bit_compute_dtype=torch.bfloat16 if torch.cuda.is_available() else torch.float32,
                bnb_4bit_use_double_quant=True,
            ),
        )
        model = prepare_model_for_kbit_training(model)
    else:
        model = AutoModelForCausalLM.from_pretrained(
            args.base_model,
            torch_dtype=torch.bfloat16 if torch.cuda.is_available() else torch.float32,
            device_map="auto" if torch.cuda.is_available() else None,
        )
    model = get_peft_model(
        model,
        LoraConfig(
            r=args.lora_r,
            lora_alpha=args.lora_alpha,
            lora_dropout=0.05,
            target_modules=["q_proj", "k_proj", "v_proj", "o_proj", "gate_proj", "up_proj", "down_proj"],
            task_type="CAUSAL_LM",
        ),
    )
    # gradient_checkpointing + frozen base weights need grads to flow into
    # the embedding output or backward dies with "does not require grad".
    model.enable_input_require_grads()
    model.print_trainable_parameters()

    train_ds = Dataset.from_list(build_features(train_pairs, tokenizer, args.max_length))
    eval_ds = Dataset.from_list(build_features(eval_pairs, tokenizer, args.max_length))

    trainer = Trainer(
        model=model,
        args=TrainingArguments(
            output_dir=str(Path(args.out) / "checkpoints"),
            num_train_epochs=args.epochs,
            per_device_train_batch_size=args.batch_size,
            per_device_eval_batch_size=args.batch_size,
            gradient_accumulation_steps=args.grad_accum,
            learning_rate=args.learning_rate,
            lr_scheduler_type="cosine",
            warmup_ratio=0.03,
            logging_steps=25,
            eval_strategy="epoch",
            # Crash resilience: a multi-hour run must not lose everything to a
            # transient CUDA error — keep the newest checkpoint only.
            save_strategy="steps",
            save_steps=100,
            save_total_limit=1,
            bf16=torch.cuda.is_available(),
            gradient_checkpointing=True,
            gradient_checkpointing_kwargs={"use_reentrant": False},
            report_to=[],
            seed=args.seed,
        ),
        train_dataset=train_ds,
        eval_dataset=eval_ds,
        data_collator=lambda batch: collate(batch, tokenizer.pad_token_id),
        callbacks=[_step_throttle(args.step_throttle)],
    )
    last_ckpt = get_last_checkpoint(str(Path(args.out) / "checkpoints"))
    if last_ckpt:
        logger.info("resuming from %s", last_ckpt)
    trainer.train(resume_from_checkpoint=last_ckpt)
    metrics = trainer.evaluate()
    logger.info("eval metrics: %s", {k: round(v, 4) for k, v in metrics.items() if isinstance(v, (int, float))})

    out = Path(args.out)
    out.mkdir(parents=True, exist_ok=True)
    model.save_pretrained(out)
    tokenizer.save_pretrained(out)
    (out / "training_meta.json").write_text(
        json.dumps(
            {
                "base_model": args.base_model,
                "lora_r": args.lora_r,
                "lora_alpha": args.lora_alpha,
                "epochs": args.epochs,
                "pairs": len(pairs),
                "eval_loss": metrics.get("eval_loss"),
                "system_prompt": SYSTEM,
            },
            indent=2,
        )
    )
    logger.info("saved adapter to %s", out)


if __name__ == "__main__":
    main()
