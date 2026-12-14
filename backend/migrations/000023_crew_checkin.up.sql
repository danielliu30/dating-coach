-- Weekly check-in bookkeeping (docs/community-crews.md §7): the worker's
-- crew-checkin pass stamps last_checkin_at after notifying an active crew's
-- members, which both paces prompts to roughly weekly and makes task replays
-- safe - a retried run sees the crew as not-due.
ALTER TABLE crews
    ADD COLUMN last_checkin_at timestamptz;
