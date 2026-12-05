"""Hybrid judge scorer: the generative adapter writes, the regression head scores.

The judge adapter authors a contract-complete analysis but its
``engagement_score`` values trail the dedicated regression head's agreement
with human labels (see ``scripts/eval_judge.py`` vs ``train.py`` metrics).
Composition keeps each model on the part it is best at: ``JudgeScorer``
produces every field, then each ``chunk()`` window's score is replaced by the
``TrainedScorer`` head's prediction on the same transcript text it was
trained on. Windows with no customer messages keep the neutral 0.5, matching
the head's own contract.
"""

from __future__ import annotations

import statistics
from typing import List

from ..config import Settings
from ..schemas import AnalyzeRequest, AnalyzeResponse
from .base import Scorer, chunk, clamp, transcript
from .heuristic import review_self_messages
from .judge import JudgeScorer
from .trained import TrainedScorer


class HybridJudgeScorer(Scorer):
    """JudgeScorer's contract and prose; TrainedScorer's engagement numbers."""

    def __init__(self, settings: Settings) -> None:
        self.settings = settings
        self.judge = JudgeScorer(settings)
        self.head = TrainedScorer(settings)
        self.version = f"hybrid-{self.judge.model_dir.name}+head-{self.head.model_dir.name}"

    def _head_scores(self, request: AnalyzeRequest) -> tuple[dict[tuple[int, int], float], List[float]]:
        """Per-window head predictions plus the scored-window values for the overall.

        Windows with no customer messages get the neutral 0.5 but, as in
        ``TrainedScorer``, do not count toward the overall score.
        """
        reviews = review_self_messages(request.messages)
        by_position = {r.message.position: r for r in reviews}
        windows = [
            (start, end, window, [by_position[m.position] for m in window if m.position in by_position])
            for start, end, window in chunk(request.messages, self.settings.segment_size)
        ]
        scored_windows = [window for _, _, window, window_reviews in windows if window_reviews]
        predictions: List[float] = (
            self.head._predict([transcript(window, meta=True) for window in scored_windows])
            if scored_windows
            else []
        )
        scores = iter(predictions)
        by_boundary = {}
        scored_values = []
        for start, end, _, window_reviews in windows:
            if window_reviews:
                score = clamp(next(scores))
                scored_values.append(score)
            else:
                score = 0.5
            by_boundary[(start, end)] = score
        return by_boundary, scored_values

    async def analyze(self, request: AnalyzeRequest) -> AnalyzeResponse:
        self.head._load()  # missing head checkpoint is a loud misconfiguration
        response = await self.judge.analyze(request)
        head_scores, scored_values = self._head_scores(request)

        segments = [
            s.model_copy(
                update={
                    "engagement_score": head_scores.get(
                        (s.start_position, s.end_position), s.engagement_score
                    )
                }
            )
            for s in response.segments
        ]
        overall_score = clamp(statistics.fmean(scored_values)) if scored_values else 0.5
        overall = response.overall.model_copy(update={"engagement_score": overall_score})
        return response.model_copy(
            update={
                "segments": segments,
                "overall": overall,
                "model_version": f"{self.version}+{response.model_version}",
            }
        )
