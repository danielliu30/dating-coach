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
        a = pattern_fingerprint("You wrote about 2x as many words as they did — your side of this was the heavy one.")
        b = pattern_fingerprint("You wrote about 9x as many words as they did — your side of this was the heavy one.")
        assert a == b

    def test_distinct_behaviours_differ(self):
        assert pattern_fingerprint("You wrote about 2x as many words — your side of this was the heavy one.") != pattern_fingerprint(
            "None of your messages came back at all.")


class TestTrajectory:
    def test_recurring_and_resolved(self):
        prior = ["You wrote about 2x as many words as they did — your side of this was the heavy one.", "You sent 3 messages and none came back."]
        detected = ["You wrote about 5x as many words as they did — your side of this was the heavy one."]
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
                "You sent 4 messages and not one came back. That's a lot of talking into the void."]),
        )
        response = asyncio.run(HeuristicScorer(segment_size=2).analyze(request))
        assert response.overall.trajectory == {
            "You sent 4 messages and not one came back. That's a lot of talking into the void.": "recurring"}

    def test_no_state_no_trajectory(self):
        request = _request(messages=[_msg(i, "self", f"message {i}") for i in range(3)])
        response = asyncio.run(HeuristicScorer(segment_size=2).analyze(request))
        assert response.overall.trajectory == {}


from app.coaching.reps import rep_for_pattern
from app.schemas import Rep
from app.scoring.base import update_reps


class TestRepCatalogue:
    def test_fragment_matches_fingerprint(self):
        fp = pattern_fingerprint("You sent 4 messages and not one came back. That's a lot of talking into the void.")
        assert "one message" in rep_for_pattern(fp)

    def test_uncovered_pattern_gets_none(self):
        assert rep_for_pattern(pattern_fingerprint("An exotic pattern nobody catalogued.")) is None


class TestUpdateReps:
    PATTERN = "You sent 4 messages and not one came back. That's a lot of talking into the void."

    def test_open_rep_lapses_on_recurrence(self):
        open_rep = Rep(pattern="You sent 2 messages and not one came back. That's a lot of talking into the void.",
                       constraint="one per send", status="in_progress")
        reps = update_reps([open_rep], [self.PATTERN])
        assert reps[0].status == "lapsed"
        # the detected pattern matched the open rep, so nothing new is assigned
        assert len(reps) == 1

    def test_open_rep_met_when_pattern_resolves(self):
        open_rep = Rep(pattern="You sent 2 messages and not one came back. That's a lot of talking into the void.",
                       constraint="one per send", status="in_progress")
        reps = update_reps([open_rep], ["You asked her about the hike."])
        assert reps[0].status == "met"

    def test_covered_detected_pattern_assigns(self):
        reps = update_reps([], [self.PATTERN])
        assert len(reps) == 1
        assert reps[0].status == "assigned"
        assert reps[0].constraint
        assert reps[0].pattern == self.PATTERN

    def test_uncovered_detected_pattern_assigns_nothing(self):
        assert update_reps([], ["You asked her about the hike."]) == []


class TestHeuristicReps:
    def test_end_to_end_assign_then_lapse(self):
        # one-sided transcript detects "none came back" -> rep assigned
        first = _request(messages=[_msg(i, "self", f"message {i}") for i in range(3)])
        resp1 = asyncio.run(HeuristicScorer(segment_size=2).analyze(first))
        assert len(resp1.overall.reps) == 1
        assigned = resp1.overall.reps[0]
        assert assigned.status == "assigned"

        # next analysis carries it open; same behaviour -> lapsed
        second = _request(
            messages=[_msg(i, "self", f"message {i}") for i in range(3)],
            prior_state=CoachingState(open_reps=[assigned]),
        )
        resp2 = asyncio.run(HeuristicScorer(segment_size=2).analyze(second))
        assert resp2.overall.reps[0].status == "lapsed"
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
