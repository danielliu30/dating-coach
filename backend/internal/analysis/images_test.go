package analysis

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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

func imagesRequest(t *testing.T, h *Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/images", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, req)
	return rec
}

func TestImagesReturnsAnalyzerResponse(t *testing.T) {
	analyzer := &stubImageAnalyzer{out: MLImageAnalyzeResponse{
		ModelVersion: "image-heuristic-v1",
		Images:       []MLImageAssessment{{Index: 0, ClarityScore: 0.9, IsClear: true, Feedback: "sharp"}},
		Overall:      MLImageOverall{Summary: "1 of 1 inspected photos pass the resolution check."},
	}}
	h := NewHandler(nil, false)
	h.SetImages(analyzer)
	rec := imagesRequest(t, h, `{"images":[{"base64":"aGk=","media_type":"image/png"}],"preferences":"hiking"}`)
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
}

func TestImagesAcceptsURLImage(t *testing.T) {
	analyzer := &stubImageAnalyzer{}
	h := NewHandler(nil, false)
	h.SetImages(analyzer)
	rec := imagesRequest(t, h, `{"images":[{"url":"https://photos.example/a.jpg"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if analyzer.got.Images[0].URL != "https://photos.example/a.jpg" {
		t.Fatalf("request %+v", analyzer.got)
	}
}

func TestImagesNotMountedWithoutAnalyzer(t *testing.T) {
	h := NewHandler(nil, false)
	rec := imagesRequest(t, h, `{"images":[{"base64":"aGk="}]}`)
	if rec.Code != http.StatusNotFound {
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
		if rec := imagesRequest(t, h, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("body %.60s: status %d", body, rec.Code)
		}
	}
	many := `{"images":[` + strings.Repeat(`{"base64":"aGk="},`, maxAnalysisImages) + `{"base64":"aGk="}]}`
	if rec := imagesRequest(t, h, many); rec.Code != http.StatusBadRequest {
		t.Fatalf("%d images: status %d", maxAnalysisImages+1, rec.Code)
	}
}

func TestImagesUpstreamErrorIs500(t *testing.T) {
	h := NewHandler(nil, false)
	h.SetImages(&stubImageAnalyzer{err: errors.New("ml down")})
	if rec := imagesRequest(t, h, `{"images":[{"base64":"aGk="}]}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
}
