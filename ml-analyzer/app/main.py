"""FastAPI entrypoint for the conversation analyzer."""

from __future__ import annotations

import logging

from fastapi import FastAPI, HTTPException

from .coaching.probe_gen import before_you_send
from .config import get_settings
from .embedding import embed_texts
from .schemas import (
    AnalyzeRequest,
    AnalyzeResponse,
    ChatTranscribeRequest,
    ChatTranscribeResponse,
    EmbedRequest,
    EmbedResponse,
    ImageAnalyzeRequest,
    ImageAnalyzeResponse,
    ProbeRequest,
    ProbeResponse,
    ReviewSummaryRequest,
    ReviewSummaryResponse,
)
from .scoring import build_image_scorer, build_review_summarizer, build_scorer, build_transcriber
from .scoring.base import apply_goal_trends, compute_referral
from .scoring.heuristic import HeuristicScorer
from .scoring.profile_evidence import extract_profile_evidence

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s %(message)s")
logger = logging.getLogger(__name__)

settings = get_settings()
scorer = build_scorer(settings)
image_scorer = build_image_scorer(settings)
review_summarizer = build_review_summarizer(settings)
transcriber = build_transcriber(settings)

app = FastAPI(
    title="dating-coach ml-analyzer",
    version="1.0.0",
    summary="Reviews the customer's dating-app messages and profile photos.",
)


@app.get("/healthz")
async def healthz() -> dict[str, str]:
    return {
        "status": "ok",
        "configured_backend": settings.backend,
        "active_backend": type(scorer).__name__,
        "model_version": scorer.version,
        "active_image_backend": type(image_scorer).__name__,
        "image_model_version": image_scorer.version,
        "review_model_version": review_summarizer.version,
        "active_transcribe_backend": type(transcriber).__name__,
        "transcribe_model_version": transcriber.version,
        "embeddings_configured": str(settings.embeddings_configured).lower(),
        "embedding_model": settings.embedding_model,
    }


@app.post("/analyze", response_model=AnalyzeResponse, response_model_exclude_none=True)
async def analyze(request: AnalyzeRequest) -> AnalyzeResponse:
    """Score a conversation: per-segment engagement plus overall feedback."""
    active = (
        HeuristicScorer(settings.segment_size)
        if request.force_backend == "heuristic"
        else scorer
    )
    result = await active.analyze(request)
    if settings.profile_evidence_enabled:
        try:
            result.overall.profile_evidence = extract_profile_evidence(request.messages)
        except Exception:  # noqa: BLE001 - optional evidence must never block feedback
            logger.warning("profile evidence unavailable")
    if request.prior_state and request.prior_state.prior_goal_scores:
        try:
            apply_goal_trends(
                result.overall.goal_scores, request.prior_state.prior_goal_scores
            )
        except Exception:  # noqa: BLE001 - a failed annotation must never block feedback
            logger.warning("goal trend annotation unavailable")
    try:
        result.overall.coach_referral = compute_referral(
            result.overall.trajectory, result.overall.profile_evidence
        )
    except Exception:  # noqa: BLE001 - a failed referral must never block feedback
        logger.warning("coach referral unavailable")
    return result


@app.post("/coach/probe", response_model=ProbeResponse, response_model_exclude_none=True)
async def coach_probe(request: ProbeRequest) -> ProbeResponse:
    """Open questions to sit with before a draft goes out - never a rewrite.

    Heuristic-only by design: the draft and thread are observable features,
    not model input, so nothing here reaches a prompt. If a model path is
    ever added, draft/thread must go through ``untrusted()`` (#447).
    """
    return ProbeResponse(model_version=scorer.version, probes=before_you_send(request))


@app.post("/embed", response_model=EmbedResponse)
async def embed(request: EmbedRequest) -> EmbedResponse:
    """Embed texts for the backend's RAG retrieval; 503 when no embedding provider is configured."""
    if not settings.embeddings_configured:
        raise HTTPException(status_code=503, detail="embeddings not configured")
    vectors = await embed_texts(settings, request.inputs)
    return EmbedResponse(
        model=settings.embedding_model,
        dims=len(vectors[0]) if vectors else 0,
        embeddings=vectors,
    )


@app.post("/analyze/images", response_model=ImageAnalyzeResponse)
async def analyze_images(request: ImageAnalyzeRequest) -> ImageAnalyzeResponse:
    """Assess profile photos: per-image clarity and whether the customer is the focal point, plus overall hints."""
    return await image_scorer.analyze(request)


@app.post("/transcribe/chat", response_model=ChatTranscribeResponse)
async def transcribe_chat(request: ChatTranscribeRequest) -> ChatTranscribeResponse:
    """Read dating-app chat screenshots back into transcript messages for the customer to review before analysis."""
    return await transcriber.transcribe(request)


@app.post("/summarize/reviews", response_model=ReviewSummaryResponse)
async def summarize_reviews(request: ReviewSummaryRequest) -> ReviewSummaryResponse:
    """Condense a coach's client reviews into a recommendation line and named strengths (no star ratings)."""
    return await review_summarizer.summarize(request)
