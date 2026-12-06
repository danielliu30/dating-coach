"""Scoring backends and the registry that selects one from configuration."""

from __future__ import annotations

import logging

from ..config import Settings
from .base import Scorer
from .heuristic import HeuristicScorer
from .hybrid import HybridJudgeScorer
from .image import HeuristicImageScorer, ImageScorer, LLMImageScorer, build_image_scorer
from .judge import JudgeScorer
from .llm import LLMScorer
from .reviews import HeuristicReviewSummarizer, LLMReviewSummarizer, ReviewSummarizer, build_review_summarizer
from .trained import TrainedScorer
from .transcribe import ChatTranscriber, HeuristicChatTranscriber, LLMChatTranscriber, build_transcriber

logger = logging.getLogger(__name__)

__all__ = [
    "Scorer",
    "HeuristicScorer",
    "LLMScorer",
    "JudgeScorer",
    "HybridJudgeScorer",
    "TrainedScorer",
    "build_scorer",
    "ImageScorer",
    "HeuristicImageScorer",
    "LLMImageScorer",
    "build_image_scorer",
    "ReviewSummarizer",
    "HeuristicReviewSummarizer",
    "LLMReviewSummarizer",
    "build_review_summarizer",
    "ChatTranscriber",
    "HeuristicChatTranscriber",
    "LLMChatTranscriber",
    "build_transcriber",
]


def build_scorer(settings: Settings) -> Scorer:
    if settings.backend == "trained":
        return TrainedScorer(settings)
    if settings.backend == "judge":
        return JudgeScorer(settings)
    if settings.backend == "judge+head":
        return HybridJudgeScorer(settings)
    if settings.backend == "heuristic":
        return HeuristicScorer(settings.segment_size)
    if not settings.llm_configured:
        logger.warning("ML_BACKEND=llm but LLM_API_KEY is unset; using the heuristic scorer")
        return HeuristicScorer(settings.segment_size)
    return LLMScorer(settings)
