package analysis

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type stubProber struct {
	got MLProbeRequest
	out MLProbeResponse
	err error
}

func (s *stubProber) CoachProbe(_ context.Context, in MLProbeRequest) (MLProbeResponse, error) {
	s.got = in
	return s.out, s.err
}

func probeRequest(t *testing.T, h *ProbeHandler, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.Post(rec, req)
	return rec
}

func TestProbeReturnsTypedProbes(t *testing.T) {
	prober := &stubProber{out: MLProbeResponse{
		ModelVersion: "v1",
		Probes:       []MLProbe{{Kind: "before-you-send", Text: "what do you want them to feel?"}},
	}}
	rec := probeRequest(t, NewProbeHandler(prober), `{"draft":"how was work?","thread":[{"sender":"self","body":"hi"},{"sender":"match","body":"hey"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if prober.got.Draft != "how was work?" || len(prober.got.Thread) != 2 {
		t.Fatalf("request %+v", prober.got)
	}
	if prober.got.Goal != "" {
		t.Fatalf("goal should be omitted when not sent, got %q", prober.got.Goal)
	}
	if prober.got.Thread[1].Position != 1 || prober.got.Thread[0].Sender != "self" {
		t.Fatalf("thread positions %+v", prober.got.Thread)
	}
	if !strings.Contains(rec.Body.String(), "before-you-send") {
		t.Fatalf("body %s", rec.Body.String())
	}
}

func TestProbeForwardsGoal(t *testing.T) {
	prober := &stubProber{}
	rec := probeRequest(t, NewProbeHandler(prober), `{"draft":"hi","goal":"  get to a first date  "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if prober.got.Goal != "get to a first date" {
		t.Fatalf("goal %q", prober.got.Goal)
	}
}

func TestProbeRejectsInvalidInput(t *testing.T) {
	h := NewProbeHandler(&stubProber{})
	for _, body := range []string{
		`{"draft":""}`,
		`{}`,
		`{"draft":"` + strings.Repeat("x", 4001) + `"}`,
		`{"draft":"hi","goal":"` + strings.Repeat("x", 2001) + `"}`,
		`{"draft":"hi","thread":[{"sender":"them","body":"hi"}]}`,
	} {
		if rec := probeRequest(t, h, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s: status %d", body[:40], rec.Code)
		}
	}
	thread := `{"draft":"hi","thread":[` + strings.Repeat(`{"sender":"self","body":"hi"},`, 50) + `{"sender":"self","body":"hi"}]}`
	if rec := probeRequest(t, h, thread); rec.Code != http.StatusBadRequest {
		t.Fatalf("51-message thread: status %d", rec.Code)
	}
}

func TestProbeUpstreamErrorIs500(t *testing.T) {
	h := NewProbeHandler(&stubProber{err: errors.New("ml down")})
	if rec := probeRequest(t, h, `{"draft":"hi"}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
}
