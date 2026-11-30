package db

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestImageAnalysisRoundTrip inserts a user plus an image analysis and reads
// it back through the detail and list queries, including the jsonb payloads.
func TestImageAnalysisRoundTrip(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	q := New(pool)
	ctx := context.Background()

	var userID uuid.UUID
	if err := pool.QueryRow(ctx,
		`INSERT INTO users (email, password_hash, display_name) VALUES ($1, 'hash', 'photog') RETURNING id`,
		uuid.NewString()+"@example.test").Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", userID)
	})

	images := json.RawMessage(`[{"url":null,"base64":"aGk=","media_type":"image/png"}]`)
	result := json.RawMessage(`{"model_version":"image-heuristic-v1","images":[],"overall":{"summary":"1 of 1 inspected photos pass.","strengths":[],"improvements":[]}}`)
	created, err := q.CreateImageAnalysis(ctx, CreateImageAnalysisParams{
		UserID:       userID,
		Preferences:  "someone kind",
		Images:       images,
		Result:       result,
		ModelVersion: "image-heuristic-v1",
	})
	if err != nil {
		t.Fatalf("create image analysis: %v", err)
	}

	got, err := q.GetImageAnalysis(ctx, created.ID)
	if err != nil {
		t.Fatalf("get image analysis: %v", err)
	}
	// jsonb normalizes key order and whitespace, so compare decoded values.
	for _, pair := range [][2]json.RawMessage{{images, got.Images}, {result, got.Result}} {
		var want, gotVal any
		if err := json.Unmarshal(pair[0], &want); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(pair[1], &gotVal); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(want, gotVal) {
			t.Fatalf("payload did not round-trip: want %s got %s", pair[0], pair[1])
		}
	}

	rows, err := q.ListImageAnalysesForUser(ctx, ListImageAnalysesForUserParams{UserID: userID, Limit: 10})
	if err != nil {
		t.Fatalf("list image analyses: %v", err)
	}
	if len(rows) != 1 || rows[0].ID != created.ID || rows[0].ImageCount != 1 {
		t.Fatalf("unexpected list row: %+v", rows)
	}
	if rows[0].Summary != "1 of 1 inspected photos pass." {
		t.Fatalf("list summary = %q", rows[0].Summary)
	}
}
