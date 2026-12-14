DROP INDEX IF EXISTS chat_threads_active_crew_idx;

ALTER TABLE chat_threads
    DROP CONSTRAINT IF EXISTS chat_threads_crew_id_fkey,
    DROP CONSTRAINT IF EXISTS chat_threads_shape_check,
    ALTER COLUMN user_id SET NOT NULL,
    ALTER COLUMN coach_id SET NOT NULL;
