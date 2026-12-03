"""Tests for ``training.labeler`` — deterministic per-segment labels."""

import json

from training import gen, scripted
from training.dataset import load_jsonl, to_segment_rows
from training.labeler import label_row, segment_labels


def _messages(*senders: str):
    return [
        {"position": i, "sender": sender, "body": f"body {i} words here", "sent_at": "2025-06-01T10:00:00Z"}
        for i, sender in enumerate(senders)
    ]


class TestSegmentLabels:
    def test_covers_all_windows(self):
        labels = segment_labels(_messages("self", "match", "self", "match", "self", "match"), segment_size=4)
        assert [(s["start_position"], s["end_position"]) for s in labels] == [(0, 3), (4, 5)]
        for s in labels:
            assert 0.0 <= s["engagement_score"] <= 1.0

    def test_scores_match_heuristic_scoring(self):
        # A self message with no reply scores like no_reply (0.15 + adjustment);
        # one answered by a real reply scores higher — the heuristic's own scale.
        answered = segment_labels(_messages("self", "match", "self", "match"), segment_size=4)[0]
        unanswered = segment_labels(_messages("self", "self", "self", "self"), segment_size=4)[0]
        assert answered["engagement_score"] > unanswered["engagement_score"]

    def test_match_only_window_gets_default(self):
        labels = segment_labels(_messages("match", "match", "match", "match"), segment_size=4)
        assert labels[0]["engagement_score"] == 0.5


class TestLabelRow:
    def test_adds_segments(self):
        row = {"conversation_id": "c1", "messages": _messages("self", "match")}
        labeled = label_row(row)
        assert labeled["segments"]
        assert labeled is not row  # new dict, input untouched

    def test_preserves_existing_segments(self):
        human = [{"start_position": 0, "end_position": 3, "engagement_score": 0.9}]
        row = {"messages": _messages("self", "match"), "segments": human}
        assert label_row(row)["segments"] is human

    def test_empty_messages_passthrough(self):
        row = {"conversation_id": "c", "messages": []}
        assert "segments" not in label_row(row)


class TestEndToEnd:
    def test_scripted_rows_get_varying_labels(self, tmp_path):
        personas = [gen.Persona(persona_id="p-l", description="d")]
        specs = gen.plan_generation(personas, 4, seed=9)
        out = tmp_path / "labeled.jsonl"
        lines = []
        for spec in specs:
            row = label_row(scripted.conversation_row(spec))
            assert row["segments"]
            scores = {s["engagement_score"] for s in row["segments"]}
            lines.append(json.dumps(row))
        out.write_text("\n".join(lines) + "\n", encoding="utf-8")

        examples = load_jsonl(out)
        assert all(e.segments for e in examples)
        seg_rows = list(to_segment_rows(examples))
        # Labeled rows take the human-label path: full weight, per-window scores.
        assert all(w == 1.0 for _, _, w in seg_rows)
        # And scores vary within at least some conversations.
        per_convo = {}
        for example in examples:
            per_convo[example.conversation_id] = {s.engagement_score for s in example.segments}
        assert any(len(v) > 1 for v in per_convo.values())

    def test_ghosted_declines_more_than_kept_talking(self):
        personas = [gen.Persona(persona_id="p", description="d")]
        ghosted = [s for s in gen.plan_generation(personas, 60, seed=0) if s.outcome == "ghosted"][0]
        kept = [s for s in gen.plan_generation(personas, 60, seed=1) if s.outcome == "kept_talking"][0]
        g = label_row(scripted.conversation_row(ghosted))
        k = label_row(scripted.conversation_row(kept))
        g_last = g["segments"][-1]["engagement_score"]
        k_last = k["segments"][-1]["engagement_score"]
        assert g_last < k_last
