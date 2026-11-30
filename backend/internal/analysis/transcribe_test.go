package analysis

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type stubTranscriber struct {
	got MLTranscribeRequest
	out MLTranscribeResponse
	err error
}

func (s *stubTranscriber) TranscribeChat(_ context.Context, in MLTranscribeRequest) (MLTranscribeResponse, error) {
	s.got = in
	return s.out, s.err
}

func transcribeRequest(t *testing.T, h *Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/transcribe", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, req)
	return rec
}

func TestTranscribeReturnsAnalyzerResponse(t *testing.T) {
	warning := "no messages read"
	transcriber := &stubTranscriber{out: MLTranscribeResponse{
		ModelVersion: "chat-transcribe-heuristic-v1",
		Messages:     []MLTranscribedMessage{{Sender: "self", Body: "hey"}},
		Warning:      &warning,
	}}
	h := NewHandler(nil, false)
	h.SetTranscriber(transcriber)
	rec := transcribeRequest(t, h, `{"images":[{"base64":"aGk=","media_type":"image/png"}],"platform":"hinge"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if len(transcriber.got.Images) != 1 || transcriber.got.Images[0].Base64 != "aGk=" {
		t.Fatalf("request %+v", transcriber.got)
	}
	if transcriber.got.Platform != "hinge" {
		t.Fatalf("platform %q", transcriber.got.Platform)
	}
	if !strings.Contains(rec.Body.String(), "chat-transcribe-heuristic-v1") {
		t.Fatalf("body %s", rec.Body.String())
	}
}

func TestTranscribeNotMountedWithoutTranscriber(t *testing.T) {
	h := NewHandler(nil, false)
	rec := transcribeRequest(t, h, `{"images":[{"base64":"aGk="}]}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestTranscribeRejectsInvalidInput(t *testing.T) {
	transcriber := &stubTranscriber{}
	h := NewHandler(nil, false)
	h.SetTranscriber(transcriber)
	for _, body := range []string{
		`{}`,
		`{"images":[]}`,
		`{"images":[{"url":"https://a.example/x.png","base64":"aGk="}]}`,
		`{"images":[{}]}`,
		`{"images":[{"url":"http://a.example/x.png"}]}`,
		`{"images":[{"base64":"aGk="}],"platform":"` + strings.Repeat("p", maxTranscribePlatformChars+1) + `"}`,
	} {
		if rec := transcribeRequest(t, h, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("body %.60s: status %d", body, rec.Code)
		}
	}
}

func TestTranscribeUpstreamErrorIs500(t *testing.T) {
	h := NewHandler(nil, false)
	h.SetTranscriber(&stubTranscriber{err: errors.New("ml down")})
	if rec := transcribeRequest(t, h, `{"images":[{"base64":"aGk="}]}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
}
