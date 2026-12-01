from app.coaching.probe_gen import before_you_send
from app.schemas import Message, ProbeRequest


def msg(position: int, sender: str, body: str = "hey") -> Message:
    return Message(position=position, sender=sender, body=body)


def test_always_leads_with_pause_question() -> None:
    probes = before_you_send(ProbeRequest(draft="hey, how was your weekend?"))
    assert probes[0].kind == "before-you-send"
    assert "what do you want them to feel" in probes[0].text


def test_short_clean_draft_only_gets_pause() -> None:
    thread = [msg(0, "self"), msg(1, "match")]
    probes = before_you_send(ProbeRequest(draft="want to grab drinks friday?", thread=thread))
    assert len(probes) == 1


def test_long_draft_gets_length_probe() -> None:
    draft = " ".join(["words"] * 70)
    probes = before_you_send(ProbeRequest(draft=draft))
    assert any("long send" in p.text for p in probes)


def test_multi_question_draft_gets_probe() -> None:
    probes = before_you_send(ProbeRequest(draft="how was work? did you see the game? what are you up to?"))
    assert any("which one do you actually want answered" in p.text for p in probes)


def test_unanswered_streak_probe_anchors_thread() -> None:
    thread = [msg(0, "match", "hey"), msg(1, "self"), msg(2, "self")]
    probes = before_you_send(ProbeRequest(draft="and another thing", thread=thread))
    streak = [p for p in probes if "in a row" in p.text]
    assert len(streak) == 1
    assert streak[0].anchor_positions == [1, 2]
    assert "message 3" in streak[0].text


def test_answered_streak_does_not_fire() -> None:
    thread = [msg(0, "self"), msg(1, "match", "ha nice")]
    probes = before_you_send(ProbeRequest(draft="glad you liked it", thread=thread))
    assert not any("in a row" in p.text for p in probes)


def test_goal_adds_want_check_after_pause() -> None:
    probes = before_you_send(ProbeRequest(draft="hey", goal="get to a first date"))
    assert probes[0].kind == "before-you-send"
    assert probes[1].kind == "want-check"
    assert "get to a first date" in probes[1].text


def test_blank_goal_adds_no_probe() -> None:
    probes = before_you_send(ProbeRequest(draft="hey", goal="   \n  "))
    assert all(p.kind != "want-check" for p in probes)


def test_goal_is_flattened_and_bounded() -> None:
    goal = "  line one\nline two\t" + "x" * 500
    probes = before_you_send(ProbeRequest(draft="hey", goal=goal))
    want = next(p for p in probes if p.kind == "want-check")
    assert "\n" not in want.text and "\t" not in want.text
    quoted = want.text.split('"')[1]
    assert len(quoted) == 200


def test_goal_probe_respects_cap() -> None:
    draft = (" ".join(["filler"] * 70)) + "? really?"
    thread = [msg(i, "self") for i in range(5)]
    probes = before_you_send(ProbeRequest(draft=draft, thread=thread, goal="see them again"))
    assert len(probes) <= 4
    assert any(p.kind == "want-check" for p in probes)


def test_cap_trims_draft_probes_before_the_streak_probe() -> None:
    # pause + want-check + length + multi-question + streak = 5 candidates;
    # the anchored streak probe must survive the cap.
    draft = (" ".join(["filler"] * 70)) + "? really? yes?"
    thread = [msg(i, "self") for i in range(5)]
    probes = before_you_send(ProbeRequest(draft=draft, thread=thread, goal="see them again"))
    assert len(probes) == 4
    assert any(p.kind == "want-check" for p in probes)
    assert any("in a row" in p.text for p in probes)
    assert not any("which one do you actually want answered" in p.text for p in probes)


def test_probe_cap() -> None:
    draft = (" ".join(["filler"] * 70)) + "? really?"
    thread = [msg(i, "self") for i in range(5)]
    probes = before_you_send(ProbeRequest(draft=draft, thread=thread))
    assert len(probes) <= 4


def test_probes_contain_no_suggested_text() -> None:
    probes = before_you_send(ProbeRequest(draft="anything at all"))
    for p in probes:
        assert "?" in p.text or "what" in p.text.lower()
