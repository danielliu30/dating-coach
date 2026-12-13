-- Crews tables (docs/community-crews.md §3). The chat_threads crew shape
-- (nullable pair columns, kind-conditional CHECK, crew_id FK) lands with the
-- chat-integration migration - crew threads are not written until then.
CREATE TABLE crews (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    status       text NOT NULL DEFAULT 'forming'
                 CHECK (status IN ('forming', 'active', 'paused', 'dissolved')),
    formed_at    timestamptz,
    dissolved_at timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE crew_members (
    crew_id    uuid NOT NULL REFERENCES crews (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    status     text NOT NULL DEFAULT 'invited'
               CHECK (status IN ('invited', 'active', 'declined', 'left')),
    invited_at timestamptz NOT NULL DEFAULT now(),
    joined_at  timestamptz,
    PRIMARY KEY (crew_id, user_id)
);

-- One row per user per matcher run proposal; crew_id NULL once dissolved.
CREATE TABLE crew_matches (
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    matched_at timestamptz NOT NULL DEFAULT now(),
    crew_id    uuid REFERENCES crews (id) ON DELETE SET NULL,
    PRIMARY KEY (user_id, matched_at)
);

CREATE TABLE crew_reports (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    crew_id     uuid NOT NULL REFERENCES crews (id) ON DELETE CASCADE,
    reporter_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    message_id  uuid REFERENCES chat_messages (id) ON DELETE SET NULL,
    reason      text NOT NULL,
    status      text NOT NULL DEFAULT 'open'
                CHECK (status IN ('open', 'reviewed', 'actioned', 'dismissed')),
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX crew_members_user_idx ON crew_members (user_id, status);
CREATE INDEX crew_members_crew_idx ON crew_members (crew_id, status);
CREATE INDEX crew_reports_status_idx ON crew_reports (status, created_at);
