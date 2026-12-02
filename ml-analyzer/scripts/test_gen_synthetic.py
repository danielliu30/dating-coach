"""Tests for ``scripts.gen_synthetic`` — CLI helpers around ``training.gen``.

The LLM is faked via an injected ``complete`` callable; nothing here hits
a provider or needs ``LLM_API_KEY``.
"""

import asyncio
import json

from scripts.gen_synthetic import _existing_ids, _generate_one, _parse_mix, generate_all
from training import gen


def _spec(index=0):
    return gen.plan_generation(
        [gen.Persona(persona_id="p-t", description="test persona")], 1, seed=index
    )[0]


def _payload(conversation_id="syn-00000"):
    return json.dumps(
        {
            "messages": [
                {"sender": "self" if i % 2 == 0 else "match", "body": f"{conversation_id} msg {i}"}
                for i in range(8)
            ]
        }
    )


class TestParseMix:
    def test_none_when_unset(self):
        assert _parse_mix(None) is None
        assert _parse_mix("") is None

    def test_parses_weights(self):
        mix = _parse_mix("ghosted=0.5, kept_talking=0.5")
        assert mix == {"ghosted": 0.5, "kept_talking": 0.5}


class TestExistingIds:
    def test_reads_ids_and_tolerates_garbage(self, tmp_path):
        out = tmp_path / "existing.jsonl"
        out.write_text(
            '{"conversation_id": "syn-00000"}\nnot json\n{"other": 1}\n',
            encoding="utf-8",
        )
        assert _existing_ids(out) == {"syn-00000"}

    def test_missing_file_is_empty(self, tmp_path):
        assert _existing_ids(tmp_path / "nope.jsonl") == set()


class TestGenerateOne:
    def test_row_from_fake_completion(self):
        spec = _spec()

        async def complete(system, prompt):
            assert "strict" in system.lower() or "JSON" in system
            assert spec.outcome in prompt
            return _payload(spec.conversation_id)

        row = asyncio.run(_generate_one(spec, complete, asyncio.Semaphore(1)))
        assert row["conversation_id"] == spec.conversation_id
        assert row["source"] == "synthetic"

    def test_retries_then_none_on_bad_output(self):
        spec = _spec()
        calls = []

        async def complete(system, prompt):
            calls.append(1)
            return "not json"

        row = asyncio.run(_generate_one(spec, complete, asyncio.Semaphore(1)))
        assert row is None
        assert len(calls) == 3  # initial try + MAX_RETRIES

    def test_http_failure_retries(self):
        spec = _spec()
        calls = []

        async def complete(system, prompt):
            calls.append(1)
            raise RuntimeError("boom")

        assert asyncio.run(_generate_one(spec, complete, asyncio.Semaphore(1))) is None
        assert len(calls) == 3


class TestGenerateAll:
    def _specs(self, n):
        return gen.plan_generation([gen.Persona(persona_id="p", description="d")], n, seed=1)

    def test_collects_all_rows(self):
        async def complete(system, prompt):
            return _payload()

        rows = asyncio.run(generate_all(self._specs(4), complete, concurrency=2))
        assert len(rows) == 4
        assert {r["conversation_id"] for r in rows} == {f"syn-{i:05d}" for i in range(4)}

    def test_all_failures_yield_empty(self):
        async def complete(system, prompt):
            raise RuntimeError("provider down")

        assert asyncio.run(generate_all(self._specs(2), complete, concurrency=2)) == []
