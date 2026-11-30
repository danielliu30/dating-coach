-- name: CreateImageAnalysis :one
INSERT INTO image_analyses (user_id, preferences, images, result, model_version)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: GetImageAnalysis :one
SELECT * FROM image_analyses WHERE id = $1;

-- name: ListImageAnalysesForUser :many
SELECT id, user_id, preferences, model_version, created_at,
       jsonb_array_length(images) AS image_count,
       coalesce((result->'overall'->>'summary')::text, '') AS summary
FROM image_analyses
WHERE user_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;
