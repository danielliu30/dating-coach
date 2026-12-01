package analysis

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/danielliu30/dating-coach/backend/internal/httpx"
)

// Bounds mirror ml-analyzer's ProbeRequest - the api validates first so bad
// input fails fast, and the analyzer re-validates fail-closed.
const (
	probeMaxDraftChars   = 4000
	probeMaxThreadChars  = 20_000
	probeMaxThreadMsgs   = 50
	probeMaxMessageChars = 4000
	probeMaxGoalChars    = 2000
)

// Prober is the narrow ml-client seam the probe handler needs; *MLClient
// satisfies it and tests stub it.
type Prober interface {
	CoachProbe(ctx context.Context, in MLProbeRequest) (MLProbeResponse, error)
}

// ProbeHandler serves POST /analysis/probe: pre-send coaching probes for an
// unsent draft. The response is open questions only - there is no
// suggested-text field anywhere in this contract.
type ProbeHandler struct {
	prober Prober
}

// NewProbeHandler builds the probe handler; cmd/api mounts its Routes.
func NewProbeHandler(prober Prober) *ProbeHandler {
	return &ProbeHandler{prober: prober}
}

// Post serves POST /analysis/probe; cmd/api mounts it directly so the
// served path is /api/v1/analysis/probe exactly (no mount trailing slash).
func (h *ProbeHandler) Post(w http.ResponseWriter, r *http.Request) {
	h.probe(w, r)
}

// ProbeInput is the decoded POST /analysis/probe body: the thread for context
// (positions are assigned by index), the client's unsent draft, and an
// optional goal the probes are aimed at.
type ProbeInput struct {
	Draft     string          `json:"draft"`
	Thread    []SubmitMessage `json:"thread"`
	MatchName string          `json:"match_name"`
	Goal      string          `json:"goal"`
}

// probe handles POST /: validates the draft and thread, assigns positions by
// index, and proxies to the analyzer.
func (h *ProbeHandler) probe(w http.ResponseWriter, r *http.Request) {
	var in ProbeInput
	if err := httpx.Decode(r, &in); err != nil {
		httpx.DecodeError(w, err)
		return
	}
	if err := validateProbeInput(in); err != nil {
		respondErr(w, err, "invalid probe request")
		return
	}
	mlIn := MLProbeRequest{Draft: in.Draft, MatchName: in.MatchName}
	for i, m := range in.Thread {
		mlIn.Thread = append(mlIn.Thread, MLMessage{Position: int32(i), Sender: m.Sender, Body: m.Body})
	}
	mlIn.Goal = strings.TrimSpace(in.Goal)
	out, err := h.prober.CoachProbe(r.Context(), mlIn)
	if err != nil {
		respondErr(w, err, "could not probe draft")
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func validateProbeInput(in ProbeInput) error {
	draftLen := utf8.RuneCountInString(in.Draft)
	if draftLen == 0 || draftLen > probeMaxDraftChars {
		return ErrInvalidInput
	}
	if utf8.RuneCountInString(strings.TrimSpace(in.Goal)) > probeMaxGoalChars {
		return ErrInvalidInput
	}
	if len(in.Thread) > probeMaxThreadMsgs {
		return ErrInvalidInput
	}
	total := 0
	for _, m := range in.Thread {
		if m.Sender != "self" && m.Sender != "match" {
			return ErrInvalidInput
		}
		total += utf8.RuneCountInString(m.Body)
		if utf8.RuneCountInString(m.Body) > probeMaxMessageChars || total > probeMaxThreadChars {
			return ErrInvalidInput
		}
	}
	return nil
}
