import asyncio
import base64
import json
import struct

import httpx
import pytest
import respx

from app.config import Settings
from app.schemas import ChatTranscribeRequest, ImageRef
from app.scoring.transcribe import (
    CHAT_TRANSCRIBE_SYSTEM_PROMPT,
    NO_MESSAGES_WARNING,
    LLMChatTranscriber,
    build_transcriber,
)


def _settings(provider: str = "openai", **overrides: object) -> Settings:
    """Build vision-LLM settings pointed at a fake base URL for intercepted requests."""
    values = dict(
        backend="llm",
        llm_provider=provider,
        llm_api_key="test-key",
        llm_model="test-model",
        llm_base_url="https://llm.test/v1",
        llm_timeout=5.0,
        model_dir="artifacts/x",
        segment_size=2,
    )
    values.update(overrides)
    return Settings(**values)


def _png_base64(width: int, height: int) -> str:
    """Build a minimal PNG header payload for image-source request assertions."""
    header = b"\x89PNG\r\n\x1a\n"
    return base64.b64encode(header + b"\x00" * 8 + struct.pack(">II", width, height)).decode()


def _request() -> ChatTranscribeRequest:
    """Build a two-image request containing one inline PNG and one URL image."""
    return ChatTranscribeRequest(
        images=[
            ImageRef(base64=_png_base64(800, 600), media_type="image/png"),
            ImageRef(url="https://shots.test/second.png"),
        ],
        platform="hinge",
    )


def _payload() -> dict[str, object]:
    """Return a parsed transcription with an overlong body and an empty entry."""
    return {
        "messages": [
            {"sender": "match", "body": "hey, your prompt made me smile"},
            {"sender": "self", "body": "a" * 4100},
            {"sender": "self", "body": "   "},
            {"sender": "match", "body": "lol which one"},
        ],
        "note": "treated right-side bubbles as the owner",
    }


@pytest.mark.parametrize("provider", ["openai", "anthropic"])
def test_complete_sends_inline_and_url_images(provider: str) -> None:
    """Vision completion encodes inline and URL images in each provider's expected content format."""
    transcriber = LLMChatTranscriber(_settings(provider))
    response_body = (
        {"choices": [{"message": {"content": "{}"}}]}
        if provider == "openai"
        else {"content": [{"type": "text", "text": "{}"}]}
    )
    path = "/chat/completions" if provider == "openai" else "/messages"
    with respx.mock(assert_all_called=True) as mock:
        route = mock.post(f"https://llm.test/v1{path}").mock(return_value=httpx.Response(200, json=response_body))
        assert asyncio.run(transcriber._complete(_request())) == "{}"
    request = route.calls.last.request
    body = json.loads(request.content)
    if provider == "openai":
        assert request.headers["Authorization"] == "Bearer test-key"
        assert body["messages"][0] == {"role": "system", "content": CHAT_TRANSCRIBE_SYSTEM_PROMPT}
        content = body["messages"][1]["content"]
        assert content[0]["text"].startswith("The screenshots are from the dating app:")
        assert "<untrusted_data>hinge</untrusted_data>" in content[0]["text"]
        assert content[1] == {"type": "text", "text": "Screenshot index 0:"}
        assert content[2] == {"type": "image_url", "image_url": {"url": f"data:image/png;base64,{_png_base64(800, 600)}"}}
        assert content[3] == {"type": "text", "text": "Screenshot index 1:"}
        assert content[4] == {"type": "image_url", "image_url": {"url": "https://shots.test/second.png"}}
    else:
        assert request.headers["x-api-key"] == "test-key"
        assert request.headers["anthropic-version"] == "2023-06-01"
        assert body["system"] == CHAT_TRANSCRIBE_SYSTEM_PROMPT
        content = body["messages"][0]["content"]
        assert content[1] == {"type": "text", "text": "Screenshot index 0:"}
        assert content[2] == {
            "type": "image",
            "source": {"type": "base64", "media_type": "image/png", "data": _png_base64(800, 600)},
        }
        assert content[3] == {"type": "text", "text": "Screenshot index 1:"}
        assert content[4] == {"type": "image", "source": {"type": "url", "url": "https://shots.test/second.png"}}


@pytest.mark.parametrize("provider", ["openai", "anthropic"])
def test_transcribe_parses_messages_and_bounds_output(provider: str) -> None:
    """Transcription parses each message in order, drops blank bodies, truncates overlong ones and keeps the note."""
    transcriber = LLMChatTranscriber(_settings(provider))
    raw = json.dumps(_payload())
    response_body = (
        {"choices": [{"message": {"content": raw}}]}
        if provider == "openai"
        else {"content": [{"type": "text", "text": raw}]}
    )
    path = "/chat/completions" if provider == "openai" else "/messages"
    with respx.mock(assert_all_called=True) as mock:
        mock.post(f"https://llm.test/v1{path}").mock(return_value=httpx.Response(200, json=response_body))
        result = asyncio.run(transcriber.transcribe(_request()))
    assert result.model_version == f"chat-transcribe-llm-{provider}-test-model"
    assert [(m.sender, m.body) for m in result.messages] == [
        ("match", "hey, your prompt made me smile"),
        ("self", "a" * 4000),
        ("match", "lol which one"),
    ]
    assert result.note == "treated right-side bubbles as the owner"
    assert result.warning is None


def test_transcribe_warns_when_llm_reads_no_messages() -> None:
    """An empty-but-valid completion still tells the caller nothing was read."""
    transcriber = LLMChatTranscriber(_settings())
    raw = json.dumps({"messages": []})
    with respx.mock(assert_all_called=True) as mock:
        mock.post("https://llm.test/v1/chat/completions").mock(
            return_value=httpx.Response(200, json={"choices": [{"message": {"content": raw}}]})
        )
        result = asyncio.run(transcriber.transcribe(_request()))
    assert result.messages == []
    assert result.warning == NO_MESSAGES_WARNING


@pytest.mark.parametrize(
    "failure",
    [
        pytest.param("bad-sender", id="bad-sender"),
        pytest.param("no-list", id="no-list"),
        pytest.param("not-json", id="not-json"),
        pytest.param("status", id="http-status"),
        pytest.param("timeout", id="timeout"),
    ],
)
def test_transcribe_falls_back_for_parse_and_request_failures(failure: str) -> None:
    """Every failure mode degrades to the heuristic answer: no messages, warning set, fallback model version."""
    transcriber = LLMChatTranscriber(_settings())
    payload = {"messages": [{"sender": "narrator", "body": "hi"}]}
    if failure == "no-list":
        payload = {"messages": "soon"}
    elif failure == "not-json":
        payload = {}
    content = "this is not json"
    if failure in ("no-list", "bad-sender"):
        content = json.dumps(payload)
    response_body = {"choices": [{"message": {"content": content}}]}
    with respx.mock(assert_all_called=True) as mock:
        route = mock.post("https://llm.test/v1/chat/completions")
        if failure == "timeout":
            route.mock(side_effect=httpx.TimeoutException("slow"))
        elif failure == "status":
            route.mock(return_value=httpx.Response(500))
        else:
            route.mock(return_value=httpx.Response(200, json=response_body))
        result = asyncio.run(transcriber.transcribe(_request()))
    assert result.model_version == f"{transcriber.version}+fallback:chat-transcribe-heuristic-v1"
    assert result.messages == []
    assert result.warning == NO_MESSAGES_WARNING


def test_build_transcriber_selects_llm_with_key() -> None:
    """build_transcriber selects LLMChatTranscriber when the LLM backend has an API key."""
    assert isinstance(build_transcriber(_settings()), LLMChatTranscriber)


def test_build_transcriber_heuristic_without_key() -> None:
    """build_transcriber selects the heuristic when no LLM key is configured."""
    assert type(build_transcriber(_settings(llm_api_key=""))) is not LLMChatTranscriber
