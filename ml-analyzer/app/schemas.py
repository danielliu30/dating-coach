"""Wire schemas for the analyzer.

These types are the public API contract of this service. Every scoring backend
(LLM prompt v1, future fine-tuned model) must produce an ``AnalyzeResponse``,
so the Go backend never changes when the model behind it does.
"""

from __future__ import annotations

from typing import Annotated, Any, ClassVar, Dict, List, Literal, Optional

from pydantic import BaseModel, ConfigDict, Field, field_validator, model_validator

from .coaching import pillar_by_key, pillars_by_keys

Sender = Literal["self", "match"]
SegmentLabel = Literal["engaging", "neutral", "flat"]


class Message(BaseModel):
    position: int = Field(ge=0, description="0-based index of the message in the conversation")
    sender: Sender
    body: str = Field(min_length=1, max_length=4000)
    sent_at: Optional[str] = None


# Labels for the backend's users.dating_styles / phases_* vocabularies. Keys
# outside these tables are still accepted and rendered from the key itself, so
# a vocabulary added on the backend never fails a request here.
DATING_STYLE_LABELS = {
    "in_person": "in person",
    "tinder": "Tinder",
    "hinge": "Hinge",
    "bumble": "Bumble",
    "coffee_meets_bagel": "Coffee Meets Bagel",
    "match": "Match",
    "okcupid": "OkCupid",
    "feeld": "Feeld",
    "speed_dating": "speed dating",
    "friends_intro": "introductions through friends",
}
DATING_PHASE_LABELS = {
    "opening": "opening lines",
    "first_messages": "the first messages",
    "building_rapport": "building rapport",
    "flirting": "flirting",
    "asking_out": "asking them out",
    "first_date": "first dates",
    "follow_up": "following up after a date",
    "defining_relationship": "defining the relationship",
}


def profile_label(key: str, labels: dict[str, str]) -> str:
    """Human-readable label for a profile vocabulary key, falling back to the key with spaces."""
    return labels.get(key, key.replace("_", " "))


class ProfilePrompt(BaseModel):
    """One dating-app prompt the customer answered on their own profile."""

    prompt: str = Field(default="", max_length=200)
    answer: str = Field(min_length=1, max_length=1000)


class UserProfile(BaseModel):
    """The customer's own dating profile, as context for their goals; never used to judge whom they date.

    The list fields carry the backend's vocabulary keys (``DATING_STYLE_LABELS``,
    ``DATING_PHASE_LABELS``), normalised to stripped, lowercased, deduplicated
    keys. Every field is optional; an empty profile is the same as none.
    """

    dating_styles: List[str] = Field(default_factory=list, max_length=20, description="Where the customer meets people")
    phases_strong: List[str] = Field(
        default_factory=list, max_length=20, description="Dating phases the customer feels strong in"
    )
    phases_working_on: List[str] = Field(
        default_factory=list, max_length=20, description="Dating phases the customer is working on"
    )
    bio: Optional[str] = Field(default=None, max_length=2000, description="Free-text bio from the customer's profile")
    prompts: List[ProfilePrompt] = Field(default_factory=list, max_length=10)

    @field_validator("dating_styles", "phases_strong", "phases_working_on", mode="before")
    @classmethod
    def _normalise_keys(cls, value: Any) -> Any:
        """Strip, lowercase and deduplicate keys in order, dropping blanks."""
        if not isinstance(value, list) or not all(isinstance(key, str) for key in value):
            return value
        keys: List[str] = []
        for key in value:
            key = key.strip().lower()[:64]
            if key and key not in keys:
                keys.append(key)
        return keys

    def is_empty(self) -> bool:
        """True when no field carries anything, so callers can treat it as absent."""
        return not (
            self.dating_styles
            or self.phases_strong
            or self.phases_working_on
            or (self.bio and self.bio.strip())
            or self.prompts
        )


class SimilarConversation(BaseModel):
    """One of the owner's own past conversations retrieved as similar to the one being scored."""

    conversation_id: str = Field(max_length=64)
    content: str = Field(min_length=1, max_length=2000)


class Rep(BaseModel):
    """Assigned practice on the client's own behaviour - a drill, never a draft.

    ``constraint`` states the behavioural bound in agency-safe terms ("one question
    max per message, next 3 sends"): it limits what the client does, never what
    they say. ``status`` moves assigned -> in_progress -> met|lapsed as later
    analyses verify it; transitions are computed, not model output.
    """

    pattern: str = Field(max_length=500)
    constraint: str = Field(max_length=500)
    verify_positions: int = Field(default=3, ge=1, le=50)
    status: Literal["assigned", "in_progress", "met", "lapsed"] = "assigned"


class CoachingState(BaseModel):
    """The client's coaching memory, digested by the worker from persisted profile_evidence.

    Distinct from ``similar_conversations``, which is transcript memory: this is what the
    client has already been told about themselves. ``open_patterns`` lists patterns already
    flagged, so scorers can call a recurrence a recurrence instead of rediscovering it.
    """

    open_patterns: List[str] = Field(default_factory=list, max_length=20)
    focus_areas: List[str] = Field(default_factory=list)
    last_assessed_at: Optional[str] = Field(default=None, max_length=40)
    trend: Optional[Dict[str, Literal["improving", "stable", "worsening"]]] = None
    open_reps: List[Rep] = Field(default_factory=list, max_length=10)
    prior_goal_scores: Dict[str, float] = Field(
        default_factory=dict,
        max_length=10,
        description="Latest goal score per focus pillar across past analyses; powers the per-pillar arc",
    )

    @field_validator("prior_goal_scores", mode="before")
    @classmethod
    def _pillar_scores(cls, value: Any) -> Any:
        if not isinstance(value, dict):
            return value
        return {
            pillar.key: min(max(float(v), 0.0), 1.0)
            for key, v in value.items()
            if isinstance(v, (int, float)) and not isinstance(v, bool) and v == v
            and (pillar := pillar_by_key(str(key))) is not None
        }

    @field_validator("focus_areas", "open_patterns", mode="before")
    @classmethod
    def _bounded_strings(cls, value: Any) -> Any:
        if not isinstance(value, list):
            return value
        return [str(v)[:500] for v in value]

    @field_validator("focus_areas", mode="before")
    @classmethod
    def _known_pillars(cls, value: Any) -> Any:
        if not isinstance(value, list) or not all(isinstance(key, str) for key in value):
            return value
        return [p.key for p in pillars_by_keys(value)]

class AnalyzeRequest(BaseModel):
    conversation_id: str
    platform: str = "unknown"
    match_name: Optional[str] = None
    messages: List[Message] = Field(min_length=1, max_length=500)
    preferences: Optional[str] = Field(
        default=None,
        max_length=2000,
        description="Free text: what the customer is looking for, so feedback can be tailored to it",
    )
    prior_state: Optional[CoachingState] = Field(
        default=None,
        description="Coaching memory digested from persisted profile_evidence; absent or empty means a first assessment",
    )
    force_backend: Optional[Literal["heuristic"]] = Field(
        default=None,
        description="Route override: force the deterministic heuristic scorer; used by the caller's cost breaker when the LLM budget is spent",
    )
    focus_areas: List[str] = Field(
        default_factory=list,
        description=(
            "Coaching-brain pillar keys the customer wants to improve on (see PILLAR_KEYS); "
            "the response carries at most one overall.goal_scores entry per area. Distinct from preferences."
        ),
    )
    profile: Optional[UserProfile] = Field(
        default=None,
        description="The customer's own dating profile; absent or empty leaves the analysis untailored to it",
    )
    similar_conversations: List[SimilarConversation] = Field(
        default_factory=list,
        max_length=8,
        description="The owner's most-similar past conversations (retrieval context for scoring); absent or empty means untailored",
    )

    @field_validator("focus_areas", mode="before")
    @classmethod
    def _known_pillars(cls, value: Any) -> Any:
        """Normalise and deduplicate known keys; at most one entry per pillar remains."""
        if not isinstance(value, list) or not all(isinstance(key, str) for key in value):
            return value
        return [p.key for p in pillars_by_keys(value)]

    # Hard bounds: 500 messages x 4000 chars is ~2 MB of prompt input, so the
    # per-field caps alone leave a huge cost/abuse surface. Total transcript is
    # capped at ~37k tokens and positions must be distinct so padding via
    # replayed positions is impossible. Mirrors the backend's
    # maxTranscriptLength.
    MAX_TRANSCRIPT_CHARS: ClassVar[int] = 150_000

    @model_validator(mode="after")
    def _transcript_within_limits(self) -> "AnalyzeRequest":
        if sum(len(m.body) for m in self.messages) > self.MAX_TRANSCRIPT_CHARS:
            raise ValueError(f"transcript exceeds {self.MAX_TRANSCRIPT_CHARS} characters")
        positions = [m.position for m in self.messages]
        if len(set(positions)) != len(positions):
            raise ValueError("message positions must be distinct")
        return self


class Segment(BaseModel):
    start_position: int = Field(ge=0)
    end_position: int = Field(ge=0)
    engagement_score: float = Field(ge=0.0, le=1.0)
    label: SegmentLabel = "neutral"
    comment: str = ""


class GoalScore(BaseModel):
    """A requested pillar's score and agency-safe comment on the customer's messages."""

    goal: str
    score: float = Field(ge=0.0, le=1.0)
    comment: str = Field(default="", max_length=500)
    prior_score: Optional[float] = Field(
        default=None, ge=0.0, le=1.0,
        description="This pillar's score in the client's latest prior analysis, when one exists",
    )
    trend: Optional[Literal["improving", "stable", "declining"]] = Field(
        default=None,
        description="Score movement vs prior_score within a 0.1 epsilon; computed, never model output",
    )

    @field_validator("goal")
    @classmethod
    def _known_pillar(cls, value: str) -> str:
        """Normalise a known pillar key; reject unknown keys."""
        return pillars_by_keys([value])[0].key


ProfileLevel = Literal["unknown", "not_applicable", "strong", "needs_coaching"]
ProfileIssue = Literal["repeated_ignored_constraint"]


class ProfileObservation(BaseModel):
    model_config = ConfigDict(extra="forbid")

    level: ProfileLevel = "unknown"
    self_positions: List[int] = Field(default_factory=list, max_length=6)
    issue: Optional[ProfileIssue] = None

    @model_validator(mode="after")
    def _require_evidence(self) -> "ProfileObservation":
        assessed = self.level in ("strong", "needs_coaching")
        if assessed != bool(self.self_positions):
            raise ValueError("only assessed observations require message positions")
        if self.self_positions != sorted(set(self.self_positions)) or any(p < 0 for p in self.self_positions):
            raise ValueError("positions must be distinct, non-negative and ordered")
        if (self.level == "needs_coaching") != (self.issue is not None):
            raise ValueError("a coaching need requires an issue code, and only coaching needs may have one")
        return self


class ProfileEvidence(BaseModel):
    """Observations about one conversation, not a score of the person."""

    model_config = ConfigDict(extra="forbid")

    rubric_version: Literal["profile-v1"] = "profile-v1"
    coverage: Literal["insufficient", "eligible"]
    feedback_needed: ProfileObservation = Field(default_factory=ProfileObservation)
    self_correction: ProfileObservation = Field(default_factory=ProfileObservation)
    engagement: ProfileObservation = Field(default_factory=ProfileObservation)
    clarity_of_approach: ProfileObservation = Field(default_factory=ProfileObservation)

    @model_validator(mode="after")
    def _check_coverage(self) -> "ProfileEvidence":
        core = (self.feedback_needed, self.engagement, self.clarity_of_approach)
        if any(o.level == "not_applicable" for o in core):
            raise ValueError("only self-correction can be not applicable")
        if self.coverage == "insufficient" and any(o.level != "unknown" for o in (*core, self.self_correction)):
            raise ValueError("insufficient conversations cannot supply assessed observations")
        return self


ProbeKind = Literal["pattern-probe", "want-check", "before-you-send", "feeling-surface"]


class Probe(BaseModel):
    """A typed open-ended coaching question, anchored to the client's own messages.

    ``kind`` says what thinking the question provokes; ``anchor_positions`` cites
    the client messages it grew from (0-based, like ``Message.position``). The
    text is a question, never a drafted reply - ``enforce_agency`` checks that
    on generative backends and the heuristic's are authored that way.
    """

    kind: ProbeKind
    text: str = Field(min_length=1, max_length=500)
    anchor_positions: List[int] = Field(default_factory=list, max_length=6)

    @model_validator(mode="after")
    def _ordered_positions(self) -> "Probe":
        if self.anchor_positions != sorted(set(self.anchor_positions)) or any(
            p < 0 for p in self.anchor_positions
        ):
            raise ValueError("positions must be distinct, non-negative and ordered")
        return self
ReferralReason = Literal[
    "beyond_text_feedback",
    "repeated_ignored_constraint",
    "feelings_not_messages",
    "stalled_trajectory",
]


class CoachReferral(BaseModel):
    """Structured handoff to a human coach, per the SUPPORT pillar.

    Present only when recommended - the app renders the booking path and the
    coach receives ``summary_for_coach`` as session prep. ``recommended`` stays
    in the model so a judgment-based scorer can later return explicit
    non-recommendations; ``feelings_not_messages`` and ``beyond_text_feedback``
    are reserved for that judgment path (v1 computes only the deterministic
    triggers).
    """

    recommended: bool
    reason: ReferralReason
    summary_for_coach: str = Field(
        max_length=1000,
        description="Evidence packet for the human coach: cited patterns and observations, never drafted replies",
    )


class Overall(BaseModel):
    """Conversation-level verdict on the customer's own messages.

    ``reflection_questions`` and ``patterns`` turn the analysis inward: open,
    non-directive questions the customer can sit with ("did I like them?") and
    recurring behaviour named as an observation to reflect on. Neither ever
    contains a drafted reply. Both default to empty so existing clients are
    unaffected. ``goal_scores`` includes only requested areas with a signal.
    """

    engagement_score: float = Field(ge=0.0, le=1.0)
    summary: str = ""
    strengths: List[str] = Field(default_factory=list)
    improvements: List[str] = Field(default_factory=list)
    patterns: List[str] = Field(
        default_factory=list,
        description="Recurring behaviour across the customer's messages and the principle behind it; never a drafted reply",
    )
    reflection_questions: List[str] = Field(
        default_factory=list,
        description="Open questions that prompt the customer to self-diagnose; never a drafted reply",
    )
    probes: List[Probe] = Field(
        default_factory=list,
        max_length=8,
        description="Typed open-ended coaching questions; the structured successor to reflection_questions, kept in parallel until clients migrate",
    )
    goal_scores: List[GoalScore] = Field(
        default_factory=list,
        description="One score per requested focus area, in PILLARS order; empty when no focus areas were requested",
    )
    profile_evidence: Optional[ProfileEvidence] = None
    trajectory: Dict[str, Literal["improving", "stable", "recurring", "resolved"]] = Field(
        default_factory=dict,
        description="Per prior open_pattern: recurring when it appears again, resolved when it does not; computed from fingerprints, not model output",
    )
    reps: List[Rep] = Field(
        default_factory=list,
        description="Assigned drills and verification results: newly assigned, still-open, met and lapsed reps from this analysis",
    )
    coach_referral: Optional[CoachReferral] = Field(
        default=None,
        description="Structured handoff to a human coach; present only when a SUPPORT-pillar trigger fires; computed post-scoring, not model output",
    )


class TokenUsage(BaseModel):
    """Tokens the completion cost, so the caller can meter spend.

    ``provider`` means the numbers came from the provider's usage block;
    ``estimated`` means they were derived from payload sizes (4 chars/token)
    because the provider did not report them.
    """

    prompt_tokens: int = Field(ge=0)
    completion_tokens: int = Field(ge=0)
    source: Literal["provider", "estimated"]


class ProbeRequest(BaseModel):
    """A pre-send coaching check: the thread so far plus the client's draft.

    The response is open-ended questions only - there is deliberately no
    suggested-text field anywhere in this contract: the client always writes
    their own messages (AGENCY pillar), the probe just makes sure they
    cannot not-think before sending.
    """

    thread: List[Message] = Field(
        default_factory=list,
        max_length=50,
        description="The conversation so far, for context; may be empty for a first message",
    )
    draft: str = Field(
        min_length=1,
        max_length=4000,
        description="The client's unsent message; probed, never rewritten",
    )
    match_name: Optional[str] = Field(default=None, max_length=100)
    goal: Optional[str] = Field(
        default=None,
        max_length=2000,
        description="Free text: what the client wants this conversation to achieve, so probes can be aimed at it",
    )

    # Same guards as AnalyzeRequest: context is bounded and positions distinct
    # so replayed padding is impossible.
    MAX_THREAD_CHARS: ClassVar[int] = 20_000

    @model_validator(mode="after")
    def _thread_within_limits(self) -> "ProbeRequest":
        if sum(len(m.body) for m in self.thread) > self.MAX_THREAD_CHARS:
            raise ValueError(f"thread exceeds {self.MAX_THREAD_CHARS} characters")
        positions = [m.position for m in self.thread]
        if len(set(positions)) != len(positions):
            raise ValueError("message positions must be distinct")
        return self


class ProbeResponse(BaseModel):
    model_version: str
    probes: List[Probe] = Field(
        default_factory=list,
        max_length=4,
        description="Open questions to sit with before sending; empty means nothing worth pausing on",
    )


class AnalyzeResponse(BaseModel):
    model_version: str
    segments: List[Segment] = Field(default_factory=list)
    overall: Overall
    token_usage: Optional[TokenUsage] = Field(
        default=None,
        description="Cost of the completion when a paid backend answered; absent on heuristic/fallback paths",
    )


class ImageRef(BaseModel):
    """One profile photo, supplied inline (``base64``) or by ``url``; exactly one must be set."""

    # URL images are fetched by the LLM provider rather than this service, so
    # the scheme is pinned to https: file://, plaintext http and other
    # non-https URLs must never reach a provider (pentest pt-abuse).
    url: Optional[str] = Field(default=None, max_length=2000, pattern=r"^https://")
    # ~4 MiB decoded is ample for a profile photo; the cap keeps a 10-image
    # request bounded instead of admitting arbitrary payloads.
    base64: Optional[str] = Field(
        default=None, max_length=5_600_000, description="Raw base64 payload without a data: prefix"
    )
    media_type: str = Field(default="image/jpeg", pattern=r"^image/(jpeg|png|webp|gif)$")

    @model_validator(mode="after")
    def _exactly_one_source(self) -> "ImageRef":
        if bool(self.url) == bool(self.base64):
            raise ValueError("exactly one of url or base64 must be set")
        return self


class ImageAnalyzeRequest(BaseModel):
    images: List[ImageRef] = Field(min_length=1, max_length=10)
    preferences: Optional[str] = Field(
        default=None,
        max_length=2000,
        description="Free text: what the customer is looking for, so feedback can be tailored to it",
    )


class ImageAssessment(BaseModel):
    index: int = Field(ge=0, description="Position of the image in the request")
    clarity_score: float = Field(ge=0.0, le=1.0, description="1.0 = sharp, well lit, well exposed")
    is_clear: bool
    subject_focus_score: float = Field(ge=0.0, le=1.0, description="1.0 = the customer is unmistakably the focal point")
    is_customer_focal_point: bool
    feedback: str = ""


class ImageOverall(BaseModel):
    summary: str = ""
    strengths: List[str] = Field(default_factory=list)
    improvements: List[str] = Field(default_factory=list)


class ImageAnalyzeResponse(BaseModel):
    model_version: str
    images: List[ImageAssessment] = Field(default_factory=list)
    overall: ImageOverall


class ChatTranscribeRequest(BaseModel):
    """Screenshots of a dating-app chat to read back into transcript messages."""

    images: List[ImageRef] = Field(min_length=1, max_length=10)
    platform: Optional[str] = Field(
        default=None,
        max_length=100,
        description="Dating app the screenshots came from, e.g. hinge",
    )


class TranscribedMessage(BaseModel):
    """One chat bubble read off a screenshot; ``sender`` uses the analysis vocabulary."""

    sender: Sender
    body: str = Field(min_length=1, max_length=4000)


class ChatTranscribeResponse(BaseModel):
    model_version: str
    messages: List[TranscribedMessage] = Field(default_factory=list)
    note: Optional[str] = Field(
        default=None, description="One-line caveat from the reader, e.g. which side was taken as the owner"
    )
    warning: Optional[str] = Field(
        default=None, description="Why no messages could be read, when that is the case"
    )


class ReviewComment(BaseModel):
    """One client review of a coach: the private 1-5 score plus the written comment."""

    rating: int = Field(ge=1, le=5)
    comment: str = ""


class ReviewSummaryRequest(BaseModel):
    coach_name: str = ""
    reviews: List[ReviewComment] = Field(default_factory=list)


class ReviewSummaryResponse(BaseModel):
    """What the coach page shows instead of a star rating: a recommendation line and named strengths."""

    model_version: str
    recommended: int = Field(ge=0)
    total: int = Field(ge=0)
    summary: str = ""
    strengths: List[str] = Field(default_factory=list)


class EmbedRequest(BaseModel):
    """Texts to embed for the backend's RAG retrieval, bounded for cost/abuse control."""

    inputs: List[Annotated[str, Field(min_length=1, max_length=16000)]] = Field(min_length=1, max_length=32)


class EmbedResponse(BaseModel):
    """One vector per input, in request order; ``dims`` is the shared vector length."""

    model: str
    dims: int = Field(ge=0)
    embeddings: List[List[float]]
