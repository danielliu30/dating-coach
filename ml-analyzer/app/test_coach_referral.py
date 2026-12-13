import asyncio

from app.schemas import (
    AnalyzeRequest,
    CoachingState,
    Message,
    ProfileEvidence,
    ProfileObservation,
)
from app.scoring.base import compute_referral, pattern_fingerprint
from app.scoring.heuristic import HeuristicScorer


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


def _evidence(**observations) -> ProfileEvidence:
    core = {"feedback_needed", "self_correction", "engagement", "clarity_of_approach"}
    assert set(observations) <= core
    return ProfileEvidence(coverage="eligible", **observations)


class TestComputeReferral:
    def test_no_triggers_returns_none(self):
        assert compute_referral({}, None) is None
        assert compute_referral({"some pattern": "resolved"}, None) is None

    def test_recurring_pattern_recommends_stalled_trajectory(self):
        referral = compute_referral({"over-invests in replies": "recurring", "other": "resolved"}, None)
        assert referral is not None
        assert referral.recommended is True
        assert referral.reason == "stalled_trajectory"
        assert "over-invests in replies" in referral.summary_for_coach

    def test_ignored_constraint_evidence_takes_priority(self):
        evidence = _evidence(
            feedback_needed=ProfileObservation(
                level="needs_coaching",
                self_positions=[2],
                issue="repeated_ignored_constraint",
            ),
            engagement=ProfileObservation(level="strong", self_positions=[0]),
            clarity_of_approach=ProfileObservation(level="strong", self_positions=[0]),
        )
        referral = compute_referral({"p": "recurring"}, evidence)
        assert referral is not None
        assert referral.reason == "repeated_ignored_constraint"
        assert "3" in referral.summary_for_coach  # cited as 1-based position

    def test_evidence_without_constraint_falls_through_to_trajectory(self):
        evidence = _evidence(
            engagement=ProfileObservation(level="strong", self_positions=[0]),
            clarity_of_approach=ProfileObservation(level="strong", self_positions=[0]),
        )
        assert compute_referral({}, evidence) is None
        referral = compute_referral({"p": "recurring"}, evidence)
        assert referral is not None and referral.reason == "stalled_trajectory"


class TestReferralEndToEnd:
    def test_recurring_open_pattern_produces_referral(self):
        pattern = "You sent 4 messages and not one came back. That's a lot of talking into the void."
        request = _request(
            messages=[_msg(i, "self", f"message {i}") for i in range(3)],
            prior_state=CoachingState(open_patterns=[pattern]),
        )
        result = asyncio.run(HeuristicScorer(segment_size=2).analyze(request))
        assert result.overall.trajectory[pattern] == "recurring"
        # Referral is attached by the route layer (main.py), not the scorer;
        # verify the compute directly on the scorer output.
        referral = compute_referral(result.overall.trajectory, None)
        assert referral is not None and referral.reason == "stalled_trajectory"

    def test_first_assessment_carries_no_referral(self):
        result = asyncio.run(HeuristicScorer().analyze(_request()))
        assert compute_referral(result.overall.trajectory, None) is None

    def test_fingerprint_matching_drives_verdict(self):
        detected = "You wrote about 4x as many words — your side of this was the heavy one."
        trajectory = {detected: "recurring"} if pattern_fingerprint(detected) else {}
        assert trajectory
