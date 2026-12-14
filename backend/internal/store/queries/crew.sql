-- name: CreateCrew :one
INSERT INTO crews (status) VALUES ('forming') RETURNING *;

-- name: GetCrew :one
SELECT * FROM crews WHERE id = $1;

-- name: SetCrewStatus :one
UPDATE crews SET status = @status::text,
    formed_at = CASE WHEN @status::text = 'active' THEN COALESCE(formed_at, now()) ELSE formed_at END,
    dissolved_at = CASE WHEN @status::text = 'dissolved' THEN COALESCE(dissolved_at, now()) ELSE dissolved_at END
WHERE id = @id RETURNING *;

-- name: AddCrewMember :exec
INSERT INTO crew_members (crew_id, user_id, status)
VALUES (@crew_id, @user_id, @status)
ON CONFLICT (crew_id, user_id) DO NOTHING;

-- name: GetCrewMembership :one
SELECT * FROM crew_members WHERE crew_id = @crew_id AND user_id = @user_id;

-- name: ListCrewMembers :many
SELECT m.*, u.display_name, u.coaching_goals
FROM crew_members m
JOIN users u ON u.id = m.user_id
WHERE m.crew_id = @crew_id
ORDER BY m.invited_at;

-- name: CountActiveCrewMembers :one
SELECT count(*) FROM crew_members
WHERE crew_id = @crew_id AND status = 'active';

-- name: CountAcceptedCrewMembers :one
SELECT count(*) FROM crew_members
WHERE crew_id = @crew_id AND status IN ('active', 'invited');

-- name: RespondCrewInvite :one
UPDATE crew_members
SET status = @status::text,
    joined_at = CASE WHEN @status::text = 'active' THEN now() ELSE joined_at END
WHERE crew_id = @crew_id AND user_id = @user_id AND status = 'invited'
RETURNING *;

-- name: LeaveCrew :one
UPDATE crew_members SET status = 'left'
WHERE crew_id = @crew_id AND user_id = @user_id AND status IN ('invited', 'active')
RETURNING *;

-- name: ListCrewsForUser :many
SELECT c.*, m.status AS member_status
FROM crews c
JOIN crew_members m ON m.crew_id = c.id
WHERE m.user_id = @user_id AND m.status IN ('invited', 'active')
  AND c.status IN ('forming', 'active', 'paused')
ORDER BY c.created_at DESC;

-- name: ListPendingInvitesForUser :many
SELECT c.*, m.invited_at AS member_invited_at
FROM crews c
JOIN crew_members m ON m.crew_id = c.id
WHERE m.user_id = @user_id AND m.status = 'invited' AND c.status = 'forming';

-- name: UserInActiveCrew :one
SELECT EXISTS (
    SELECT 1 FROM crew_members m
    JOIN crews c ON c.id = m.crew_id
    WHERE m.user_id = @user_id AND m.status = 'active'
      AND c.status IN ('active', 'paused')
);

-- name: ListCrewMatchCandidates :many
-- Opted-in, verified users with at least one coaching goal who are not in
-- an active crew. Journey features (goal_scores trajectories, activity) are
-- assembled in Go from analysis_results - the corpus is small enough that
-- the heavy lifting stays out of SQL.
SELECT u.id, u.display_name, u.coaching_goals, u.created_at
FROM users u
WHERE u.crew_opt_in
  AND u.email_verified
  AND u.deleted_at IS NULL
  AND u.role = 'user'
  AND cardinality(u.coaching_goals) > 0
  AND NOT EXISTS (
      SELECT 1 FROM crew_members m
      JOIN crews c ON c.id = m.crew_id
      WHERE m.user_id = u.id AND m.status = 'active'
        AND c.status IN ('forming', 'active', 'paused')
  )
ORDER BY u.id;

-- name: RecordCrewMatch :exec
INSERT INTO crew_matches (user_id, crew_id)
VALUES (@user_id, @crew_id)
ON CONFLICT (user_id, matched_at) DO NOTHING;

-- name: ListRecentCrewMatchesForUser :many
SELECT crew_id, matched_at FROM crew_matches
WHERE user_id = @user_id AND matched_at > now() - interval '30 days'
ORDER BY matched_at DESC;

-- name: CreateCrewReport :one
INSERT INTO crew_reports (crew_id, reporter_id, message_id, reason)
VALUES (@crew_id, @reporter_id, sqlc.narg('message_id')::uuid, @reason)
RETURNING *;

-- name: ListCrewReports :many
SELECT r.*, c.status AS crew_status
FROM crew_reports r
JOIN crews c ON c.id = r.crew_id
WHERE (sqlc.narg('status')::text IS NULL OR r.status = sqlc.narg('status')::text)
ORDER BY r.created_at DESC
LIMIT @row_limit;

-- name: UpdateCrewReportStatus :one
UPDATE crew_reports SET status = @status::text WHERE id = @id RETURNING *;

-- name: CountOpenCrewReports :one
SELECT count(*) FROM crew_reports
WHERE crew_id = @crew_id AND status = 'open';

-- name: HasRecentDeclinedCrewInvite :one
-- A user who declined an invite inside the cooldown window is not
-- re-matched; invited_at is the decline timestamp's only proxy (the row's
-- status flips without a separate declined_at).
SELECT EXISTS (
    SELECT 1 FROM crew_members m
    JOIN crews c ON c.id = m.crew_id
    WHERE m.user_id = @user_id AND m.status = 'declined'
      AND m.invited_at > now() - make_interval(days => @cooldown_days::int)
);

-- name: ListCrewsDueForCheckin :many
-- Active crews whose last prompt is older than the check-in interval (or
-- never sent); the stamp written by MarkCrewCheckin makes replays skip them.
SELECT id FROM crews
WHERE status = 'active'
  AND (last_checkin_at IS NULL OR last_checkin_at < now() - make_interval(days => @interval_days::int))
ORDER BY id;

-- name: ListActiveCrewMemberGoals :many
-- Active members' declared goals for one crew; the check-in prompt rotates
-- through the union of these.
SELECT m.user_id, u.coaching_goals
FROM crew_members m
JOIN users u ON u.id = m.user_id
WHERE m.crew_id = @crew_id AND m.status = 'active';

-- name: MarkCrewCheckin :exec
UPDATE crews SET last_checkin_at = now() WHERE id = @id;
