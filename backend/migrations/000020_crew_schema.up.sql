-- Crews (docs/community-crews.md): opt-in peer accountability groups.
-- crew_opt_in gates matching; chat_threads.kind lets one message store serve
-- both DMs and crew threads. crew_id is a bare uuid until the crews table
-- lands - the FK is added by the crews migration.
ALTER TABLE users
    ADD COLUMN crew_opt_in boolean NOT NULL DEFAULT false;

ALTER TABLE chat_threads
    ADD COLUMN kind text NOT NULL DEFAULT 'dm'
        CHECK (kind IN ('dm', 'crew')),
    ADD COLUMN crew_id uuid;

CREATE INDEX chat_threads_crew_idx ON chat_threads (crew_id)
    WHERE crew_id IS NOT NULL;
