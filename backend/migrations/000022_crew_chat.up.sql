-- Chat integration for crews (docs/community-crews.md §3, §5): crew threads
-- share chat_threads/chat_messages with DMs, so the DM pair columns become
-- nullable and a kind-conditional CHECK keeps each shape honest. user_id and
-- coach_id stay NOT NULL for kind='dm'; kind='crew' rows carry crew_id
-- instead and authorize through crew_members.

ALTER TABLE chat_threads
    ALTER COLUMN user_id DROP NOT NULL,
    ALTER COLUMN coach_id DROP NOT NULL,
    ADD CONSTRAINT chat_threads_shape_check CHECK (
        (kind = 'dm' AND user_id IS NOT NULL AND coach_id IS NOT NULL AND crew_id IS NULL)
        OR (kind = 'crew' AND crew_id IS NOT NULL)
    ),
    ADD CONSTRAINT chat_threads_crew_id_fkey
        FOREIGN KEY (crew_id) REFERENCES crews (id) ON DELETE CASCADE;

-- One active crew thread per crew; DM uniqueness stays on the pair index.
CREATE UNIQUE INDEX chat_threads_active_crew_idx
    ON chat_threads (crew_id)
    WHERE kind = 'crew' AND status = 'active';
