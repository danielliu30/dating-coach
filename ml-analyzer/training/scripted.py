"""Scripted conversation generation: transcripts composed in code, no LLM.

Companion to ``training.gen`` — same :class:`GenSpec` input and the same
``training/data_schema.md`` row out, but the message text comes from
behavioral move banks rather than a model. Each spec's (style, outcome)
pair drives both *what moves* each side makes and *how the arc ends*, so
generated data deliberately covers the patterns the scorer has to learn:
double-text streaks, interview mode, energy fade, plan-setting.

Everything is deterministic on ``spec.seed``: a rerun reproduces the same
corpus, and weak labels (``reply_received``) are derived in code exactly
like the LLM path. ``sent_at`` stamping reuses ``gen.stamp_timestamps`` so
``[meta]`` features are identical across engines.
"""

from __future__ import annotations

import random
from typing import Any, Dict, List

from training.gen import GenSpec, reply_received, stamp_timestamps

# --- Topic cards -------------------------------------------------------------
# One card per conversation keeps slot fills coherent; personas pull in
# profile details when they have them.

TOPICS: Tuple[Dict[str, str], ...] = (
    {"activity": "bouldering", "place": "that new taco spot on 5th", "food": "tacos", "day": "Saturday", "hobby": "climbing", "show": "Severance", "thing": "pineapple belongs on pizza"},
    {"activity": "pottery class", "place": "the farmers market", "food": "dumplings", "day": "Sunday", "hobby": "ceramics", "show": "The Bear", "thing": "oat milk is a scam"},
    {"activity": "trail running", "place": "a jazz bar downtown", "food": "ramen", "day": "Thursday", "hobby": "running", "show": "Shogun", "thing": "cereal is better dry"},
    {"activity": "sourdough baking", "place": "the rooftop cinema", "food": "pasta", "day": "Friday", "hobby": "baking", "show": "Slow Horses", "thing": "decaf is still coffee"},
    {"activity": "street photography", "place": "the botanical garden", "food": "burgers", "day": "Saturday", "hobby": "photography", "show": "The Last of Us", "thing": "hot dogs are sandwiches"},
    {"activity": "open mic comedy", "place": "the arcade bar", "food": "wings", "day": "Wednesday", "hobby": "comedy", "show": "Taskmaster", "thing": "ketchup on eggs is fine"},
    {"activity": "vinyl digging", "place": "the night market", "food": "bao", "day": "Friday", "hobby": "record collecting", "show": "Fallout", "thing": "MP3s sound better"},
    {"activity": "kayaking", "place": "the lake pier", "food": "poke", "day": "Sunday", "hobby": "paddling", "show": "Blue Planet", "thing": "cold showers are underrated"},
    {"activity": "chess in the park", "place": "the board game cafe", "food": "sandwiches", "day": "Saturday", "hobby": "chess", "show": "Queens Gambit", "thing": "speed chess is just checkers"},
    {"activity": "home espresso", "place": "the hidden coffee roastery", "food": "croissants", "day": "Sunday", "hobby": "coffee", "show": "Chef's Table", "thing": "pods count as coffee"},
    {"activity": "bouldering", "place": "that new taco spot on 5th", "food": "pho", "day": "Tuesday", "hobby": "climbing", "show": "Severance", "thing": "gorpcore is just camping clothes"},
    {"activity": "mead making", "place": "the speakeasy behind the laundromat", "food": "charcuterie", "day": "Friday", "hobby": "fermentation", "show": "Vikings", "thing": "honey wine beats grape wine"},
)

# --- Move banks --------------------------------------------------------------
# Bank entries take {slots} from the topic card. Tone is neutral enough for
# either sender; style decides *which* moves a side makes, not the wording.

BANKS: Dict[str, Tuple[str, ...]] = {
    "opener": (
        "hey! how's your {day} going?",
        "okay you seem fun. what's the {hobby} story?",
        "your profile said {activity} — that alone earned the match",
        "hey hey. tell me something surprising about you",
        "I have to know: what's your take on {thing}?",
        "hi! your {activity} photo is great, where was that?",
        "so what's the best thing you ate this week?",
        "match number {n} of the day but you seem the most interesting, no pressure",
        "quick question: coffee or cocktails for a first date?",
        "I saw {show} and I need to talk about it with someone",
    ),
    "engaged": (
        "that's actually really cool, how'd you get into {hobby}?",
        "ha! I {activity} too, mostly on {day}s. small world",
        "ok that's a green flag. what else are you into?",
        "love that. I've been meaning to try {place} forever",
        "wait really? I need the full story now",
        "same!! what are the odds. what do you do when you're not doing {hobby}?",
        "you just earned points. my weekend was {activity} and too much {food}",
        "that's the best answer I've gotten on this app, not even close",
        "interesting — most people say the opposite. tell me more",
        "honestly same, {hobby} is my whole personality at this point",
        "no way, I was literally watching {show} last night",
        "I respect that answer even though it's wrong ;)",
    ),
    "short": (
        "haha nice",
        "oh cool",
        "same honestly",
        "lol that's fair",
        "nice!!",
        "haha ok",
        "love it",
        "that's funny",
        "fair enough",
        "haha what",
        "wait really?",
        "oh nice, cool",
        "haha yeah",
        "lmao ok",
    ),
    "low_effort": (
        "lol",
        "nice",
        "yeah",
        "haha",
        "cool cool",
        "k",
        "true",
        "same",
    ),
    "question": (
        "what do you do for work?",
        "how long have you been into {hobby}?",
        "what's your ideal {day} look like?",
        "are you from around here?",
        "what's a place you'd go back to in a heartbeat?",
        "what are you watching lately?",
        "what's your unpopular food opinion?",
        "do you have any pets?",
        "what's your most controversial take on {thing}?",
        "what did you want to be as a kid?",
        "what's on your bucket list?",
        "what's the last thing that made you laugh out loud?",
    ),
    "disclosure": (
        "honestly I've been burned out on work, {hobby} is the thing keeping me sane",
        "I {activity} most weekends, it's kind of my reset button",
        "tbh I moved here two years ago and I'm still building a real friend group",
        "I quit my job last year to figure out what I actually want — scary but right",
        "I used to hate {hobby}, then one friend dragged me along and it stuck",
        "I'm a big feelings person, fair warning. I'd rather say the thing than hint at it",
        "my friends would say I'm the planner of the group. trips run on my spreadsheets",
        "I've watched {show} three times. it's a problem",
    ),
    "tease": (
        "okay bold take, I'll allow it",
        "you're trouble, I can already tell",
        "I knew you'd say {thing}. predictable in the best way",
        "careful, keep this up and I might actually like you",
        "you type like someone who loses arguments about {thing} a lot",
        "confidence! I like it. misguided, but I like it",
        "wow, and here I thought you had taste",
        "that answer was suspiciously good. who wrote it for you?",
    ),
    "agree": (
        "whatever works for you!",
        "I'm easy honestly, whatever sounds fun",
        "haha true true",
        "no totally, same page",
        "yeah you're probably right",
        "fair, I'll go with your pick",
        "honestly happy either way",
        "sounds good to me!",
    ),
    "vulnerable": (
        "tbh my last relationship ended kind of badly, so I'm going slower this time",
        "honestly the apps make me anxious but here I am anyway",
        "can I be real? I've had a rough couple months and this convo is a nice break",
        "I overthink everything, including this message",
        "part of me is always waiting for people to lose interest, working on it",
        "I feel like I overshare early. like right now. see?",
        "my ex hated that I did {hobby} so it's kind of reclaiming it for me",
    ),
    "fade": (
        "sorry been swamped lately",
        "ha yeah",
        "oh nice",
        "just saw this, busy week",
        "lol",
        "yeah for sure",
        "haha true",
        "sorry quiet today, lots going on",
    ),
    "apology": (
        "sorry for the double text lol",
        "ok last message I promise",
        "and no pressure to reply fast or anything!",
        "wait one more thing",
        "ignore my spam, I type as I think",
    ),
    "plan_propose": (
        "this is fun — want to grab {food} sometime this week?",
        "we should check out {place}, {day} maybe?",
        "okay I'm enjoying this. drinks {day}?",
        "want to do {activity} together sometime? I'll teach you",
        "let's take this offline — {food} at {place}?",
        "you seem cool in person energy. coffee this {day}?",
    ),
    "plan_negotiate": (
        "{day} could work! afternoon or evening?",
        "I can do {day} after work, like 7?",
        "either works for me, you pick",
        "hmm {day} is busy for me, what about the next one?",
        "deal, as long as {food} is involved",
        "sold. early evening?",
    ),
    "plan_confirm": (
        "{day} at {place} it is. I'll send the pin",
        "locked in! see you {day}",
        "it's a date then — {day}, {place}",
        "perfect, {day} evening. looking forward to it",
        "yes! putting it in the calendar now",
        "done deal. don't be late ;)",
    ),
    "contact_swap": (
        "let's move off the app, I'll text you my number",
        "want to trade numbers? easier than this",
        "I'll dm you my number so we don't lose the thread",
        "let's swap numbers, this app's notifications are a mess",
        "text me instead? I'll send you my number",
    ),
    "warm_close": (
        "this was fun, talk soon",
        "can't wait honestly",
        "you're easy to talk to",
        "glad we matched",
        "okay I have to run but this was great",
        "tell your {hobby} buddies you met someone cool",
    ),
}

# --- Style -> move weights ---------------------------------------------------
# How the SELF writer picks moves; the match stays a reactive baseline.

SELF_MOVE_WEIGHTS: Dict[str, Dict[str, float]] = {
    "eager": {"engaged": 0.4, "question": 0.2, "disclosure": 0.2, "tease": 0.1, "apology": 0.05, "short": 0.05},
    "dry": {"short": 0.45, "low_effort": 0.25, "engaged": 0.25, "question": 0.05},
    "interview": {"question": 0.75, "engaged": 0.15, "disclosure": 0.1},
    "double_texter": {"engaged": 0.35, "question": 0.25, "apology": 0.15, "disclosure": 0.15, "tease": 0.1},
    "slow_burn": {"engaged": 0.35, "tease": 0.3, "short": 0.25, "question": 0.1},
    "flirt": {"tease": 0.45, "engaged": 0.3, "question": 0.15, "short": 0.1},
    "people_pleaser": {"agree": 0.45, "engaged": 0.3, "question": 0.15, "short": 0.1},
    "vulnerable_early": {"vulnerable": 0.4, "disclosure": 0.25, "engaged": 0.25, "question": 0.1},
}

DEFAULT_SELF_WEIGHTS = {"engaged": 0.4, "question": 0.25, "disclosure": 0.2, "short": 0.15}

MATCH_MOVE_WEIGHTS = {"engaged": 0.45, "question": 0.25, "short": 0.2, "tease": 0.1}
MATCH_FADE_WEIGHTS = {"fade": 0.45, "short": 0.3, "low_effort": 0.25}

DOUBLE_TEXT_PROB = 0.45  # extra self sends for double_texter
NOISE = ("lol", "haha", "anyway", "tbf", "ngl", "fr", "tbh")


def _pick(weights: Dict[str, float], rng: random.Random) -> str:
    moves = list(weights)
    return rng.choices(moves, weights=[weights[m] for m in moves], k=1)[0]


def _body(move: str, topic: Dict[str, str], rng: random.Random) -> str:
    text = rng.choice(BANKS[move]).format(**topic)
    if rng.random() < 0.12:
        text = f"{text} {rng.choice(NOISE)}"
    return text


def _self_move(spec: GenSpec, rng: random.Random) -> str:
    return _pick(SELF_MOVE_WEIGHTS.get(spec.style_key, DEFAULT_SELF_WEIGHTS), rng)


def _compose(spec: GenSpec, rng: random.Random, n_normal: int, match_weights: Dict[str, float]) -> List[Dict[str, str]]:
    """Alternate senders through the normal phase, honoring style behaviors.

    self goes first. ``double_texter`` interjects extra self sends; the match
    picks from ``match_weights`` (engaged or fading)."""
    messages: List[Dict[str, str]] = []
    sender = "self"
    while len(messages) < n_normal:
        if sender == "self":
            messages.append({"sender": "self", "move": _self_move(spec, rng)})
            if spec.style_key == "double_texter" and rng.random() < DOUBLE_TEXT_PROB:
                messages.append({"sender": "self", "move": _self_move(spec, rng)})
                if rng.random() < 0.3:
                    messages.append({"sender": "self", "move": "apology"})
        else:
            messages.append({"sender": "match", "move": _pick(match_weights, rng)})
        sender = "match" if sender == "self" else "self"
    messages = messages[:n_normal]
    if spec.style_key == "double_texter" and not any(
        messages[i]["sender"] == messages[i + 1]["sender"] == "self" for i in range(len(messages) - 1)
    ):
        # The style label means the behavior is present; force a run when
        # the dice never produced one so the corpus stays honest.
        idx = next((i for i, m in enumerate(messages) if m["sender"] == "self"), None)
        if idx is not None:
            messages.insert(idx + 1, {"sender": "self", "move": _self_move(spec, rng)})
    return messages


def _ghost_tail(spec: GenSpec, rng: random.Random) -> List[Dict[str, str]]:
    """Final unanswered self sends for a ghosted ending."""
    tail = [{"sender": "self", "move": _self_move(spec, rng)}]
    if rng.random() < 0.4:
        tail.append({"sender": "self", "move": "apology" if spec.style_key == "double_texter" else "short"})
    return tail


def _closing_moves(spec: GenSpec, rng: random.Random) -> List[Dict[str, str]]:
    """The outcome arc appended after the normal phase."""
    if spec.outcome == "ghosted":
        return _ghost_tail(spec, rng)
    if spec.outcome == "kept_talking":
        return [{"sender": "match", "move": _pick(MATCH_MOVE_WEIGHTS, rng)}]
    if spec.outcome == "number_exchanged":
        proposer = "self" if rng.random() < 0.6 else "match"
        other = "match" if proposer == "self" else "self"
        tail = [
            {"sender": proposer, "move": "contact_swap"},
            {"sender": other, "move": rng.choice(["engaged", "agree", "warm_close"])},
        ]
        if rng.random() < 0.5:
            tail.append({"sender": proposer, "move": "warm_close"})
        return tail
    # date_set
    proposer = "self" if rng.random() < 0.6 else "match"
    other = "match" if proposer == "self" else "self"
    tail = [
        {"sender": proposer, "move": "plan_propose"},
        {"sender": other, "move": "plan_negotiate"},
        {"sender": proposer, "move": "plan_confirm"},
    ]
    if rng.random() < 0.5:
        tail.append({"sender": other, "move": "warm_close"})
    return tail


def _topic(spec: GenSpec, rng: random.Random) -> Dict[str, str]:
    topic = dict(rng.choice(TOPICS))
    topic["n"] = str(rng.randrange(1, 20))
    if spec.persona and spec.persona.profile:
        bio = spec.persona.profile.get("bio") or ""
        if bio:
            topic["activity"] = rng.choice([topic["activity"], bio.split(",")[0].strip()])
    return topic


def conversation_row(spec: GenSpec) -> Dict[str, Any]:
    """Compose one schema row deterministically from ``spec``.

    The conversation is split into an opening (opener + first reply), a
    normal middle (move-weighted by self style and match energy), and an
    outcome tail. Ghosted arcs fade the match's move weights through the
    last third before the unanswered tail.
    """
    rng = random.Random(spec.seed)
    topic = _topic(spec, rng)
    target = rng.randint(spec.min_messages, spec.max_messages)

    opening = [
        {"sender": "self", "move": "opener"},
        {"sender": "match", "move": "engaged"},
    ]
    closing = _closing_moves(spec, rng)
    n_normal = max(2, target - len(opening) - len(closing))

    if spec.outcome == "ghosted":
        # Last third of the normal phase: the match cools off before silence.
        n_fade = max(1, n_normal // 3)
        normal = _compose(spec, rng, n_normal - n_fade, MATCH_MOVE_WEIGHTS)
        normal += _compose(spec, rng, n_fade, MATCH_FADE_WEIGHTS)
    else:
        normal = _compose(spec, rng, n_normal, MATCH_MOVE_WEIGHTS)

    skeleton = opening + normal + closing
    messages = [{"sender": m["sender"], "body": _body(m["move"], topic, rng)} for m in skeleton]
    stamped = stamp_timestamps(messages, rng)

    row: Dict[str, Any] = {
        "conversation_id": spec.conversation_id,
        "user_id": spec.user_id,
        "platform": spec.platform,
        "consented": True,
        "source": "synthetic",
        "outcome": spec.outcome,
        "reply_received": reply_received(messages),
        "messages": stamped,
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
