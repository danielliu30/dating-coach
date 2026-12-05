import asyncio
import json

import pytest

from app.config import Settings
from app.schemas import AnalyzeRequest, Message
from app.scoring.judge import JudgeScorer


def _settings(model_dir: str, segment_size: int = 2) -> Settings:
    """Build judge-backend settings for the supplied adapter directory."""
    return Settings(
        backend="judge",
        llm_provider="openai",
        llm_api_key="",
        llm_model="unused",
        llm_base_url="https://unused.test/v1",
        llm_timeout=5.0,
        model_dir="unused",
        segment_size=segment_size,
        judge_model_dir=model_dir,
    )


def _request(count: int = 4) -> AnalyzeRequest:
    """Build a conversation with one self and one match message per segment."""
    return AnalyzeRequest(
        conversation_id="judge-test",
        messages=[
            Message(position=i, sender="self" if i % 2 == 0 else "match", body=f"Message {i}")
            for i in range(count)
        ],
    )


class _FakeTokenizer:
    """Provide the apply_chat_template/decode surface JudgeScorer uses."""

    eos_token_id = 0

    def apply_chat_template(self, messages, **_kwargs):
        return "\n".join(m["content"] for m in messages)


def _scorer(tmp_path, monkeypatch: pytest.MonkeyPatch, raw: str, prompts: list[str] | None = None):
    """Build a JudgeScorer whose adapter load and generation are faked."""
    scorer = JudgeScorer(_settings(str(tmp_path)))
    monkeypatch.setattr(scorer, "_load", lambda: None)
    scorer._tokenizer = _FakeTokenizer()
    scorer._model = object()

    def fake_generate(prompt: str, _max_new_tokens: int) -> str:
        if prompts is not None:
            prompts.append(prompt)
        return raw

    monkeypatch.setattr(scorer, "_generate", fake_generate)
    return scorer


def _contract(boundaries, score: float = 0.7) -> str:
    return json.dumps(
        {
            "segments": [
                {
                    "start_position": s,
                    "end_position": e,
                    "engagement_score": score,
                    "comment": f"Messages {s + 1}-{e + 1} drew replies.",
                }
                for s, e in boundaries
            ],
            "overall": {
                "engagement_score": score,
                "summary": "Decent stretch overall.",
                "strengths": [],
                "improvements": [],
                "reflection_questions": [],
                "patterns": [],
                "probes": [],
                "goal_scores": [],
            },
        }
    )


def test_missing_adapter_explains_heuristic_escape(tmp_path) -> None:
    """A missing adapter reports its path and the ML_BACKEND=heuristic escape hatch."""
    scorer = JudgeScorer(_settings(str(tmp_path / "missing")))
    with pytest.raises(RuntimeError, match=r"no adapter at .*ML_BACKEND=heuristic"):
        asyncio.run(scorer.analyze(_request()))


def test_valid_contract_is_parsed_at_given_boundaries(tmp_path, monkeypatch: pytest.MonkeyPatch) -> None:
    """The judge's JSON is validated through the shared contract parser."""
    prompts: list[str] = []
    scorer = _scorer(tmp_path, monkeypatch, _contract([(0, 1), (2, 3)]), prompts)
    result = asyncio.run(scorer.analyze(_request()))
    assert result.model_version == f"judge-{tmp_path.name}+agency-v3+transcript-v2"
    assert [(s.start_position, s.end_position, s.engagement_score) for s in result.segments] == [
        (0, 1, 0.7),
        (2, 3, 0.7),
    ]
    assert result.overall.engagement_score == 0.7
    assert result.overall.summary == "Decent stretch overall."


def test_prompt_carries_boundary_directive_and_transcript(tmp_path, monkeypatch: pytest.MonkeyPatch) -> None:
    """The generation prompt reproduces the training-time layout."""
    prompts: list[str] = []
    scorer = _scorer(tmp_path, monkeypatch, _contract([(0, 1), (2, 3)]), prompts)
    asyncio.run(scorer.analyze(_request()))
    assert len(prompts) == 1
    assert "You are the conversation analyst" in prompts[0]
    assert "Use exactly these segment boundaries (start-end message positions): [0-1], [2-3]" in prompts[0]
    assert "[0] self: Message 0" in prompts[0]
    assert "[3] match: Message 3" in prompts[0]


def test_invalid_json_falls_back_to_heuristic(tmp_path, monkeypatch: pytest.MonkeyPatch) -> None:
    """Unparseable output degrades to the heuristic scorer, tagged as a fallback."""
    scorer = _scorer(tmp_path, monkeypatch, "not json")
    result = asyncio.run(scorer.analyze(_request()))
    assert "+fallback:heuristic-" in result.model_version
    assert len(result.segments) == 2


def test_contiguous_repartition_is_accepted(tmp_path, monkeypatch: pytest.MonkeyPatch) -> None:
    """A repartition that still tiles the whole span is complete analysis, not a failure."""
    scorer = _scorer(tmp_path, monkeypatch, _contract([(0, 3)]))
    result = asyncio.run(scorer.analyze(_request()))
    assert "+fallback:" not in result.model_version
    assert [(s.start_position, s.end_position) for s in result.segments] == [(0, 3)]


def test_gapped_segments_fall_back_to_heuristic(tmp_path, monkeypatch: pytest.MonkeyPatch) -> None:
    """Coverage with a hole in it is a failed completion, same as the strict path."""
    scorer = _scorer(tmp_path, monkeypatch, _contract([(0, 1), (3, 3)]))
    result = asyncio.run(scorer.analyze(_request()))
    assert "+fallback:heuristic-" in result.model_version


def test_missing_segment_falls_back_to_heuristic(tmp_path, monkeypatch: pytest.MonkeyPatch) -> None:
    """Partial coverage is a failed completion, same as the LLM path."""
    scorer = _scorer(tmp_path, monkeypatch, _contract([(0, 1)]))
    result = asyncio.run(scorer.analyze(_request()))
    assert "+fallback:heuristic-" in result.model_version
