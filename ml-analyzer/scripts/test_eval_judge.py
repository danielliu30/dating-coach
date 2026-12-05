"""Tests for ``scripts.eval_judge`` — completion classification and metrics."""

import json

from scripts.eval_judge import (
    BOUNDARY_MISMATCH,
    CONTRACT_FAIL,
    INVALID_JSON,
    OK,
    classify,
    summarize,
)


def _raw(boundaries, score: float = 0.7, **overall_overrides) -> str:
    overall = {
        "engagement_score": score,
        "summary": "Fine.",
        "strengths": [],
        "improvements": [],
        "reflection_questions": [],
        "patterns": [],
        "probes": [],
        "goal_scores": [],
    }
    overall.update(overall_overrides)
    return json.dumps(
        {
            "segments": [
                {"start_position": s, "end_position": e, "engagement_score": score, "comment": "ok"}
                for s, e in boundaries
            ],
            "overall": overall,
        }
    )


def _record(raw, boundaries=((0, 1), (2, 3)), human=None):
    return {
        "conversation_id": "c1",
        "raw": raw,
        "boundaries": list(boundaries),
        "human": human if human is not None else {b: 0.9 for b in boundaries},
    }


class TestClassify:
    def test_valid_contract_is_ok(self):
        assert classify(_raw([(0, 1), (2, 3)]), [(0, 1), (2, 3)]) == OK

    def test_truncated_output_is_invalid_json(self):
        truncated = '{"segments": [{"start_position": 0, "end_position": 1, "eng'
        assert classify(truncated, [(0, 1), (2, 3)]) == INVALID_JSON

    def test_wrong_boundaries_is_mismatch(self):
        assert classify(_raw([(0, 3)]), [(0, 1), (2, 3)]) == BOUNDARY_MISMATCH

    def test_missing_segment_is_mismatch(self):
        assert classify(_raw([(0, 1)]), [(0, 1), (2, 3)]) == BOUNDARY_MISMATCH

    def test_agency_violation_is_contract_fail(self):
        bad = _raw(
            [(0, 1), (2, 3)],
            improvements=["You could say 'want to grab a drink?' instead."],
        )
        assert classify(bad, [(0, 1), (2, 3)]) == CONTRACT_FAIL


class TestSummarize:
    def test_counts_and_mae(self):
        records = [
            _record(_raw([(0, 1), (2, 3)], score=0.7), human={(0, 1): 0.9, (2, 3): 0.5}),
            _record("garbage"),
        ]
        report = summarize(records)
        assert report["n"] == 2
        assert report["valid"] == 1
        assert report["invalid_json"] == 1
        assert report["boundary_exact"] == 1
        assert report["scored_windows"] == 2
        assert report["mae"] == 0.2

    def test_mae_none_when_no_scores_align(self):
        report = summarize([_record(_raw([(0, 3)]), human={(0, 1): 0.9})])
        assert report["mae"] is None
        assert report["scored_windows"] == 0

    def test_boundary_exact_requires_full_match(self):
        report = summarize([_record(_raw([(0, 1), (2, 5)]))])
        assert report["boundary_exact"] == 0
