-- name: CreateChatThread :one
INSERT INTO chat_threads (user_id, coach_id, session_id)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetChatThread :one
SELECT * FROM chat_threads WHERE id = $1;

-- name: GetActiveThreadForPair :one
SELECT * FROM chat_threads
WHERE user_id = $1 AND coach_id = $2 AND status = 'active'
ORDER BY last_message_at DESC
LIMIT 1;

-- name: ListThreadsForUser :many
SELECT t.*, u.display_name AS counterpart_name
FROM chat_threads t
JOIN users u ON u.id = t.coach_id
WHERE t.user_id = $1
ORDER BY t.last_message_at DESC;

-- name: ListThreadsForCoach :many
SELECT t.*, u.display_name AS counterpart_name
FROM chat_threads t
JOIN users u ON u.id = t.user_id
WHERE t.coach_id = $1
  AND (sqlc.narg('status')::text IS NULL OR t.status = sqlc.narg('status')::text)
ORDER BY t.last_message_at DESC;

-- name: CloseChatThread :one
UPDATE chat_threads SET status = 'closed' WHERE id = $1 RETURNING *;

-- name: CreateChatMessage :one
-- Stores the message only while the thread is active, so no row is returned
-- for a closed one. FOR SHARE conflicts with CloseChatThread's row lock: a
-- close in flight makes the insert wait and then re-check the status, and a
-- close arriving later waits for the insert.
INSERT INTO chat_messages (thread_id, sender_id, body)
SELECT t.id, @sender_id::uuid, @body::text
FROM chat_threads t
WHERE t.id = @thread_id AND t.status = 'active'
FOR SHARE
RETURNING *;

-- name: TouchChatThread :exec
UPDATE chat_threads SET last_message_at = now() WHERE id = $1;

-- name: ListChatMessages :many
SELECT * FROM chat_messages
WHERE thread_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: GetChatMessage :one
SELECT * FROM chat_messages WHERE id = $1;

-- name: ListChatMessagesAfter :many
-- Resume cursor: messages strictly newer than the (created_at, id) pair the
-- since message resolved to, newest first like ListChatMessages.
SELECT * FROM chat_messages
WHERE thread_id = $1
  AND (created_at > $2 OR (created_at = $2 AND id > $3))
ORDER BY created_at DESC, id DESC
LIMIT $4;

-- name: GetCoachApprovalStatus :one
-- The coach's admin review state; no row when the user has no coach profile.
SELECT approval_status FROM coaches WHERE user_id = $1;

-- name: CreateCrewChatThread :one
-- Crew threads carry no DM pair; membership lives in crew_members and the
-- kind-conditional CHECK requires crew_id. The partial unique index makes a
-- second active thread for the same crew a 23505 the caller can reuse.
INSERT INTO chat_threads (kind, crew_id)
VALUES ('crew', @crew_id)
RETURNING *;

-- name: GetActiveCrewThreadForCrew :one
SELECT * FROM chat_threads
WHERE crew_id = $1 AND kind = 'crew' AND status = 'active';

-- name: IsActiveCrewMember :one
SELECT EXISTS (
    SELECT 1 FROM crew_members m
    JOIN crews c ON c.id = m.crew_id
    WHERE m.crew_id = @crew_id AND m.user_id = @user_id AND m.status = 'active'
      AND c.status IN ('active', 'paused')
);

-- name: ListCrewThreadsForUser :many
-- Crew threads the caller may open: active membership in a live crew.
SELECT t.*, c.status AS crew_status
FROM chat_threads t
JOIN crew_members m ON m.crew_id = t.crew_id AND m.user_id = $1 AND m.status = 'active'
JOIN crews c ON c.id = t.crew_id
WHERE t.kind = 'crew' AND t.status = 'active'
  AND c.status IN ('active', 'paused')
ORDER BY t.last_message_at DESC;

-- name: CloseCrewChatThreads :exec
UPDATE chat_threads SET status = 'closed'
WHERE crew_id = $1 AND kind = 'crew' AND status = 'active';
