"""Tests for ``scripts.gen_judge_dataset`` — (transcript -> contract JSON) pairs."""

import asyncio
import json

from scripts.gen_judge_dataset import _request, judge_rows
from training import gen, scripted


def _row(index=0):
    spec = gen.plan_generation([gen.Persona(persona_id="p-j", description="d")], 4, seed=index)[index % 4]
    return scripted.conversation_row(spec)


def _pair(row):
    return asyncio.run(judge_rows([row], segment_size=4))[0]


class TestRequest:
    def test_maps_context_fields(self):
        row = _row()
        row["preferences"] = "long-term"
        row["focus_areas"] = ["feedback"]
        req = _request(row)
        assert req.preferences == "long-term"
        assert req.focus_areas == ["feedback"]
        assert req.platform == row["platform"]
        assert len(req.messages) == len(row["messages"])
        assert req.messages[0].sent_at == row["messages"][0]["sent_at"]


class TestJudgePairs:
    def test_emits_transcript_and_contract(self):
        row = _row()
        pair = _pair(row)
        assert pair["conversation_id"] == row["conversation_id"]
        assert pair["input"].startswith("Use exactly these segment boundaries")
        assert "[meta]" in pair["input"]
        target = json.loads(pair["target"])
        assert set(target) == {"segments", "overall"}
        overall = target["overall"]
        for key in (
            "engagement_score", "summary", "strengths", "improvements",
            "reflection_questions", "patterns", "probes", "goal_scores",
        ):
            assert key in overall

    def test_segments_cover_conversation(self):
        row = _row()
        pair = _pair(row)
        target = json.loads(pair["target"])
        n = len(row["messages"])
        expected = [(s, min(s + 3, n - 1)) for s in range(0, n, 4)]
        assert len(target["segments"]) == len(expected)
        for seg, (start, end) in zip(target["segments"], expected):
            assert (seg["start_position"], seg["end_position"]) == (start, end)
            assert 0.0 <= seg["engagement_score"] <= 1.0

    def test_input_directive_lists_chunk_boundaries(self):
        row = _row()
        pair = _pair(row)
        n = len(row["messages"])
        spec = ", ".join(f"[{s}-{min(s + 3, n - 1)}]" for s in range(0, n, 4))
        first_line = pair["input"].splitlines()[0]
        assert first_line == (
            f"Use exactly these segment boundaries (start-end message positions): {spec}"
        )

    def test_deterministic(self):
        row = _row()
        assert _pair(row) == _pair(row)


class TestContractShape:
    def test_contract_matches_parse_shape(self):
        pair = _pair(_row())
        contract = _contract_from_target = json.loads(pair["target"])
        # Same keys _parse() reads: boundary keys per segment, contract fields in overall.
        seg = contract["segments"][0]
        assert set(seg) == {"start_position", "end_position", "engagement_score", "comment"}
        for probe in contract["overall"]["probes"]:
            assert set(probe) == {"kind", "text", "anchor_positions"}
            assert probe["kind"] in ("pattern-probe", "want-check", "before-you-send", "feeling-surface")
        for goal in contract["overall"]["goal_scores"]:
            assert set(goal) == {"goal", "score", "comment"}
