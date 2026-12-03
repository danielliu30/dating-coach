"""Tests for ``training.gen`` — the synthetic-conversation generator.

Covers spec planning determinism, the generation prompt, response
validation, derived weak labels, timestamp stamping, and the full row's
compatibility with ``training.dataset``'s weak-label path. The LLM call is
never made: ``conversation_row`` takes response text directly.
"""

import json
from datetime import datetime, timezone

import pytest

from training import gen
from training.dataset import load_jsonl, to_segment_rows


def _persona(**overrides):
    return gen.Persona.from_json(
        {
            "persona_id": overrides.get("persona_id", "p-test"),
            "description": overrides.get("description", "Eager texter who over-explains."),
            "preferences": overrides.get("preferences", "A long-term partner."),
            "profile": overrides.get("profile", {"dating_styles": ["hinge"]}),
            "focus_areas": overrides.get("focus_areas", ["feedback"]),
        }
    )


def _messages(n_self=4, n_match=4, last="match"):
    items = []
    for i in range(n_self + n_match):
        sender = "self" if i % 2 == 0 else "match"
        items.append({"sender": sender, "body": f"message {i}"})
    if last == "self":
        items.append({"sender": "self", "body": "unanswered follow-up"})
    return items


def _payload(n_self=4, n_match=4, last="match"):
    return json.dumps({"messages": _messages(n_self, n_match, last)})


class TestLoadPersonas:
    def test_parses_rows_and_skips_blanks(self):
        personas = gen.load_personas(iter(['{"persona_id": "p-a", "description": "d"}', "", '{"persona_id": "p-b", "description": "e"}']))
        assert [p.persona_id for p in personas] == ["p-a", "p-b"]

    def test_missing_fields_default(self):
        persona = gen.load_personas(iter(["{}"]))[0]
        assert persona.persona_id == "anonymous"
        assert persona.profile is None and persona.focus_areas == []


class TestPlanGeneration:
    def test_deterministic_for_seed(self):
        personas = [_persona(persona_id=f"p-{i}") for i in range(3)]
        assert gen.plan_generation(personas, 10, seed=7) == gen.plan_generation(personas, 10, seed=7)

    def test_sequential_ids_and_persona_user_ids(self):
        specs = gen.plan_generation([_persona(persona_id="p-x")], 6, seed=1)
        assert [s.conversation_id for s in specs] == [f"syn-{i:05d}" for i in range(6)]
        assert {s.user_id for s in specs} == {"syn-p-x"}

    def test_cycles_personas(self):
        personas = [_persona(persona_id="p-a"), _persona(persona_id="p-b")]
        users = {s.user_id for s in gen.plan_generation(personas, 8, seed=3)}
        assert users == {"syn-p-a", "syn-p-b"}

    def test_outcomes_within_mix(self):
        specs = gen.plan_generation([_persona()], 40, seed=5)
        assert {s.outcome for s in specs} <= set(gen.OUTCOMES)
        assert len({s.outcome for s in specs}) > 1

    def test_rejects_unknown_outcome_in_mix(self):
        with pytest.raises(ValueError, match="unknown outcomes"):
            gen.plan_generation([_persona()], 1, outcome_weights={"married": 1.0})

    def test_platform_from_persona_styles(self):
        specs = gen.plan_generation([_persona(profile={"dating_styles": ["hinge"]})], 10, seed=2)
        assert {s.platform for s in specs} == {"hinge"}

    def test_no_personas_still_plans(self):
        specs = gen.plan_generation([], 3, seed=0)
        assert len(specs) == 3 and specs[0].persona is None


class TestBuildPrompt:
    def test_carries_spec_details(self):
        spec = gen.plan_generation([_persona()], 1, seed=0)[0]
        prompt = gen.build_prompt(spec)
        assert spec.style_desc in prompt
        assert gen.OUTCOME_DIRECTION[spec.outcome] in prompt
        assert "self" in prompt and "match" in prompt
        assert spec.persona.description in prompt


class TestParseMessages:
    def test_accepts_object_payload(self):
        messages = gen.parse_messages(_payload())
        assert [m["sender"] for m in messages] == ["self", "match"] * 4

    def test_accepts_bare_array(self):
        messages = gen.parse_messages(json.dumps(_messages()))
        assert len(messages) == 8

    def test_strips_code_fence(self):
        messages = gen.parse_messages("```json\n" + _payload() + "\n```")
        assert len(messages) == 8

    @pytest.mark.parametrize(
        "payload",
        [
            "not json",
            '{"messages": []}',
            json.dumps({"messages": [{"sender": "bot", "body": "hi"}] * 8}),
            json.dumps({"messages": [{"sender": "self", "body": "  "}] * 8}),
            json.dumps({"messages": [{"sender": "self", "body": "hi"}] * 7 + [{"sender": "match", "body": "yo"}]}),
        ],
    )
    def test_rejects_malformed(self, payload):
        with pytest.raises(ValueError):
            gen.parse_messages(payload)

    def test_rejects_too_many(self):
        with pytest.raises(ValueError, match="outside"):
            gen.parse_messages(_payload(n_self=61, n_match=60))

    def test_remaps_common_sender_aliases(self):
        senders = ["self", "other", "me", "them", "self", "partner", "user", "match"]
        messages = gen.parse_messages(json.dumps({"messages": [{"sender": s, "body": "b"} for s in senders]}))
        assert [m["sender"] for m in messages] == ["self", "match"] * 4

    def test_still_rejects_unknown_senders(self):
        payload = json.dumps({"messages": [{"sender": "bot", "body": "hi"}] * 8})
        with pytest.raises(ValueError, match="malformed"):
            gen.parse_messages(payload)


class TestReplyReceived:
    def test_true_when_match_ends(self):
        assert gen.reply_received(_messages(last="match")) is True

    def test_false_when_self_unanswered(self):
        assert gen.reply_received(_messages(last="self")) is False


class TestStampTimestamps:
    def _stamp(self, seed=0):
        return gen.stamp_timestamps(_messages(), gen.random.Random(seed))

    def test_positions_and_monotonic_times(self):
        stamped = self._stamp()
        assert [m["position"] for m in stamped] == list(range(8))
        times = [datetime.strptime(m["sent_at"], "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc) for m in stamped]
        assert all(a < b for a, b in zip(times, times[1:]))

    def test_deterministic_per_seed(self):
        assert self._stamp(seed=9) == self._stamp(seed=9)


class TestConversationRow:
    def test_schema_row_with_synthetic_source(self):
        spec = gen.plan_generation([_persona()], 1, seed=4)[0]
        row = gen.conversation_row(spec, _payload(last="self"))
        assert row["conversation_id"] == spec.conversation_id
        assert row["user_id"] == spec.user_id
        assert row["source"] == "synthetic" and row["consented"] is True
        assert row["outcome"] == spec.outcome
        assert row["reply_received"] is False
        assert row["persona_id"] == "p-test"

    def test_row_loads_and_yields_weak_labels(self, tmp_path):
        personas = [_persona(persona_id="p-w")]
        out = tmp_path / "synthetic.jsonl"
        # Bodies differ per row: identical transcripts dedupe in load_jsonl.
        rows = [
            json.dumps(gen.conversation_row(spec, json.dumps({"messages": [
                {**m, "body": f"{spec.conversation_id} {m['body']}"} for m in _messages()
            ]})))
            for spec in gen.plan_generation(personas, 3, seed=11)
        ]
        out.write_text("\n".join(rows) + "\n", encoding="utf-8")

        examples = load_jsonl(out)
        assert len(examples) == 3
        rows = list(to_segment_rows(examples))
        assert rows  # weak labels produced segment rows
        for _, score, weight in rows:
            assert 0.0 <= score <= 1.0 and weight > 0
