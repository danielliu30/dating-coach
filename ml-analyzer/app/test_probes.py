import asyncio

import pytest
from pydantic import ValidationError

from app.schemas import AnalyzeRequest, Message, Probe
from app.scoring.heuristic import HeuristicScorer
from app.scoring.llm import PROBE_LIMIT, _probes


def _msg(position: int, sender: str, body: str) -> Message:
    return Message(position=position, sender=sender, body=body)


class TestProbeSchema:
    def test_anchor_positions_must_be_ordered_distinct_nonnegative(self):
        Probe(kind="want-check", text="Did this head where you hoped?", anchor_positions=[0, 2])
        with pytest.raises(ValidationError):
            Probe(kind="want-check", text="q?", anchor_positions=[2, 0])
        with pytest.raises(ValidationError):
            Probe(kind="want-check", text="q?", anchor_positions=[1, 1])
        with pytest.raises(ValidationError):
            Probe(kind="want-check", text="q?", anchor_positions=[-1])

    def test_kind_is_a_fixed_vocabulary(self):
        with pytest.raises(ValidationError):
            Probe(kind="tell-them-what-to-say", text="q?")


class TestLLMProbesParsing:
    def test_missing_or_nonlist_yields_empty(self):
        assert _probes({}, PROBE_LIMIT) == []
        assert _probes({"probes": "nope"}, PROBE_LIMIT) == []

    def test_malformed_entries_drop_individually(self):
        overall = {"probes": [
            {"kind": "want-check", "text": "Was it heading where you hoped?", "anchor_positions": [1]},
            {"kind": "made-up", "text": "bad kind"},
            "not a dict",
            {"kind": "pattern-probe", "text": "Notice the ratio?", "anchor_positions": [0]},
        ]}
        probes = _probes(overall, PROBE_LIMIT)
        assert [p.kind for p in probes] == ["want-check", "pattern-probe"]
        assert probes[0].anchor_positions == [1]

    def test_limit_applies(self):
        overall = {"probes": [{"kind": "want-check", "text": f"q{i}?"} for i in range(8)]}
        assert len(_probes(overall, PROBE_LIMIT)) == PROBE_LIMIT


class TestHeuristicEmitsProbes:
    def test_probes_mirror_reflection_questions(self):
        request = AnalyzeRequest(
            conversation_id="c1",
            preferences="a fellow climber",
            messages=[
                _msg(0, "self", "how was the hike?"),
                _msg(1, "match", "fine"),
                _msg(2, "self", "and the views?"),
            ],
        )
        result = asyncio.run(HeuristicScorer().analyze(request))
        probes = result.overall.probes
        assert probes, "expected probes alongside reflection_questions"
        assert result.overall.reflection_questions == [p.text for p in probes]
        kinds = {p.kind for p in probes}
        assert "feeling-surface" in kinds and "want-check" in kinds
