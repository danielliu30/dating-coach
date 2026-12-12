ALTER TABLE chat_threads
    DROP COLUMN IF EXISTS crew_id,
    DROP COLUMN IF EXISTS kind;

ALTER TABLE users
    DROP COLUMN IF EXISTS crew_opt_in;
