-- name: ListNotificationsForUser :many
-- The caller's notification feed, newest first. payload stays raw jsonb -
-- each kind's shape is interpreted by the client that renders it.
SELECT id, kind, payload, sent_at, created_at
FROM notifications
WHERE user_id = @user_id
ORDER BY created_at DESC
LIMIT @row_limit;
