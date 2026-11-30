"""Chat-screenshot track: read dating-app screenshots back into transcript messages.

Mirrors the image track: ``LLMChatTranscriber`` prompts a vision-capable model
and degrades to ``HeuristicChatTranscriber`` on any failure; the heuristic is
also what runs when no ``LLM_API_KEY`` is configured. There is no offline OCR,
so the heuristic cannot read pixels at all - it returns no messages and a
warning the app can show, keeping the endpoint honest instead of inventing a
transcript.
"""

from __future__ import annotations

import json
import logging
from abc import ABC, abstractmethod
from typing import Any, Dict, List

import httpx

from ..config import Settings
from ..schemas import ChatTranscribeRequest, ChatTranscribeResponse, TranscribedMessage
from .base import UNTRUSTED_NOTE, untrusted
from .image import _anthropic_source, _openai_image_url
from .llm import _strip_fences

logger = logging.getLogger(__name__)

# Matches the backend's submit limits so a transcribed transcript is always
# acceptable to POST /analysis/conversations without trimming.
MAX_MESSAGES = 500
MAX_BODY_LENGTH = 4000

NO_MESSAGES_WARNING = (
    "No chat messages could be read from the image(s); try a clearer screenshot or paste the transcript."
)

CHAT_TRANSCRIBE_SYSTEM_PROMPT = """You are transcribing screenshots of a \
dating-app chat into plain messages.

The images are screenshots of a conversation between two people. One side is \
the account owner - the person whose phone took the screenshots. In most \
dating apps the owner's messages are the outgoing bubbles: right-aligned, \
accented or coloured differently from the match's. Use that layout to decide; \
when it is genuinely ambiguous, pick the more likely side and say so in "note".

Return STRICT JSON only, no prose, with this shape:
{
  "messages": [
    {"sender": "self"|"match", "body": "the message text"}
  ],
  "note": "optional one-line caveat, e.g. which side you treated as the owner"
}

Rules:
- "self" is the account owner, "match" is the other person.
- Return messages in the order they appear, top to bottom across all images.
- Reproduce the text faithfully but omit timestamps, read receipts, typing \
indicators and UI chrome; keep names only when they are part of the bubble.
- If part of a message is cut off, transcribe what is visible.
- If no chat messages are visible, return an empty list.
- Never mention that you are an AI.
""" + UNTRUSTED_NOTE


class ChatTranscriber(ABC):
    """Interface every transcription backend implements, analogous to ``ImageScorer``."""

    version: str

    @abstractmethod
    async def transcribe(self, request: ChatTranscribeRequest) -> ChatTranscribeResponse:
        """Read the chat messages visible in ``request``'s images."""


class HeuristicChatTranscriber(ChatTranscriber):
    """Offline placeholder: without a vision model no pixels can be read.

    Returns an empty transcript with ``NO_MESSAGES_WARNING`` so callers can
    tell "nothing read" apart from "nothing there" and fall back to paste.
    """

    version = "chat-transcribe-heuristic-v1"

    async def transcribe(self, request: ChatTranscribeRequest) -> ChatTranscribeResponse:
        return ChatTranscribeResponse(
            model_version=self.version,
            messages=[],
            warning=NO_MESSAGES_WARNING,
        )


class LLMChatTranscriber(ChatTranscriber):
    """Vision-LLM transcription; falls back to ``HeuristicChatTranscriber`` on any failure."""

    def __init__(self, settings: Settings) -> None:
        self.settings = settings
        self.version = f"chat-transcribe-llm-{settings.llm_provider}-{settings.llm_model}"
        self._fallback = HeuristicChatTranscriber()

    async def transcribe(self, request: ChatTranscribeRequest) -> ChatTranscribeResponse:
        try:
            raw = await self._complete(request)
            response = self._parse(raw)
        except Exception:  # noqa: BLE001 - degrade instead of failing the request
            logger.exception("llm chat transcription failed, falling back to heuristic transcriber")
            response = await self._fallback.transcribe(request)
            response.model_version = f"{self.version}+fallback:{self._fallback.version}"
            return response
        if not response.messages:
            response.warning = NO_MESSAGES_WARNING
        return response

    def _instructions(self, request: ChatTranscribeRequest) -> str:
        platform = request.platform.strip() if request.platform else "unknown"
        return (
            f"The screenshots are from the dating app: {untrusted(platform)}\n"
            f"There are {len(request.images)} screenshot(s), indexed 0-{len(request.images) - 1}."
        )

    async def _complete(self, request: ChatTranscribeRequest) -> str:
        """Send the screenshots plus instructions to the configured vision model and return its text."""
        provider = self.settings.llm_provider
        async with httpx.AsyncClient(timeout=self.settings.llm_timeout) as client:
            if provider == "anthropic":
                content: List[Dict[str, Any]] = [{"type": "text", "text": self._instructions(request)}]
                for index, image in enumerate(request.images):
                    content.append({"type": "text", "text": f"Screenshot index {index}:"})
                    content.append({"type": "image", "source": _anthropic_source(image)})
                response = await client.post(
                    f"{self.settings.llm_base_url}/messages",
                    headers={
                        "x-api-key": self.settings.llm_api_key,
                        "anthropic-version": "2023-06-01",
                    },
                    json={
                        "model": self.settings.llm_model,
                        "max_tokens": 4000,
                        "system": CHAT_TRANSCRIBE_SYSTEM_PROMPT,
                        "messages": [{"role": "user", "content": content}],
                    },
                )
                response.raise_for_status()
                return response.json()["content"][0]["text"]

            # OpenAI-compatible (OpenAI, Azure-compatible gateways, Ollama, vLLM).
            content = [{"type": "text", "text": self._instructions(request)}]
            for index, image in enumerate(request.images):
                content.append({"type": "text", "text": f"Screenshot index {index}:"})
                content.append({"type": "image_url", "image_url": {"url": _openai_image_url(image)}})
            response = await client.post(
                f"{self.settings.llm_base_url}/chat/completions",
                headers={"Authorization": f"Bearer {self.settings.llm_api_key}"},
                json={
                    "model": self.settings.llm_model,
                    "temperature": 0.2,
                    "response_format": {"type": "json_object"},
                    "messages": [
                        {"role": "system", "content": CHAT_TRANSCRIBE_SYSTEM_PROMPT},
                        {"role": "user", "content": content},
                    ],
                },
            )
            response.raise_for_status()
            return response.json()["choices"][0]["message"]["content"]

    def _parse(self, raw: str) -> ChatTranscribeResponse:
        """Validate the model's JSON; an unknown sender or non-list payload is a failed completion."""
        payload: Dict[str, Any] = json.loads(_strip_fences(raw))
        raw_messages = payload.get("messages")
        if not isinstance(raw_messages, list):
            raise ValueError("llm returned no messages list")
        messages: List[TranscribedMessage] = []
        for item in raw_messages:
            if not isinstance(item, dict):
                raise ValueError("llm returned a non-object message")
            sender = item.get("sender")
            if sender not in ("self", "match"):
                raise ValueError(f"llm returned unknown sender {sender!r}")
            body = str(item.get("body", "")).strip()
            if not body:
                continue
            messages.append(TranscribedMessage(sender=sender, body=body[:MAX_BODY_LENGTH]))
            if len(messages) >= MAX_MESSAGES:
                break
        note = payload.get("note")
        return ChatTranscribeResponse(
            model_version=self.version,
            messages=messages,
            note=str(note)[:300] if note else None,
        )


def build_transcriber(settings: Settings) -> ChatTranscriber:
    """Pick the transcription backend: the vision LLM when a key is configured, otherwise the heuristic."""
    if settings.backend == "heuristic":
        return HeuristicChatTranscriber()
    if not settings.llm_configured:
        logger.warning("ML_BACKEND=%s but LLM_API_KEY is unset; using the heuristic chat transcriber", settings.backend)
        return HeuristicChatTranscriber()
    return LLMChatTranscriber(settings)
