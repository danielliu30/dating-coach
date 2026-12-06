# ml-analyzer

FastAPI service with two independent analysis tracks for a dating-app customer.
It is fully decoupled from the Go backend — the only coupling is the HTTP
contract below.

```
POST /analyze          → message track: critique of the customer's own messages
POST /analyze/images   → image track: clarity + focal-point verdict per profile photo
POST /transcribe/chat  → screenshot track: chat screenshots back into transcript messages
POST /summarize/reviews → coach reviews → recommendation line + named strengths (no stars)
GET  /healthz          → status, active backend, model version
```

Both tracks accept an optional `preferences` string — the customer's own words
about what they are looking for — and tailor their feedback to it. The Go
backend fills it from `users.dating_preferences`.

### The coaching brain

The message track's feedback is authored from one canonical, versioned coaching
philosophy in `app/coaching/brain.py`, built on three pillars (the image and
review tracks have their own prompts and are not yet wired to the brain):

- **AGENCY** — the client drives. Their words, decisions and dating life stay
  theirs; self-awareness is what creates agency. Never prescribe who to date,
  keep or drop; never mind-read the match's motives.
- **FEEDBACK** — judge only the client's own behaviour by what it produced
  (no reply / short reply / engaged reply); hint, never draft; name patterns
  and hand back reflection questions; relate it to their stated preferences.
- **SUPPORT** — meet the client where they are; encourage without flattering;
  honest and direct but non-directive; point to a human coach when that is the
  better help.

Each pillar carries a stable lowercase `key` (`agency`, `feedback`,
`support`; `PILLAR_KEYS`) that clients use to name it; look pillars up with
`pillar_by_key` / `pillars_by_keys`. Keys never change once published, even if
a pillar's name or principles are reworded.

The LLM `SYSTEM_PROMPT` is composed from the rendered pillars
(`render_pillars()`), not written by hand, and `BRAIN_VERSION` is appended to
`model_version` together with `AGENCY_VERSION` (e.g.
`llm-openai-gpt-4o+brain-v3+agency-v3`) so every stored result is traceable to
both the philosophy revision and the enforcement policy that produced it. Bump
`BRAIN_VERSION` (`app/coaching/brain.py`) when a pillar's principles or the way
prompts are composed from them change, and
`AGENCY_VERSION` (`app/coaching/agency.py`) when the `enforce_agency` gate
changes which outputs it accepts.

The model generates its own feedback from this brain. What online forums or
Reddit would say is never a target to match and is never fed into or copied into
feedback; the only place crowd-style advice appears in this repo is as
negative-example fixtures in the tests, proving the gate below rejects that
style rather than imitating it.

Agency compliance is a hard gate, not a prompt preference: `app/coaching/agency.py`
(`enforce_agency`) deterministically scans every piece of model output for
three violations — **drafting** a reply, **mind-reading** the match ("she's not
into you") and **prescribing** the client's dating life ("drop them", "move
on") — while still allowing verbatim `Message N ("...")` citations of the
client's own words. Any hit discards the whole LLM result and falls back to the
heuristic scorer.

### Message track

Only the customer's messages (`sender == "self"`) are evaluated. The match's
messages are context and evidence, never scored. For each customer message the
analysis looks at what came back — nothing, a short reply, or an engaged reply —
and flags the pattern as a hint. It **never drafts what to say**: the customer
drives the conversation, the analyzer only points at what did and did not land.
The LLM backend enforces this by rejecting any completion that reads as a
suggested reply and falling back to the heuristic scorer; the trained backend
writes its feedback with the heuristic's wording and runs the same check.

**Product thesis.** The message track is the "Dating Humane" manifesto
(surfaced on the app landing page, `app/src/components/Landing.tsx`) made
concrete. It is built around agency:

- *Coach self-awareness, not just outcomes.* Alongside "did they like me?" the
  analysis asks "did I like them?": `overall.reflection_questions` are open,
  inward questions (did you enjoy this? were you putting in more than they
  were, and did that feel okay?) that never tell the customer what to do.
- *Name patterns as questions.* Recurring behaviour — including reciprocity,
  i.e. investing more energy than the person on the other side — is stated as
  an observation in `overall.patterns` and handed back: "here's a pattern we've
  noticed; is this worth thinking about?"
- *Notice your own feelings and reasoning.* Since `brain-v3` the brain also
  coaches what goes on inside the customer: anxiety while waiting on a reply,
  over-investing relative to what comes back, mixed feelings about the match,
  and what they actually want. These surface only through the existing
  `overall.patterns` and `overall.reflection_questions`, anchored in the
  customer's own messages and phrased as something to notice. Mixed feelings
  are treated as information, never resolved for the customer, and feelings
  are only ever the customer's own: attributing any to the match is still
  rejected as mind-reading.
- *Never draft.* Your words should still be your words. No field ever contains
  a suggested or rewritten message, and the anti-drafting guard covers the new
  fields too.
- *Never diagnose rejection.* Feedback describes what happened (no reply, a
  short reply, an engaged reply) and does not claim to know *why* the match
  pulled back. We can't know that. The heuristic scorer's wording is fixed and
  tested for this; the LLM parser rejects any completion whose feedback
  contains diagnosis language ("because they", "lost interest", "felt bored", "turned them off",
  "rejected", ...) and falls back to the heuristic scorer, just as it does for
  drafted replies.

### Image track

Each photo is judged on two things: is it sharp and well lit, and is the
customer unmistakably the focal point. Feedback is tailored to `preferences`.
Without an LLM key the heuristic image scorer reads inline image headers for
resolution and format only; it cannot see who is in the frame, so it returns a
neutral focus score and says so.

## Run locally

```bash
python -m venv .venv && source .venv/bin/activate
pip install -r requirements.txt
uvicorn app.main:app --reload --port 8000
```

```bash
curl -s localhost:8000/analyze -H 'content-type: application/json' -d '{
  "conversation_id": "demo",
  "platform": "hinge",
  "messages": [
    {"position": 0, "sender": "self",  "body": "hey"},
    {"position": 1, "sender": "match", "body": "hi"},
    {"position": 2, "sender": "self",  "body": "your profile says you bake - what was the last thing you made?"},
    {"position": 3, "sender": "match", "body": "sourdough, badly. it came out like a frisbee"}
  ]
}' | jq
```

```bash
curl -s localhost:8000/analyze/images -H 'content-type: application/json' -d '{
  "preferences": "someone outdoorsy who wants something serious",
  "images": [
    {"url": "https://cdn.example/me/hiking.jpg"},
    {"base64": "/9j/4AAQSkZJRg...", "media_type": "image/jpeg"}
  ]
}' | jq
```

## API contract

### `POST /analyze` (messages)

Request:

| Field | Type | Notes |
| --- | --- | --- |
| `conversation_id` | string | Echo of the backend's row id. |
| `platform` | string | Optional, defaults to `unknown`. |
| `match_name` | string | Optional. Used in the prompt, and by the agency gate so that claims or advice naming the match ("Sam isn't into you") are caught like pronoun forms. |
| `messages[]` | array | `position` (0-based), `sender` (`self`\|`match`), `body`, optional `sent_at`. Only `self` messages are scored. |
| `preferences` | string | Optional, ≤2000 chars. What the customer is looking for; feedback is tailored to it. |
| `focus_areas[]` | array | Optional, defaults to `[]`. Coaching-brain pillar keys (`agency`, `feedback`, `support`) the customer wants to improve on; normalised to lowercase, deduplicated and put in pillar order. Unknown keys are a 422. |
| `profile` | object | Optional. The customer's own dating profile: `dating_styles[]`, `phases_strong[]`, `phases_working_on[]` (the backend's vocabulary keys, normalised to lowercase and deduplicated), `bio` (≤2000 chars) and `prompts[]` (`prompt`, `answer`). Context for the customer's own goals only, never for whom to date; absent or empty leaves the analysis unchanged. |

Response:

| Field | Type | Notes |
| --- | --- | --- |
| `model_version` | string | Which backend/model produced the scores. Stored with the result. |
| `segments[]` | array | `start_position`, `end_position`, `engagement_score` (0–1), `label` (`engaging`\|`neutral`\|`flat`), `comment`. |
| `overall` | object | `engagement_score`, `summary`, `strengths[]`, `improvements[]`, `reflection_questions[]`, `patterns[]`, `goal_scores[]`. |

With `ML_PROFILE_EVIDENCE_ENABLED=true` (off by default), the response also
includes `overall.profile_evidence`. This is a versioned set of observations
from one conversation, not a profile score. The initial extractor only
assesses explicit scheduling exchanges; other behavior stays unknown rather
than lowering a score. Assessed observations cite the user's zero-based
message positions and never return transcript text. The same extractor runs
after any scoring backend, including fallback, without an extra model call.

`overall.reflection_questions[]` are open, non-directive questions that turn the
analysis inward ("did you actually enjoy this conversation?"); the heuristic
always emits at least one when the customer wrote anything, plus one each for the
`profile.phases_working_on` and `profile.phases_strong` it was given (naming
the customer's own phases, never echoing the bio or prompts).
`overall.patterns[]` are short observations naming recurring behaviour across
the whole conversation — e.g. "You sent about twice as many messages as they
did in this conversation (5 to 2)." — and are empty when nothing recurs. Both
default to `[]`, so clients that predate them are unaffected. Besides
reciprocity, the heuristic names patterns that show up in long conversations:
message length early vs late, who picks the conversation back up after
pauses of 6 hours or more (only when `sent_at` is present), runs of
consecutive customer messages, small talk vs deeper messages, and questions
the customer asked again. Each cites `Message N` (position + 1) where it
points at specific messages.
The LLM backend asks for and keeps at most 6 `strengths`, 8 `improvements`,
5 `reflection_questions` and 5 `patterns` (`LIST_LIMITS` in
`app/scoring/llm.py`), each item cut to 300 characters. The heuristic and
trained backends keep at most 5 `strengths` and 8 `improvements`
(`MAX_STRENGTHS` / `MAX_IMPROVEMENTS` in `app/scoring/heuristic.py`).
`overall.goal_scores[]` holds `{goal, score (0–1), comment}` entries, at most
one per requested focus area (`goal` is the pillar key); it is `[]` when no
focus areas were requested.
The heuristic scorer (and so the LLM fallback) only scores the areas it has a
signal for: `feedback` is the mean reply-outcome score of the customer's
messages, `agency` the balance of effort (messages and words) between the
customer and the match, needing at least three customer messages. `support` is
about the coach's stance rather than anything in the messages, so the
heuristic never scores it.

`label` is always derived from the score (≥0.66 engaging, ≥0.4 neutral, else
flat), so it is consistent across backends. `comment` and `summary` describe
reply outcomes (no reply / short reply / engaged reply). `improvements` cite
the customer's own messages, group recurring flat-message shapes, state the
visible outcome and end in an open direction the customer controls
(specificity, disclosure, intention or investment); they never contain a
drafted message and never state why the match replied the way they did (both
enforced by the LLM parser, with fallback to the heuristic scorer).

### `POST /analyze/images` (photos)

Request:

| Field | Type | Notes |
| --- | --- | --- |
| `images[]` | array | 1–10 entries of `{url?, base64?, media_type?}`. Exactly one of `url` / `base64` per entry. `base64` is the raw payload (no `data:` prefix). `media_type` is one of `image/jpeg` (default), `image/png`, `image/webp`, `image/gif`. |
| `preferences` | string | Optional, ≤2000 chars. Same meaning as on `/analyze`. |

Response:

| Field | Type | Notes |
| --- | --- | --- |
| `model_version` | string | `image-llm-<provider>-<model>` or `image-heuristic-v1`. |
| `images[]` | array | One per request image, by `index`: `clarity_score` (0–1), `is_clear`, `subject_focus_score` (0–1), `is_customer_focal_point`, `feedback`. |
| `overall` | object | `summary`, `strengths[]`, `improvements[]`. |

### `POST /transcribe/chat` (chat screenshots)

Request: `{images: [{url?, base64?, media_type?}] (1–10, same rules as
/analyze/images), platform?}` — screenshots of a dating-app chat.

Response: `model_version` (`chat-transcribe-llm-<provider>-<model>` or
`chat-transcribe-heuristic-v1`), `messages[]` (`{sender: self|match, body}` in
reading order), optional `note` (e.g. which side was taken as the owner) and
optional `warning` when nothing could be read. The customer reviews the
transcript before it is submitted to `/analyze`; nothing is stored. Without a
vision key the heuristic returns an empty transcript with `warning` set.

### `POST /summarize/reviews` (coach reviews)

Request: `{coach_name?, reviews: [{rating: 1-5, comment}]}`. The rating is never
echoed back as a score; a review with `rating >= 4` counts as a recommendation.

Response: `model_version` (`reviews-llm-<provider>-<model>` or
`reviews-heuristic-v1`), `recommended`, `total`, `summary` (starts with the
recommendation line, e.g. "3 of 4 clients recommend Ava.") and `strengths[]`
(0–5 short phrases naming what recommending clients praise; empty when there
are no recommendations or no written comments). The heuristic
matches comments against fixed strength themes; the LLM summarises free text
and falls back to the heuristic on any failure.

The response is synchronous and the service stores nothing.

## Configuration

| Variable | Default | Purpose |
| --- | --- | --- |
| `ML_BACKEND` | `llm` | `llm`, `trained`, `judge`, `judge+head` or `heuristic`. |
| `LLM_PROVIDER` | `openai` | `openai` (also any OpenAI-compatible gateway: Azure, Ollama, vLLM) or `anthropic`. |
| `LLM_API_KEY` | – | If unset, the service logs a warning and falls back to the heuristic scorer on both tracks. |
| `LLM_MODEL` | `gpt-4o-mini` / `claude-3-5-haiku-latest` | Per provider. |
| `LLM_BASE_URL` | provider default | Point at a self-hosted gateway. |
| `LLM_TIMEOUT_SECONDS` | `45` | |
| `LLM_MAX_OUTPUT_TOKENS` | `8192` | Cap on the conversation scorer's output token budget, which grows with the number of segments. Keep it at or below the model's output limit. Must be at least 1. |
| `ML_MODEL_DIR` | `artifacts/segment-scorer` | Checkpoint used when `ML_BACKEND=trained`, and the head when `judge+head`. |
| `ML_JUDGE_MODEL_DIR` | `artifacts/judge` | LoRA adapter used when `ML_BACKEND=judge` or `judge+head`. |
| `ML_SEGMENT_SIZE` | `4` | Messages per segment. |

## Backends

`app/scoring/` contains one class per backend behind the `Scorer` ABC
(`analyze(request) -> AnalyzeResponse`). `build_scorer()` picks one from env.
The image track has its own `ImageScorer` ABC in `image.py`
(`analyze(request) -> ImageAnalyzeResponse`) and `build_image_scorer()`, which
reads the same `LLM_*` variables: `LLMImageScorer` sends the photos to the
vision endpoint of the configured provider (Anthropic or OpenAI-compatible);
`HeuristicImageScorer` is the no-key fallback and is also used when
`ML_BACKEND=heuristic`. There is no trained image backend. The screenshot
track has its own `ChatTranscriber` ABC in `transcribe.py`
(`transcribe(request) -> ChatTranscribeResponse`) and `build_transcriber()`,
which reads the same `LLM_*` variables; `LLMChatTranscriber` sends the
screenshots to the same vision endpoint, and `HeuristicChatTranscriber` is the
no-key fallback (it cannot read pixels, so it returns an empty transcript with
a warning). There is no trained transcription backend.

- **`llm.py` (v1, default)** — prompts the LLM with the transcript and the exact
  segment boundaries, parses strict JSON, clamps and re-labels every score. Any
  failure (timeout, bad JSON, rate limit) degrades to the heuristic scorer and
  reports it in `model_version` rather than failing the analysis job.
- **`heuristic.py`** — no network, no model. Length/question/reciprocity and
  long-conversation pattern signals.
  Used for local dev, CI and as the LLM fallback.
- **`trained.py`** — a fine-tuned checkpoint. torch/transformers are imported
  lazily so the serving image stays small until you actually use it. The model
  only scores windows that contain the customer's messages (match-only windows
  are neutral, like the heuristic); every comment, the summary and the
  reflection fields come from the heuristic helpers, so they honour
  `preferences` and pass the agency gate, which still runs as a final check
  (a violation falls back to the heuristic scorer). Each segment is scored on the
  same text training rows use: the transcript, prefixed with a `[meta]` line of
  `sent_at` latency/count features when timestamps exist (see
  [`training/data_schema.md`](training/data_schema.md#model-input)). Retrain
  pre-`[meta]` checkpoints before serving timestamped inputs.
- **`judge.py`** — a local LoRA adapter (see *Generative judge* below) that
  authors the whole contract: segments, comments, summary, strengths,
  improvements, reflection questions, patterns, probes and goal scores, at
  boundaries the scorer injects. Output is validated by the same
  `parse_contract` the LLM path uses; bad JSON, wrong or missing boundaries
  and agency-violating prose all degrade to the heuristic scorer. peft/torch
  load lazily; a missing adapter dir is a loud misconfiguration.
- **`hybrid.py`** (`ML_BACKEND=judge+head`) — the judge writes the analysis,
  the `trained` regression head overrides every `engagement_score` on
  identical windows. Each model does the half it measures best at.

## Training your own model

### 1. Collect data

The backend already stores what you need: `conversations` + `messages` hold
submitted transcripts, and `training_examples` holds labels
(`engagement_score`, `segment_labels` JSONB, `reply_received`, `outcome`,
`consented`). The app asks the user, after they read their analysis, what
happened next — that is where `outcome` comes from.

From `ml-analyzer`, export consented, pseudonymised data (gitignored):

```bash
python -m scripts.export_dataset --database-url "$DATABASE_URL" --out data/labeled.jsonl
# or through the compose database:
python -m scripts.export_dataset \
    --psql "docker compose exec -T postgres psql -U datingcoach -d datingcoach"
```

Pass the URL explicitly; without it, psql uses its connection defaults.
Unknown names are not caught, so spot-check before sharing outside the team.

Ground rules: only export `consented` rows, pseudonymise names/handles/links
before they leave the database, and keep an opt-out path that deletes a user's
training rows. `outcome`/`reply_received` are weak labels — cheap and plentiful;
human `segments` labels are scarce and authoritative. Aim for a few thousand
weak-labeled conversations plus a few hundred hand-labeled ones as the eval set,
and keep the eval set user-disjoint from training.

**Frozen eval holdout.** `--eval-file` defaults to the committed synthetic fixture
`data/eval_holdout.jsonl`. Training excludes any row with a conversation or
user ID in that file before deduplication and reports `excluded_from_training`.
A missing file stops training; pass `--eval-file ''` to opt out. Keep the
holdout fixed across runs you want to compare, and use a representative,
hand-labeled, user-disjoint holdout before relying on the gate. Other files in
`data/` are gitignored.

### 2. Label

See [`training/data_schema.md`](training/data_schema.md) for the schema and the
annotation rubric.

1. **Pre-label.** An LLM API key is required. Calls are sequential; reruns skip
   saved conversations, and human-labeled conversations are skipped.
   Heuristic fallback suggestions are marked `prelabel.fallback: true`.

   ```bash
   LLM_API_KEY=... python -m scripts.llm_prelabel --data data/labeled.jsonl --out data/prelabeled.jsonl
   ```

2. **Annotate.** Two annotators each copy `data/prelabeled.jsonl` to a uniquely
   named file in `data/annotations/` and fill in `segments[].engagement_score`
   (finite, 0–1), using `suggested_score` as a starting point. An `annotator`
   field overrides the file stem as their identity.

3. **Review.** Disagreements above 0.25 go to the adjudication file; fill in
   its `engagement_score` values. The summary also counts segments needing
   another annotator.

   ```bash
   python -m scripts.review_labels data/annotations/*.jsonl --adjudication-out data/adjudicate.jsonl
   ```

4. **Merge.** Adjudicated scores win; otherwise use the mean of at least two
   scores with spread ≤0.25. Unresolved segments are omitted. Use a fresh base
   export: reviewed conversations replace all their base rows (or are omitted
   if wholly unresolved); missing/non-consented conversations are dropped.

   ```bash
   python -m scripts.review_labels data/annotations/*.jsonl --adjudicated data/adjudicate.jsonl \
       --final-out data/train.jsonl --base data/labeled.jsonl
   ```

   `--base` requires `--final-out`; without a base, only resolved annotations
   are written and current consent cannot be checked. Keep `--adjudication-out`
   distinct from the filled `--adjudicated` file. Pass `--data data/train.jsonl`
   to `train.py` below.

### 3. Train

```bash
pip install -r requirements-train.txt
python train.py --data data/labeled.jsonl --dry-run   # dataset + holdout stats only
python train.py --data data/labeled.jsonl --out artifacts/segment-scorer
```

By default (`--self-only`) segment windows with no `self` message are dropped,
matching the heuristic scorer; pass `--no-self-only` to keep them.

With `--weak-earlier-weight 0`, the default self-message filter leaves no rows
for a weakly labeled conversation whose final window is match-only.

Default recipe: DistilBERT with a single-logit head over segment transcripts,
soft-target BCE against the 0–1 score (so serving's `sigmoid(logit)` is on the
same scale as the labels), with [per-row weights](training/data_schema.md#weak-label-weighting).
Eval reports weighted and unweighted MAE/RMSE plus score spread; a much lower
`pred_std` than `label_std` suggests a squashed head. `<out>/eval_predictions.jsonl`
contains per-segment scores and buckets, without transcripts by default.
`--include-eval-text` adds the text; keep those files private (the default
`artifacts/` directory is gitignored).

#### Generative judge

A local generative model can author the whole analysis, not just the scores.
The fully-local pipeline (no API key anywhere):

```bash
python -m scripts.gen_synthetic --engine scripted --count 1500 --out data/synthetic.jsonl
python -m scripts.label_segments --in data/synthetic.jsonl --out data/synthetic_labeled.jsonl
python -m scripts.gen_judge_dataset --in data/synthetic.jsonl --out data/judge_train.jsonl
python -m scripts.train_judge --data data/judge_train.jsonl --out artifacts/judge \
    --base-model Qwen/Qwen2.5-3B-Instruct --qlora
python -m scripts.eval_judge --model-dir artifacts/judge --data data/eval_holdout.jsonl
```

- `gen_synthetic` authors transcripts in code (`--engine scripted`: move banks
  keyed by persona style × outcome arc) or via an OpenAI-compatible endpoint
  (`--engine llm`, e.g. a local Ollama through `LLM_BASE_URL`); reruns skip
  existing `conversation_id`s.
- `label_segments` emits per-segment `segments[]` labels through the exact
  serving machinery; existing human labels are never overwritten.
- `gen_judge_dataset` runs `HeuristicScorer` over each conversation and writes
  `(boundary-injected transcript → contract JSON)` pairs.
- `train_judge` LoRA fine-tunes an instruct model with loss masked to the JSON
  tokens; `--qlora` loads the base in 4-bit NF4 (bitsandbytes) for
  tight-VRAM cards.
- `eval_judge` reports valid-JSON rate, exact-boundary rate and MAE against
  human labels, and can dump every raw completion (`--out`).

Serve it with `ML_BACKEND=judge ML_JUDGE_MODEL_DIR=artifacts/judge`, or
`ML_BACKEND=judge+head` to let the regression head own the scores while the
adapter writes the analysis. Judge output is validated by the shared
`parse_contract` — the same boundaries/shape/agency invariants as the LLM
path — and degrades to the heuristic scorer on any failure.

### 4. Compare scores against the LLM

The default synthetic holdout is an **unpersonalized score check**, not evidence
that a checkpoint is ready to serve or that its coaching matches the LLM's.
An alternate holdout can supply pseudonymized `preferences` and `match_name`
for both scorers.

```bash
LLM_API_KEY=... make eval
```

The script pairs scores by segment boundary and writes them to
`<checkpoint>/eval_vs_llm.jsonl`. It passes only if:

| Check | Threshold |
| --- | --- |
| Segment-level MAE, trained vs LLM | `< 0.1` |
| Cohen's kappa on `label_for` buckets, trained vs LLM | `> 0.6` |
| Holdout conversations the LLM scored without fallback | `>= 90%` |

Exit codes: `0` passed, `1` failed a threshold, `2` not evaluated (for example,
a trained fallback or mismatched segment boundaries). LLM fallbacks are counted
against coverage and excluded from agreement metrics.

### Compare old vs new analyzer output

`scripts/eval_compare.py` grades the feedback text, not just scores, on
`data/eval_holdout.jsonl` and the longer, persona-based
`data/eval_extended.jsonl`. Completeness covers expected themes mentioned, the
customer's messages cited, segment comments and hint count. Correctness covers
valid `Message N` citations, the agency check, fallback rate and segment error
against human labels (`training/quality.py`).

```bash
make eval-run LABEL=base BACKEND=llm      # on the baseline checkout
make eval-run LABEL=cand BACKEND=llm      # after the change
make eval-diff BASE=base CAND=cand        # artifacts/eval-runs/base-vs-cand.md
```

The report shows metric deltas overall and by length, persona and source, then
per conversation the themes gained or lost and the improvements, patterns and
reflection questions that were added or removed. To compare against `main`, run
the baseline from a `git worktree` of `main` with the same `RUNS` directory.
LLM runs use temperature 0.2, so treat small deltas as noise.
Only local backends accept `--include-unconsented`; the LLM backend does not
send those rows to the configured provider.

### 5. Switch backends

```bash
pip install -r requirements-train.txt   # torch/transformers are not in the serving image
ML_BACKEND=trained ML_MODEL_DIR=artifacts/segment-scorer \
  uvicorn app.main:app --port 8000
```

In Docker, build the image with the training dependencies included:

```bash
docker build --build-arg INSTALL_TRAINING_DEPS=1 -t dating-coach-ml:trained ml-analyzer
```

Nothing else changes: same `/analyze` request and response, so the Go worker and
the app are unaware. `model_version` in each stored `analysis_results` row tells
you which model produced which result, so you can compare the trained model
against the LLM on live traffic before making it the default.

## Archive training data

From `ml-analyzer/`, package only the exports you intend to preserve. You can
also include a checkpoint directory after reviewing it for evaluation files
that may contain transcripts. Run this after the export or training run has
finished writing:

```bash
python -m scripts.archive_dataset create data/train.jsonl artifacts/segment-scorer
archive=/path/to/training-20260922T031500000000Z.tar.gz  # replace with the path printed by create
python -m scripts.archive_dataset verify "$archive"
python -m scripts.archive_dataset extract "$archive" ./restored-training
```

Use the archive path printed by `create` for the next two commands. Omit
the checkpoint argument for a dataset-only archive. The default destination
is the repo's gitignored `backups/training/`; use `--output` to select a
different file. Keep the owner-only archive and its `.sha256` sidecar together.
The archive contains a manifest with per-file SHA-256 checksums, file sizes,
creation time, and the checkout commit when available. Extraction verifies
both levels of checksums and requires a new directory.

Before transferring real data, use only consented, pseudonymised exports,
review them for identifying details, and confirm private access, encryption
(the local archive is unencrypted), retention, and how opt-outs and deletions
will be honored. Deleting a database row does not remove it from a previously
generated archive.

### Upload to S3 Glacier

With an approved bucket and credentials configured in the AWS CLI, upload from
the training machine; no live app server is needed. The CLI uses the normal
AWS credential chain, including `AWS_PROFILE`, and honors `AWS_ENDPOINT_URL`:

```bash
bucket=your-private-bucket
prefix=training
python -m scripts.archive_dataset upload "$archive" "s3://$bucket/$prefix/"
# Or append --upload "s3://$bucket/$prefix/" to the create command.
```

Upload verifies first, then copies the archive, its `.sha256`, and a separate
`.manifest.json` to the prefix. All three default to `DEEP_ARCHIVE`; use
`--storage-class GLACIER` for Glacier Flexible Retrieval or
`--storage-class GLACIER_IR` for Glacier Instant Retrieval. If upload fails,
the local files remain; rerun `upload` with the same archive and destination.

### Request a restore and download

For Deep Archive and Flexible Retrieval, first request a temporary readable
copy of each object. Deep Archive generally takes up to 12 hours with
`Standard` or 48 hours with `Bulk`. Flexible Retrieval typically takes
3–5 hours with `Standard`, 5–12 hours with `Bulk`, or 1–5 minutes with
`Expedited` for eligible objects. Expedited is unavailable for Deep Archive;
Instant Retrieval needs no restore request.

```bash
name=$(basename "$archive")
for object in "$name" "$name.sha256" "$name.manifest.json"; do
  aws s3api restore-object --bucket "$bucket" --key "$prefix/$object" \
    --restore-request '{"Days":7,"GlacierJobParameters":{"Tier":"Standard"}}'
  aws s3api head-object --bucket "$bucket" --key "$prefix/$object" --query Restore
done

# Run the download after head-object reports ongoing-request="false" for all
# objects, or immediately for Instant Retrieval.
umask 077
mkdir -m 700 downloaded
for object in "$name" "$name.sha256" "$name.manifest.json"; do
  aws s3 cp "s3://$bucket/$prefix/$object" "downloaded/$object"
  chmod 600 "downloaded/$object"
done
python -m scripts.archive_dataset extract "downloaded/$name" ./restored-training
```
