package analysis

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/danielliu30/dating-coach/backend/internal/auth"
	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

type stubImageAnalyzer struct {
	got MLImageAnalyzeRequest
	out MLImageAnalyzeResponse
	err error
}

func (s *stubImageAnalyzer) AnalyzeImages(_ context.Context, in MLImageAnalyzeRequest) (MLImageAnalyzeResponse, error) {
	s.got = in
	return s.out, s.err
}

func imagesRequest(t *testing.T, h *Handler, body string, userID uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/images", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	principal := auth.Principal{UserID: userID, Email: "images@example.test", Role: "user", Scope: "session"}
	req = req.WithContext(auth.WithPrincipal(req.Context(), principal))
	rec := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, req)
	return rec
}

// imagesHandler wires a handler whose service can persist, for the tests that
// reach SaveImageAnalysis; skipped without TEST_DATABASE_URL via testPool.
func imagesHandler(t *testing.T, analyzer ImageAnalyzer) (*Handler, uuid.UUID) {
	t.Helper()
	pool := testPool(t)
	userID, _ := insertConversation(t, pool)
	svc := NewService(pool, db.New(pool), nil)
	h := NewHandler(svc, false)
	h.SetImages(analyzer)
	return h, userID
}

func TestImagesReturnsAnalyzerResponse(t *testing.T) {
	analyzer := &stubImageAnalyzer{out: MLImageAnalyzeResponse{
		ModelVersion: "image-heuristic-v1",
		Images:       []MLImageAssessment{{Index: 0, ClarityScore: 0.9, IsClear: true, Feedback: "sharp"}},
		Overall:      MLImageOverall{Summary: "1 of 1 inspected photos pass the resolution check."},
	}}
	h, userID := imagesHandler(t, analyzer)
	rec := imagesRequest(t, h, `{"images":[{"base64":"aGk=","media_type":"image/png"}],"preferences":"hiking"}`, userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if len(analyzer.got.Images) != 1 || analyzer.got.Images[0].Base64 != "aGk=" {
		t.Fatalf("request %+v", analyzer.got)
	}
	if analyzer.got.Preferences != "hiking" {
		t.Fatalf("preferences %q", analyzer.got.Preferences)
	}
	if !strings.Contains(rec.Body.String(), "image-heuristic-v1") {
		t.Fatalf("body %s", rec.Body.String())
	}

	// The run is stored under the caller, so it can be listed and reopened.
	ctx := context.Background()
	summaries, err := h.svc.ListImageAnalyses(ctx, userID, 10, 0)
	if err != nil || len(summaries) != 1 {
		t.Fatalf("ListImageAnalyses = %v, %v", summaries, err)
	}
	if summaries[0].ImageCount != 1 || summaries[0].Summary != "1 of 1 inspected photos pass the resolution check." {
		t.Fatalf("summary %+v", summaries[0])
	}
	detail, err := h.svc.GetImageAnalysis(ctx, uuid.MustParse(summaries[0].ID), userID)
	if err != nil {
		t.Fatalf("GetImageAnalysis: %v", err)
	}
	if detail.Images[0].Base64 != "aGk=" || detail.Result.Overall.Summary == "" {
		t.Fatalf("detail %+v", detail)
	}
}

func TestImagesAcceptsURLImage(t *testing.T) {
	analyzer := &stubImageAnalyzer{}
	h, userID := imagesHandler(t, analyzer)
	rec := imagesRequest(t, h, `{"images":[{"url":"https://photos.example/a.jpg"}]}`, userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if analyzer.got.Images[0].URL != "https://photos.example/a.jpg" {
		t.Fatalf("request %+v", analyzer.got)
	}
}

func TestImagesRequiresAuth(t *testing.T) {
	h := NewHandler(nil, false)
	h.SetImages(&stubImageAnalyzer{})
	req := httptest.NewRequest(http.MethodPost, "/images", strings.NewReader(`{"images":[{"base64":"aGk="}]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestImagesPostNotMountedWithoutAnalyzer(t *testing.T) {
	h := NewHandler(nil, false)
	rec := imagesRequest(t, h, `{"images":[{"base64":"aGk="}]}`, uuid.New())
	// GET /images is always mounted for the stored runs; without an analyzer
	// only POST is absent, which chi reports as 405.
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestImagesRejectsInvalidInput(t *testing.T) {
	analyzer := &stubImageAnalyzer{}
	h := NewHandler(nil, false)
	h.SetImages(analyzer)
	for _, body := range []string{
		`{}`,
		`{"images":[]}`,
		`{"images":[{"url":"https://a.example/x.jpg","base64":"aGk="}]}`,
		`{"images":[{}]}`,
		`{"images":[{"url":"http://a.example/x.jpg"}]}`,
		`{"images":[{"url":"https://a.example/x.jpg","media_type":"image/bmp"}]}`,
		`{"images":[{"base64":"` + strings.Repeat("a", maxImageBase64Chars+1) + `"}]}`,
		`{"images":[{"base64":"aGk="}],"preferences":"` + strings.Repeat("p", maxImagePreferencesChars+1) + `"}`,
	} {
		if rec := imagesRequest(t, h, body, uuid.New()); rec.Code != http.StatusBadRequest {
			t.Fatalf("body %.60s: status %d", body, rec.Code)
		}
	}
	many := `{"images":[` + strings.Repeat(`{"base64":"aGk="},`, maxAnalysisImages) + `{"base64":"aGk="}]}`
	if rec := imagesRequest(t, h, many, uuid.New()); rec.Code != http.StatusBadRequest {
		t.Fatalf("%d images: status %d", maxAnalysisImages+1, rec.Code)
	}
}

func TestImagesUpstreamErrorIs500(t *testing.T) {
	h := NewHandler(nil, false)
	h.SetImages(&stubImageAnalyzer{err: errors.New("ml down")})
	if rec := imagesRequest(t, h, `{"images":[{"base64":"aGk="}]}`, uuid.New()); rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
}
