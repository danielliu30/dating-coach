package analysis

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

// TestImageAnalysisOwnership covers the stored photo-analysis reads: the
// owner gets the detail back, anyone else is refused.
func TestImageAnalysisOwnership(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	svc := NewService(pool, db.New(pool), nil)
	userID, _ := insertConversation(t, pool)
	otherUser, _ := insertConversation(t, pool)

	saved, err := svc.SaveImageAnalysis(ctx, userID, MLImageAnalyzeRequest{
		Images: []MLImageRef{{Base64: "aGk=", MediaType: "image/png"}},
	}, MLImageAnalyzeResponse{
		ModelVersion: "image-heuristic-v1",
		Overall:      MLImageOverall{Summary: "1 of 1 inspected photos pass the resolution check."},
	})
	if err != nil {
		t.Fatalf("SaveImageAnalysis: %v", err)
	}
	if saved.ID == "" || saved.Result.ModelVersion != "image-heuristic-v1" {
		t.Fatalf("saved %+v", saved)
	}

	id, err := uuid.Parse(saved.ID)
	if err != nil {
		t.Fatalf("parse id %q: %v", saved.ID, err)
	}
	if _, err := svc.GetImageAnalysis(ctx, id, otherUser); !errors.Is(err, ErrForbidden) {
		t.Errorf("GetImageAnalysis(other user) error = %v, want ErrForbidden", err)
	}
	if _, err := svc.GetImageAnalysis(ctx, id, userID); err != nil {
		t.Errorf("GetImageAnalysis(owner) error = %v", err)
	}
}
