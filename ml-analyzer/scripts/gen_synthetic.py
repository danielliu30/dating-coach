"""Generate synthetic weak-labeled conversations for training volume.

    python -m scripts.gen_synthetic --count 100 --out data/synthetic.jsonl \
        --personas data/personas.jsonl --seed 42

Uses the same LLM provider settings as the scorer (``LLM_PROVIDER``,
``LLM_BASE_URL``, ``LLM_API_KEY``, ``LLM_MODEL``); without ``LLM_API_KEY``
the script exits before spending anything. Existing ``conversation_id``s
already in ``--out`` are skipped so reruns extend the file.

Each row carries ``source = "synthetic"``, ``consented = true``, and the
weak labels ``outcome`` / ``reply_received`` — see ``training/data_schema.md``.
Output under ``ml-analyzer/data/`` is gitignored; the committed eval sets
stay human-authored.
"""

from __future__ import annotations

import argparse
import asyncio
import json
import logging
import sys
from pathlib import Path
from typing import Dict, Optional

import httpx

from app.config import get_settings
from training.gen import SYSTEM_PROMPT, build_prompt, conversation_row, load_personas, plan_generation

logger = logging.getLogger(__name__)

MAX_RETRIES = 2


def _openai_completion(client: httpx.AsyncClient, settings: Settings):
    url = f"{settings.llm_base_url.rstrip('/')}/chat/completions"
    headers = {"Authorization": f"Bearer {settings.llm_api_key}"}

    async def complete(system: str, prompt: str) -> str:
        resp = await client.post(
            url,
            headers=headers,
            json={
                "model": settings.llm_model,
                "max_tokens": 4096,
                "messages": [
                    {"role": "system", "content": system},
                    {"role": "user", "content": prompt},
                ],
            },
        )
        resp.raise_for_status()
        data = resp.json()
        return str(data["choices"][0]["message"]["content"] or "").strip()

    return complete


def _anthropic_completion(client: httpx.AsyncClient, settings: Settings):
    url = f"{settings.llm_base_url.rstrip('/')}/v1/messages"
    headers = {"x-api-key": settings.llm_api_key or "", "anthropic-version": "2023-06-01"}

    async def complete(system: str, prompt: str) -> str:
        resp = await client.post(
            url,
            headers=headers,
            json={
                "model": settings.llm_model,
                "max_tokens": 4096,
                "system": system,
                "messages": [{"role": "user", "content": prompt}],
            },
        )
        resp.raise_for_status()
        data = resp.json()
        return "".join(block.get("text", "") for block in data.get("content") or []).strip()

    return complete


def build_completion(client: httpx.AsyncClient, settings: Settings):
    """Pick the provider completion callable; OpenAI-compatible by default."""
    if settings.llm_provider == "anthropic":
        return _anthropic_completion(client, settings)
    return _openai_completion(client, settings)


def _existing_ids(out_path: Path) -> set:
    """conversation_ids already generated, so a rerun extends rather than duplicates."""
    ids = set()
    if out_path.exists():
        for line in out_path.read_text(encoding="utf-8").splitlines():
            if line.strip():
                try:
                    ids.add(json.loads(line)["conversation_id"])
                except (json.JSONDecodeError, KeyError):
                    continue
    return ids


async def _generate_one(spec, complete, semaphore: asyncio.Semaphore) -> Optional[Dict]:
    """One conversation row; retries malformed responses, None on repeated failure."""
    prompt = build_prompt(spec)
    async with semaphore:
        last_error: Optional[Exception] = None
        for attempt in range(1 + MAX_RETRIES):
            try:
                text = await complete(SYSTEM_PROMPT, prompt)
                return conversation_row(spec, text)
            except Exception as exc:  # httpx errors, JSON errors, validation errors
                last_error = exc
                if attempt < MAX_RETRIES:
                    await asyncio.sleep(2**attempt)
        logger.warning("skipping %s after %d attempts: %s", spec.conversation_id, 1 + MAX_RETRIES, last_error)
        return None


async def generate_all(specs, complete, concurrency: int) -> list:
    semaphore = asyncio.Semaphore(concurrency)
    results = await asyncio.gather(*(_generate_one(spec, complete, semaphore) for spec in specs))
    return [row for row in results if row is not None]


def _parse_mix(raw: Optional[str]) -> Optional[Dict[str, float]]:
    """``--mix`` as ``ghosted=0.3,kept_talking=0.5,...``; None keeps the default."""
    if not raw:
        return None
    mix = {}
    for part in raw.split(","):
        key, _, value = part.partition("=")
        mix[key.strip()] = float(value)
    return mix


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--count", type=int, required=True, help="conversations to generate")
    parser.add_argument("--out", type=Path, default=Path("data/synthetic.jsonl"))
    parser.add_argument("--personas", type=Path, default=Path("data/personas.jsonl"))
    parser.add_argument("--seed", type=int, default=0, help="spec RNG seed; ids are sequential regardless")
    parser.add_argument("--concurrency", type=int, default=4, help="parallel LLM calls")
    parser.add_argument(
        "--mix",
        type=str,
        default=None,
        help="outcome weights, e.g. ghosted=0.3,kept_talking=0.5,number_exchanged=0.1,date_set=0.1",
    )
    parser.add_argument(
        "--engine",
        choices=("llm", "scripted"),
        default="llm",
        help="llm: LLM-written transcripts (needs LLM_API_KEY); scripted: code-composed transcripts, fully local",
    )
    parser.add_argument(
        "--id-prefix",
        type=str,
        default="syn",
        help="conversation/user id prefix, e.g. llm to keep corpora distinct when files are merged",
    )
    args = parser.parse_args(argv)

    logging.basicConfig(level=logging.INFO, format="%(levelname)s %(name)s: %(message)s")

    settings = get_settings()
    if args.engine == "llm" and not settings.llm_configured:
        logger.error("LLM_API_KEY is not set; generation needs a live provider (or use --engine scripted)")
        return 2

    personas = load_personas(iter(args.personas.read_text(encoding="utf-8").splitlines()))
    if not personas:
        logger.error("no personas found in %s", args.personas)
        return 2
    logger.info("loaded %d personas from %s", len(personas), args.personas)

    try:
        specs = plan_generation(
            personas, args.count, seed=args.seed,
            outcome_weights=_parse_mix(args.mix), id_prefix=args.id_prefix,
        )
    except ValueError as exc:
        logger.error("invalid --mix: %s", exc)
        return 2

    done = _existing_ids(args.out)
    pending = [spec for spec in specs if spec.conversation_id not in done]
    if done:
        logger.info("%d of %d conversations already in %s; generating %d", len(done), len(specs), args.out, len(pending))
    if not pending:
        logger.info("nothing to generate")
        return 0

    if args.engine == "scripted":
        from training.scripted import conversation_row as scripted_row

        rows = [scripted_row(spec) for spec in pending]
    else:

        async def run() -> list:
            async with httpx.AsyncClient(timeout=settings.llm_timeout) as client:
                complete = build_completion(client, settings)
                return await generate_all(pending, complete, args.concurrency)

        rows = asyncio.run(run())
    failed = len(pending) - len(rows)
    args.out.parent.mkdir(parents=True, exist_ok=True)
    with args.out.open("a", encoding="utf-8") as handle:
        for row in rows:
            handle.write(json.dumps(row) + "\n")
    logger.info("wrote %d conversations to %s (%d failed)", len(rows), args.out, failed)
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
