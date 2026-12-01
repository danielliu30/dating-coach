import pytest
from pydantic import ValidationError

from app.schemas import Message, ProbeRequest


def test_probe_request_defaults() -> None:
    req = ProbeRequest(draft="want to grab drinks friday?")
    assert req.thread == [] and req.match_name is None and req.goal is None


def test_probe_request_goal_bounds() -> None:
    req = ProbeRequest(draft="hi", goal="get to a first date")
    assert req.goal == "get to a first date"
    with pytest.raises(ValidationError):
        ProbeRequest(draft="hi", goal="x" * 2001)


def test_probe_request_rejects_empty_and_giant_drafts() -> None:
    with pytest.raises(ValidationError):
        ProbeRequest(draft="")
    with pytest.raises(ValidationError):
        ProbeRequest(draft="x" * 4001)


def test_probe_request_bounds_thread() -> None:
    messages = [Message(position=i, sender="self", body="x" * 1000) for i in range(25)]
    with pytest.raises(ValidationError):
        ProbeRequest(draft="hi", thread=messages)
    dup = [Message(position=0, sender="self", body="a"), Message(position=0, sender="match", body="b")]
    with pytest.raises(ValidationError):
        ProbeRequest(draft="hi", thread=dup)
