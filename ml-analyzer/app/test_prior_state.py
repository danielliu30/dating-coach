import asyncio

import pytest
from pydantic import ValidationError

from app.schemas import AnalyzeRequest, CoachingState, GoalScore, Message
from app.scoring.base import apply_goal_trends, compute_trajectory, pattern_fingerprint
from app.scoring.heuristic import HeuristicScorer
from app.scoring.llm import prior_state_spec


def _msg(position: int, sender: str, body: str) -> Message:
    return Message(position=position, sender=sender, body=body)


def _request(**overrides) -> AnalyzeRequest:
    values = dict(
        conversation_id="c1",
        messages=[
            _msg(0, "self", "hey, how was your weekend?"),
            _msg(1, "match", "good, yours?"),
            _msg(2, "self", "great! what did you get up to?"),
            _msg(3, "match", "hike"),
        ],
    )
    values.update(overrides)
    return AnalyzeRequest(**values)


class TestCoachingStateSchema:
    def test_absent_by_default(self):
        assert _request().prior_state is None

    def test_bounds_open_patterns(self):
        with pytest.raises(ValidationError):
            CoachingState(open_patterns=["p"] * 21)
        state = CoachingState(open_patterns=["x" * 600])
        assert len(state.open_patterns[0]) == 500

    def test_focus_areas_validate_pillars(self):
        assert CoachingState(focus_areas=["AGENCY", "agency"]).focus_areas == ["agency"]
        with pytest.raises(ValidationError):
            CoachingState(focus_areas=["bogus"])


class TestFingerprint:
    def test_numbers_do_not_change_identity(self):
        a = pattern_fingerprint("You wrote about 2x as many words as they did.")
        b = pattern_fingerprint("You wrote about 9x as many words as they did.")
        assert a == b

    def test_distinct_behaviours_differ(self):
        assert pattern_fingerprint("You wrote about 2x as many words.") != pattern_fingerprint(
            "None of your messages came back.")


class TestTrajectory:
    def test_recurring_and_resolved(self):
        prior = ["You wrote about 2x as many words as they did.", "You sent 3 messages and none came back."]
        detected = ["You wrote about 5x as many words as they did."]
        trajectory = compute_trajectory(prior, detected)
        assert trajectory[prior[0]] == "recurring"
        assert trajectory[prior[1]] == "resolved"

    def test_empty_inputs(self):
        assert compute_trajectory([], ["x"]) == {}
        assert compute_trajectory(["x"], []) == {"x": "resolved"}


class TestPriorStateSpec:
    def test_empty_without_state(self):
        assert prior_state_spec(None) == ""
        assert prior_state_spec(CoachingState()) == ""

    def test_lists_patterns_as_context(self):
        spec = prior_state_spec(CoachingState(open_patterns=["You wrote twice as much."]))
        assert "Prior coaching state" in spec
        assert "already flagged" in spec
        assert "You wrote twice as much." in spec


class TestHeuristicTrajectory:
    def test_trajectory_marks_recurrence(self):
        # One-sided transcript: the "none came back" pattern should detect.
        request = _request(
            messages=[_msg(i, "self", f"message {i}") for i in range(3)],
            prior_state=CoachingState(open_patterns=[
                "You sent 4 messages in this conversation and none came back."]),
        )
        response = asyncio.run(HeuristicScorer(segment_size=2).analyze(request))
        assert response.overall.trajectory == {
            "You sent 4 messages in this conversation and none came back.": "recurring"}

    def test_no_state_no_trajectory(self):
        request = _request(messages=[_msg(i, "self", f"message {i}") for i in range(3)])
        response = asyncio.run(HeuristicScorer(segment_size=2).analyze(request))
        assert response.overall.trajectory == {}


class TestPriorGoalScores:
    def test_validates_and_normalizes_pillar_keys(self):
        state = CoachingState(prior_goal_scores={"AGENCY": 0.9, "bogus": 0.5, "support": 1.4})
        assert state.prior_goal_scores == {"agency": 0.9, "support": 1.0}

    def test_absent_by_default(self):
        assert CoachingState().prior_goal_scores == {}


class TestApplyGoalTrends:
    def _scores(self):
        return [
            GoalScore(goal="agency", score=0.8),
            GoalScore(goal="feedback", score=0.5),
            GoalScore(goal="support", score=0.2),
        ]

    def test_annotates_movement(self):
        scores = self._scores()
        apply_goal_trends(scores, {"agency": 0.6, "feedback": 0.52, "support": 0.4})
        assert scores[0].prior_score == 0.6 and scores[0].trend == "improving"
        assert scores[1].prior_score == 0.52 and scores[1].trend == "stable"
        assert scores[2].prior_score == 0.4 and scores[2].trend == "declining"

    def test_missing_prior_leaves_fields_unset(self):
        scores = self._scores()
        apply_goal_trends(scores, {"agency": 0.6})
        assert scores[1].prior_score is None and scores[1].trend is None
        apply_goal_trends(scores, {})
        assert scores[0].trend == "improving"  # unchanged by empty prior map
