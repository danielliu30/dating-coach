-- Persisted profile-photo feedback: the request images and the analyzer's
-- verdict, so the app can list and reopen them like conversation analyses.
CREATE TABLE image_analyses (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    preferences   text NOT NULL DEFAULT '',
    images        jsonb NOT NULL,
    result        jsonb NOT NULL,
    model_version text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX image_analyses_user_created_idx
    ON image_analyses (user_id, created_at DESC);
