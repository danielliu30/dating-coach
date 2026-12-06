"""Generative judge scorer: a local LoRA adapter that authors the contract.

``scripts/train_judge.py`` fine-tunes a small instruct model to emit the same
JSON ``LLMScorer`` validates — this scorer serves the resulting adapter
directly. It computes ``chunk()`` boundaries itself, hands them to the model
exactly like the serving prompt did during training, and validates the output
through the shared ``parse_contract``: missing or non-contiguous coverage, bad
JSON, or agency-violating prose all degrade to the heuristic scorer, the same
as the remote LLM path. A contiguous repartition of the same span is accepted
(the analysis remains complete); the eval tooling still scores boundary
discipline strictly. Set ``ML_BACKEND=judge`` and
``ML_JUDGE_MODEL_DIR=<adapter dir>``.
"""

from __future__ import annotations

import asyncio
import logging
from pathlib import Path
from typing import Any, List

from ..coaching import AGENCY_VERSION
from ..config import Settings
from ..schemas import AnalyzeRequest, AnalyzeResponse
from .base import Scorer, TRANSCRIPT_VERSION, chunk, transcript
from .heuristic import HeuristicScorer
from .llm import citation_sources, output_token_budget, parse_contract

logger = logging.getLogger(__name__)

# Kept in sync with scripts/train_judge.py — the adapter only learned to answer
# this exact instruction/prompt pair.
JUDGE_SYSTEM = """You are the conversation analyst for a dating coach. Given a transcript \
where [N] is the position and "self" is the coached customer, return the analysis \
as STRICT JSON only: {"segments": [{"start_position", "end_position", \
"engagement_score", "comment"}], "overall": {"engagement_score", "summary", \
"strengths", "improvements", "reflection_questions", "patterns", "probes", \
"goal_scores"}}. Judge only the customer's messages; use the match's replies \
as evidence of reception."""

JUDGE_PROMPT_TEMPLATE = "Analyze this conversation and return the JSON analysis.\n\n{transcript}"


def judge_transcript(request: AnalyzeRequest, boundaries: List[tuple[int, int]]) -> str:
    """Prompt body: the boundary directive plus the ``[meta]`` transcript.

    Mirrors ``scripts.gen_judge_dataset.judge_input`` — the adapter was trained
    on this exact layout, so serving must reproduce it byte-for-byte.
    """
    segment_spec = ", ".join(f"[{start}-{end}]" for start, end in boundaries)
    return (
        f"Use exactly these segment boundaries (start-end message positions): {segment_spec}\n\n"
        f"{transcript(request.messages, meta=True)}"
    )


class JudgeScorer(Scorer):
    """Serves a locally fine-tuned LoRA judge; heuristic fallback on failure."""

    def __init__(self, settings: Settings) -> None:
        self.settings = settings
        model_dir = getattr(settings, "judge_model_dir", "") or settings.model_dir
        self.model_dir = Path(model_dir)
        self.version = f"judge-{self.model_dir.name}+{AGENCY_VERSION}+{TRANSCRIPT_VERSION}"
        self._fallback = HeuristicScorer(settings.segment_size)
        self._model: Any | None = None
        self._tokenizer: Any | None = None

    def _load(self) -> None:
        if self._model is not None:
            return
        if not self.model_dir.exists():
            raise RuntimeError(
                f"ML_BACKEND=judge but no adapter at {self.model_dir}. "
                "Run scripts/train_judge.py (see ml-analyzer/README.md) or set ML_BACKEND=heuristic."
            )
        # Imported here so heuristic deployments stay torch-free.
        try:
            import torch  # noqa: PLC0415
            from peft import AutoPeftModelForCausalLM  # noqa: PLC0415
            from transformers import AutoTokenizer  # noqa: PLC0415
        except ImportError as exc:  # pragma: no cover - depends on the image build
            raise RuntimeError(
                "ML_BACKEND=judge needs the training dependencies: install "
                "requirements-train.txt (docker build --build-arg INSTALL_TRAINING_DEPS=1)."
            ) from exc

        self._tokenizer = AutoTokenizer.from_pretrained(str(self.model_dir))
        # bf16 on GPU: the default fp32 doubles the base model's footprint,
        # which pushed a 3B judge past VRAM into an offload crash.
        dtype = torch.bfloat16 if torch.cuda.is_available() else torch.float32
        self._model = AutoPeftModelForCausalLM.from_pretrained(
            str(self.model_dir), device_map="auto", torch_dtype=dtype
        )
        self._model.eval()

    def _prompt(self, request: AnalyzeRequest, boundaries: List[tuple[int, int]]) -> str:
        assert self._tokenizer is not None
        user = JUDGE_PROMPT_TEMPLATE.format(transcript=judge_transcript(request, boundaries))
        return self._tokenizer.apply_chat_template(
            [{"role": "system", "content": JUDGE_SYSTEM}, {"role": "user", "content": user}],
            tokenize=False,
            add_generation_prompt=True,
        )

    def _generate(self, prompt: str, max_new_tokens: int) -> str:
        import torch  # noqa: PLC0415  (installed alongside transformers)

        assert self._tokenizer is not None and self._model is not None
        inputs = self._tokenizer(prompt, return_tensors="pt").to(self._model.device)
        with torch.no_grad():
            out = self._model.generate(
                **inputs,
                max_new_tokens=max_new_tokens,
                do_sample=False,
                pad_token_id=self._tokenizer.eos_token_id,
            )
        return self._tokenizer.decode(out[0][inputs["input_ids"].shape[1] :], skip_special_tokens=True)

    async def analyze(self, request: AnalyzeRequest) -> AnalyzeResponse:
        boundaries = [(start, end) for start, end, _ in chunk(request.messages, self.settings.segment_size)]
        self._load()  # missing adapter is a misconfiguration: loud, like TrainedScorer
        try:
            prompt = self._prompt(request, boundaries)
            budget = output_token_budget(
                len(boundaries), request.focus_areas, self.settings.llm_max_output_tokens
            )
            raw = await asyncio.to_thread(self._generate, prompt, budget)
            return parse_contract(
                raw,
                boundaries,
                model_version=self.version,
                sources=citation_sources(request.messages),
                match_name=request.match_name,
                focus_areas=request.focus_areas,
                prior_state=request.prior_state,
                require_exact_boundaries=False,
            )
        except Exception:  # noqa: BLE001 - degrade instead of failing the job
            logger.exception("judge scoring failed, falling back to heuristic scorer")
            response = await self._fallback.analyze(request)
            response.model_version = f"{self.version}+fallback:{self._fallback.version}"
            return response
