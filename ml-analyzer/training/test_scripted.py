"""Tests for ``training.scripted`` — the code-composed transcript engine.

Covers determinism, outcome-arc and style-arc construction, weak labels,
schema compatibility through ``training.dataset`` and corpus diversity
(the dedupe gate in ``load_jsonl``).
"""

import json

from training import gen, scripted
from training.dataset import load_jsonl, to_segment_rows


def _spec(index=0, **overrides):
    spec = gen.plan_generation([gen.Persona(persona_id="p-s", description="d")], 1, seed=index)[0]
    if not overrides:
        return spec
    fields = spec.__dict__ | overrides
    return gen.GenSpec(**fields)


def _specs_for(style=None, outcome=None, count=6):
    specs = []
    index = 0
    while len(specs) < count:
        spec = _spec(index)
        index += 1
        if style and spec.style_key != style:
            continue
        if outcome and spec.outcome != outcome:
            continue
        specs.append(spec)
    return specs


def _row(style=None, outcome=None, index=0):
    spec = _spec(index)
    fields = {"style_key": style or spec.style_key, "outcome": outcome or spec.outcome}
    return scripted.conversation_row(gen.GenSpec(**(spec.__dict__ | fields)))


class TestDeterminism:
    def test_same_spec_same_row(self):
        spec = _spec(7)
        assert scripted.conversation_row(spec) == scripted.conversation_row(spec)

    def test_different_seeds_differ(self):
        bodies = {
            tuple(m["body"] for m in _row(index=i)["messages"]) for i in range(10)
        }
        assert len(bodies) == 10


class TestOutcomeArcs:
    def test_ghosted_ends_unanswered(self):
        row = _row(outcome="ghosted", index=3)
        assert row["messages"][-1]["sender"] == "self"
        assert row["reply_received"] is False

    def test_kept_talking_ends_on_match(self):
        row = _row(outcome="kept_talking", index=3)
        assert row["messages"][-1]["sender"] == "match"
        assert row["reply_received"] is True

    def test_number_exchanged_swaps_contact(self):
        row = _row(outcome="number_exchanged", index=3)
        bodies = " ".join(m["body"] for m in row["messages"])
        assert any(
            phrase in bodies
            for phrase in ("number", "numbers", "dm you", "text me", "text you")
        )

    def test_date_set_confirms_a_plan(self):
        row = _row(outcome="date_set", index=3)
        bodies = " ".join(m["body"] for m in row["messages"])
        assert any(
            phrase in bodies
            for phrase in ("a date", "see you", "locked in", "calendar", "deal", "looking forward")
        )


class TestStyleArcs:
    def test_double_texter_sends_runs(self):
        rows = [scripted.conversation_row(spec) for spec in _specs_for(style="double_texter", count=4)]
        for row in rows:
            senders = [m["sender"] for m in row["messages"]]
            runs = sum(
                1
                for i in range(len(senders) - 1)
                if senders[i] == senders[i + 1] == "self"
            )
            assert runs >= 1

    def test_interview_asks_mostly_questions(self):
        row = _row(style="interview", index=5)
        self_bodies = [m["body"] for m in row["messages"] if m["sender"] == "self"]
        assert sum("?" in b for b in self_bodies) / len(self_bodies) > 0.6

    def test_dry_writes_short(self):
        row = _row(style="dry", index=5)
        self_bodies = [m["body"] for m in row["messages"] if m["sender"] == "self"]
        short = sum(len(b.split()) <= 4 for b in self_bodies)
        assert short / len(self_bodies) > 0.5


class TestRowContract:
    def test_schema_and_fields(self):
        row = _row(index=1)
        assert row["source"] == "synthetic" and row["consented"] is True
        assert row["outcome"] in gen.OUTCOMES
        assert row["user_id"] == "syn-p-s"
        assert len(row["messages"]) >= 6
        assert [m["position"] for m in row["messages"]] == list(range(len(row["messages"])))
        for m in row["messages"]:
            assert m["sender"] in ("self", "match") and m["body"].strip()

    def test_loads_and_yields_weak_labels(self, tmp_path):
        out = tmp_path / "scripted.jsonl"
        rows = [json.dumps(scripted.conversation_row(_spec(i))) for i in range(30)]
        out.write_text("\n".join(rows) + "\n", encoding="utf-8")

        examples = load_jsonl(out)
        assert len(examples) == 30  # diverse enough to survive dedupe
        seg_rows = list(to_segment_rows(examples))
        assert seg_rows
        for _, score, weight in seg_rows:
            assert 0.0 <= score <= 1.0 and weight > 0
