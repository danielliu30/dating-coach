"""Synthetic conversation generation for training volume.

Pure logic only: persona/spec planning, the generation prompt, response
parsing and validation, weak-label derivation and ``sent_at`` stamping. The
CLI in ``scripts/gen_synthetic.py`` supplies the LLM callable and the file
IO, so this module stays dependency-free and testable without a key.

Generated rows carry ``source = "synthetic"`` and weak labels only
(``outcome`` + ``reply_received``); they train through the weak-label
weighting in ``training.dataset`` and must never sit in the human-labeled
eval sets.
"""

from __future__ import annotations

import json
import random
from dataclasses import dataclass, field
from datetime import datetime, timedelta, timezone
from typing import Any, Dict, Iterator, List, Optional, Sequence, Tuple

SYSTEM_PROMPT = """You write realistic dating-app chat transcripts as training data for a \
conversation coach. Return STRICT JSON only, no prose, shaped exactly:
{"messages": [{"sender": "self" or "match", "body": "text"}]}
"self" is the coached customer; "match" is the other person. Invent no real \
names, phone numbers, links or handles - keep every person and place generic."""

OUTCOMES = ("ghosted", "kept_talking", "number_exchanged", "date_set")

# Default mix across requested outcomes; --mix can override in the CLI.
OUTCOME_WEIGHTS = {"ghosted": 0.25, "kept_talking": 0.4, "number_exchanged": 0.2, "date_set": 0.15}

LENGTH_BUCKETS: Tuple[Tuple[int, int], ...] = ((8, 14), (16, 30), (32, 48))

PLATFORMS = ("hinge", "tinder", "bumble", "okcupid", "unknown")

# Self-message style axes: how the customer writes, independent of the outcome,
# so the weak labels do not collapse onto one style.
STYLES: Tuple[Tuple[str, str], ...] = (
    ("eager", "writes long, warm messages and tends to carry the conversation; follows up quickly when replies slow"),
    ("dry", "answers in a few words, rarely asks back; misses hooks the match offers"),
    ("interview", "asks question after question with little of themselves in between; reads like an interrogation"),
    ("double_texter", "sends several messages in a row without waiting for a reply, then apologises or jokes about it"),
    ("slow_burn", "brief but playful; lets the conversation breathe, replies hours later without chasing"),
    ("flirt", "teases and escalates early; compliments specific details rather than generic ones"),
    ("people_pleaser", "agrees with everything, defers preferences, apologises when the match pushes back"),
    ("vulnerable_early", "shares real feelings and history sooner than the conversation earned; sincere but heavy"),
)

OUTCOME_DIRECTION = {
    "ghosted": (
        "the match's replies get shorter and slower through the last third and then stop; "
        "end on one or two unanswered self messages"
    ),
    "kept_talking": (
        "the conversation is still alive mid-flow when it cuts off; end on a match message "
        "with something open still hanging"
    ),
    "number_exchanged": (
        "the pair agrees to swap contact details without naming real numbers or handles; "
        "end shortly after the swap lands"
    ),
    "date_set": (
        "the pair settle a concrete plan - day, place or activity - and end on the plan "
        "being confirmed or warmly acknowledged"
    ),
}

# Bounds on an accepted transcript.
MIN_MESSAGES = 6
MAX_MESSAGES = 120
MAX_BODY_CHARS = 1000

# Small local models often paraphrase the sender names instead of copying the
# contract's "self"/"match". Remap the common aliases; anything else still fails.
SENDER_ALIASES = {
    "other": "match",
    "them": "match",
    "the_match": "match",
    "partner": "match",
    "match_": "match",
    "me": "self",
    "user": "self",
    "customer": "self",
    "client": "self",
}


def _sender(raw: Any) -> Optional[str]:
    if not isinstance(raw, str):
        return None
    sender = raw.strip().lower()
    return sender if sender in ("self", "match") else SENDER_ALIASES.get(sender)

# Probability a conversation contains one long pause (6-48h) between messages.
PAUSE_PROB = 0.25


@dataclass(frozen=True)
class Persona:
    """A generation seed, matching one ``data/personas.jsonl`` row."""

    persona_id: str
    description: str
    profile: Optional[Dict[str, Any]] = None
    preferences: Optional[str] = None
    focus_areas: List[str] = field(default_factory=list)

    @classmethod
    def from_json(cls, payload: Dict[str, Any]) -> "Persona":
        return cls(
            persona_id=str(payload.get("persona_id") or "anonymous"),
            description=str(payload.get("description") or ""),
            profile=payload.get("profile"),
            preferences=payload.get("preferences"),
            focus_areas=list(payload.get("focus_areas") or []),
        )


@dataclass(frozen=True)
class GenSpec:
    """One conversation to generate: the spec the prompt is built from."""

    conversation_id: str
    user_id: str
    persona: Optional[Persona]
    platform: str
    min_messages: int
    max_messages: int
    style_key: str
    style_desc: str
    outcome: str
    seed: int


def load_personas(lines: Iterator[str]) -> List[Persona]:
    """Parse ``data/personas.jsonl`` lines into personas; blank lines skipped."""
    return [Persona.from_json(json.loads(line)) for line in lines if line.strip()]


def plan_generation(
    personas: Sequence[Persona],
    count: int,
    seed: int = 0,
    outcome_weights: Optional[Dict[str, float]] = None,
    id_prefix: str = "syn",
) -> List[GenSpec]:
    """Deterministically lay out ``count`` generation specs from ``personas``.

    Personas cycle in a seeded shuffle so style and outcome cross every
    persona rather than collapsing onto one voice; ids are sequential so a
    second ``--count`` run extends the file instead of colliding with it.
    """
    rng = random.Random(seed)
    weights = outcome_weights or OUTCOME_WEIGHTS
    if set(weights) - set(OUTCOMES):
        raise ValueError(f"unknown outcomes in mix: {sorted(set(weights) - set(OUTCOMES))}")
    keys = list(weights)
    probs = [weights[k] for k in keys]
    pool = list(personas) or [None]
    order = [pool[i] for i in rng.sample(range(len(pool)), len(pool))]

    specs: List[GenSpec] = []
    for index in range(count):
        persona = order[index % len(order)]
        lo, hi = rng.choice(LENGTH_BUCKETS)
        style_key, style_desc = rng.choice(STYLES)
        outcome = rng.choices(keys, weights=probs, k=1)[0]
        platform = _persona_platform(persona, rng)
        specs.append(
            GenSpec(
                conversation_id=f"{id_prefix}-{index:05d}",
                user_id=f"{id_prefix}-{persona.persona_id}" if persona else f"{id_prefix}-user-{index:05d}",
                persona=persona,
                platform=platform,
                min_messages=lo,
                max_messages=hi,
                style_key=style_key,
                style_desc=style_desc,
                outcome=outcome,
                seed=seed + index,
            )
        )
    return specs


def _persona_platform(persona: Optional[Persona], rng: random.Random) -> str:
    """Pick a platform from the persona's dating styles when it has one the apps use."""
    styles = ((persona.profile or {}).get("dating_styles") or []) if persona else []
    known = [s for s in styles if s in PLATFORMS]
    return rng.choice(known) if known else rng.choice(PLATFORMS)


def build_prompt(spec: GenSpec) -> str:
    """The user-turn prompt asking for one transcript as strict JSON."""
    lines = [
        f"Write one dating-app chat transcript on {spec.platform}.",
        f"Between {spec.min_messages} and {spec.max_messages} messages total.",
        f"The self writer {spec.style_desc}.",
    ]
    if spec.persona and spec.persona.description:
        lines.append(f"More about the self writer: {spec.persona.description}")
        if spec.persona.preferences:
            lines.append(f"They are looking for: {spec.persona.preferences}")
    lines += [
        f"How it ends ({spec.outcome}): {OUTCOME_DIRECTION[spec.outcome]}",
        "",
        "Rules:",
        '- Return JSON only: {"messages": [{"sender": "self"|"match", "body": "..."}]}.',
        "- Messages are short and casual, like real texting: mostly 3-30 words, an occasional long one.",
        "- self and match roughly alternate, but the self may send two or three in a row.",
        "- Be specific: reference actual hobbies, plans and details, never generic filler.",
        "- self messages must show the described style; match messages just react realistically to it.",
        "- No names, numbers, links, emojis beyond one or two, or timestamps.",
    ]
    return "\n".join(lines)


def parse_messages(text: str) -> List[Dict[str, str]]:
    """Validate one generation response into ``[{sender, body}]`` rows.

    Accepts the JSON object the prompt mandates or a bare messages array;
    rejects malformed payloads so a bad generation is retried or skipped
    rather than stored. Message counts outside ``MIN_MESSAGES`` /
    ``MAX_MESSAGES`` and any structural violation raise ``ValueError``.
    """
    raw = text.strip()
    if raw.startswith("```"):
        raw = raw.split("\n", 1)[1] if "\n" in raw else raw
        raw = raw.rsplit("```", 1)[0].strip()
    payload = json.loads(raw)
    items = payload.get("messages") if isinstance(payload, dict) else payload
    if not isinstance(items, list):
        raise ValueError("generation returned no messages list")
    if not MIN_MESSAGES <= len(items) <= MAX_MESSAGES:
        raise ValueError(f"generation returned {len(items)} messages, outside {MIN_MESSAGES}-{MAX_MESSAGES}")
    messages: List[Dict[str, str]] = []
    for item in items:
        sender = _sender(item.get("sender")) if isinstance(item, dict) else None
        body = item.get("body") if isinstance(item, dict) else None
        if sender is None or not isinstance(body, str) or not body.strip():
            raise ValueError(f"generation returned a malformed message: {str(item)[:80]!r}")
        body = body.strip()
        if len(body) > MAX_BODY_CHARS:
            raise ValueError(f"generation returned a {len(body)}-character body, over {MAX_BODY_CHARS}")
        messages.append({"sender": sender, "body": body})
    if sum(m["sender"] == "self" for m in messages) < 2:
        raise ValueError("generation returned fewer than two self messages")
    if sum(m["sender"] == "match" for m in messages) < 2:
        raise ValueError("generation returned fewer than two match messages")
    return messages


def reply_received(messages: Sequence[Dict[str, str]]) -> bool:
    """Weak label, derived in code: did the match write after the last self message?"""
    last_self = next((i for i in range(len(messages) - 1, -1, -1) if messages[i]["sender"] == "self"), -1)
    return last_self >= 0 and any(m["sender"] == "match" for m in messages[last_self + 1 :])


def stamp_timestamps(messages: List[Dict[str, str]], rng: random.Random) -> List[Dict[str, Any]]:
    """Assign each message a plausible ``sent_at``; returns message dicts with positions.

    Gaps are 2-45 minutes by default; with ``PAUSE_PROB`` one mid-thread gap
    stretches to 6-48 hours so the re-initiation features see real pauses.
    The RNG is seeded per conversation so a run is reproducible.
    """
    ordered = [{"position": i, "sender": m["sender"], "body": m["body"]} for i, m in enumerate(messages)]
    base = datetime(2025, 1, 1, tzinfo=timezone.utc) + timedelta(days=rng.randrange(0, 300))
    pause_at = rng.randrange(1, len(ordered)) if len(ordered) > 1 and rng.random() < PAUSE_PROB else -1
    current = base
    stamped: List[Dict[str, Any]] = []
    for i, message in enumerate(ordered):
        if i > 0:
            gap = timedelta(hours=6 + rng.random() * 42) if i == pause_at else timedelta(
                minutes=2 + rng.random() * 43
            )
            current = current + gap
        stamped.append({**message, "sent_at": current.strftime("%Y-%m-%dT%H:%M:%SZ")})
    return stamped


def conversation_row(spec: GenSpec, response_text: str) -> Dict[str, Any]:
    """Build one ``training/data_schema.md`` row from a generation response.

    ``reply_received`` is derived in code and ``sent_at`` is stamped
    deterministically from the spec seed, so the labels and features stay
    reproducible even though the prose is generated.
    """
    messages = stamp_timestamps(parse_messages(response_text), random.Random(spec.seed))
    row: Dict[str, Any] = {
        "conversation_id": spec.conversation_id,
        "user_id": spec.user_id,
        "platform": spec.platform,
        "consented": True,
        "source": "synthetic",
        "outcome": spec.outcome,
        "reply_received": reply_received(messages),
        "messages": messages,
    }
    if spec.persona:
        row["persona_id"] = spec.persona.persona_id
        if spec.persona.preferences:
            row["preferences"] = spec.persona.preferences
        if spec.persona.profile:
            row["profile"] = spec.persona.profile
        if spec.persona.focus_areas:
            row["focus_areas"] = spec.persona.focus_areas
    return row
