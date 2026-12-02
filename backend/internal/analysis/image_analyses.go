package analysis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

// ImageAnalysisSummary is the history-list row for a stored photo analysis:
// enough to recognise it without shipping the image payloads.
type ImageAnalysisSummary struct {
	ID           string `json:"id"`
	CreatedAt    string `json:"created_at"`
	Preferences  string `json:"preferences"`
	ImageCount   int    `json:"image_count"`
	Summary      string `json:"summary"`
	ModelVersion string `json:"model_version"`
}

// ImageAnalysisDetail is the full stored photo analysis: the uploaded image
// refs (so the originals can be shown again) plus the analyzer verdict.
type ImageAnalysisDetail struct {
	ID           string                 `json:"id"`
	CreatedAt    string                 `json:"created_at"`
	Preferences  string                 `json:"preferences"`
	ModelVersion string                 `json:"model_version"`
	Images       []MLImageRef           `json:"images"`
	Result       MLImageAnalyzeResponse `json:"result"`
}

// SaveImageAnalysis stores a completed photo-feedback run for the user.
func (s *Service) SaveImageAnalysis(ctx context.Context, userID uuid.UUID, in MLImageAnalyzeRequest, out MLImageAnalyzeResponse) (ImageAnalysisDetail, error) {
	images, err := json.Marshal(in.Images)
	if err != nil {
		return ImageAnalysisDetail{}, fmt.Errorf("marshal images: %w", err)
	}
	result, err := json.Marshal(out)
	if err != nil {
		return ImageAnalysisDetail{}, fmt.Errorf("marshal result: %w", err)
	}
	row, err := s.queries.CreateImageAnalysis(ctx, db.CreateImageAnalysisParams{
		UserID:       userID,
		Preferences:  in.Preferences,
		Images:       images,
		Result:       result,
		ModelVersion: out.ModelVersion,
	})
	if err != nil {
		return ImageAnalysisDetail{}, fmt.Errorf("save image analysis: %w", err)
	}
	return imageAnalysisDetailOf(row)
}

// ListImageAnalyses returns a page of the user's stored photo analyses,
// newest first, without the image payloads.
func (s *Service) ListImageAnalyses(ctx context.Context, userID uuid.UUID, limit, offset int32) ([]ImageAnalysisSummary, error) {
	if limit <= 0 {
		limit = defaultListLimit
	}
	rows, err := s.queries.ListImageAnalysesForUser(ctx, db.ListImageAnalysesForUserParams{
		UserID: userID,
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("list image analyses: %w", err)
	}
	out := make([]ImageAnalysisSummary, 0, len(rows))
	for _, row := range rows {
		out = append(out, ImageAnalysisSummary{
			ID:           row.ID.String(),
			CreatedAt:    row.CreatedAt.UTC().Format(time.RFC3339),
			Preferences:  row.Preferences,
			ImageCount:   int(row.ImageCount),
			Summary:      row.Summary,
			ModelVersion: row.ModelVersion,
		})
	}
	return out, nil
}

// GetImageAnalysis returns one stored photo analysis, provided userID owns it.
func (s *Service) GetImageAnalysis(ctx context.Context, imageAnalysisID, userID uuid.UUID) (ImageAnalysisDetail, error) {
	row, err := s.queries.GetImageAnalysis(ctx, imageAnalysisID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ImageAnalysisDetail{}, ErrNotFound
		}
		return ImageAnalysisDetail{}, fmt.Errorf("get image analysis: %w", err)
	}
	if row.UserID != userID {
		return ImageAnalysisDetail{}, ErrForbidden
	}
	return imageAnalysisDetailOf(row)
}

func imageAnalysisDetailOf(row db.ImageAnalysis) (ImageAnalysisDetail, error) {
	var images []MLImageRef
	if err := json.Unmarshal(row.Images, &images); err != nil {
		return ImageAnalysisDetail{}, fmt.Errorf("decode stored images: %w", err)
	}
	var result MLImageAnalyzeResponse
	if err := json.Unmarshal(row.Result, &result); err != nil {
		return ImageAnalysisDetail{}, fmt.Errorf("decode stored result: %w", err)
	}
	return ImageAnalysisDetail{
		ID:           row.ID.String(),
		CreatedAt:    row.CreatedAt.UTC().Format(time.RFC3339),
		Preferences:  row.Preferences,
		ModelVersion: row.ModelVersion,
		Images:       images,
		Result:       result,
	}, nil
}
