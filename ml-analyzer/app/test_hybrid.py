import asyncio
import json

import pytest

from app.config import Settings
from app.schemas import AnalyzeRequest, Message
from app.scoring import HybridJudgeScorer, build_scorer
from app.scoring.hybrid import HybridJudgeScorer as Hybrid
from app.scoring.judge import JudgeScorer


def _settings(segment_size: int = 2) -> Settings:
    return Settings(
        backend="judge+head",
        llm_provider="openai",
        llm_api_key="",
        llm_model="unused",
        llm_base_url="https://unused.test/v1",
        llm_timeout=5.0,
        model_dir="head-ckpt",
        segment_size=segment_size,
        judge_model_dir="judge-ckpt",
    )


def _request(count: int = 4) -> AnalyzeRequest:
    return AnalyzeRequest(
        conversation_id="hybrid-test",
        messages=[
            Message(position=i, sender="self" if i % 2 == 0 else "match", body=f"Message {i}")
            for i in range(count)
        ],
    )


def _judge_raw(boundaries, score: float = 0.9) -> str:
    return json.dumps(
        {
            "segments": [
                {"start_position": s, "end_position": e, "engagement_score": score, "comment": "ok"}
                for s, e in boundaries
            ],
            "overall": {
                "engagement_score": score,
                "summary": "judge summary",
                "strengths": [],
                "improvements": [],
                "reflection_questions": [],
                "patterns": [],
                "probes": [],
                "goal_scores": [],
            },
        }
    )


def _scorer(monkeypatch: pytest.MonkeyPatch, raw: str, head_scores: list[float]) -> Hybrid:
    scorer = Hybrid(_settings())
    monkeypatch.setattr(scorer.judge, "_load", lambda: None)
    scorer.judge._tokenizer = type(
        "T", (), {"apply_chat_template": lambda self, m, **k: "prompt", "eos_token_id": 0}
    )()
    scorer.judge._model = object()
    monkeypatch.setattr(scorer.judge, "_generate", lambda *a, **k: raw)
    monkeypatch.setattr(scorer.head, "_load", lambda: None)
    monkeypatch.setattr(scorer.head, "_predict", lambda texts: head_scores[: len(texts)])
    return scorer


class TestHybridScorer:
    def test_judge_words_head_numbers(self, monkeypatch: pytest.MonkeyPatch) -> None:
        """Segments/overall keep judge text but carry head scores."""
        scorer = _scorer(monkeypatch, _judge_raw([(0, 1), (2, 3)], score=0.9), [0.2, 0.4])
        result = asyncio.run(scorer.analyze(_request()))
        assert [s.engagement_score for s in result.segments] == [0.2, 0.4]
        assert result.overall.engagement_score == pytest.approx(0.3)
        assert result.overall.summary == "judge summary"
        assert result.model_version.startswith("hybrid-judge-ckpt+head-head-ckpt+judge-")

    def test_fallback_response_still_gets_head_scores(self, monkeypatch: pytest.MonkeyPatch) -> None:
        """When the judge output is unusable, head scores ride on the heuristic fallback."""
        scorer = _scorer(monkeypatch, "not json", [0.3, 0.7])
        result = asyncio.run(scorer.analyze(_request()))
        assert "+fallback:heuristic-" in result.model_version
        assert [s.engagement_score for s in result.segments] == [0.3, 0.7]
        assert result.overall.engagement_score == 0.5

    def test_match_only_window_stays_neutral(self, monkeypatch: pytest.MonkeyPatch) -> None:
        """A window with no self messages scores 0.5 and is excluded from the overall."""
        scorer = _scorer(monkeypatch, _judge_raw([(0, 1), (2, 3)]), [0.8])
        request = AnalyzeRequest(
            conversation_id="hybrid-test",
            messages=[
                Message(position=0, sender="self", body="one"),
                Message(position=1, sender="self", body="two"),
                Message(position=2, sender="match", body="three"),
                Message(position=3, sender="match", body="four"),
            ],
        )
        result = asyncio.run(scorer.analyze(request))
        assert [s.engagement_score for s in result.segments] == [0.8, 0.5]
        assert result.overall.engagement_score == 0.8


def test_build_scorer_selects_hybrid() -> None:
    assert isinstance(build_scorer(_settings()), HybridJudgeScorer)
