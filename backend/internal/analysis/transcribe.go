package analysis

import (
	"context"
	"net/http"
	"unicode/utf8"

	"github.com/danielliu30/dating-coach/backend/internal/httpx"
)

// maxTranscribePlatformChars mirrors ml-analyzer's ChatTranscribeRequest.platform.
const maxTranscribePlatformChars = 100

// Transcriber is the narrow ml-client seam the transcribe route needs;
// *MLClient satisfies it and tests stub it.
type Transcriber interface {
	TranscribeChat(ctx context.Context, in MLTranscribeRequest) (MLTranscribeResponse, error)
}

// SetTranscriber wires the analyzer behind POST /analysis/transcribe; cmd/api
// calls it once at startup. Without it the route is not mounted.
func (h *Handler) SetTranscriber(transcriber Transcriber) {
	h.transcriber = transcriber
}

// postTranscribe handles POST /transcribe: reads chat screenshots back into
// transcript messages for the customer to review. Nothing is stored - the
// response is returned to the caller as-is.
func (h *Handler) postTranscribe(w http.ResponseWriter, r *http.Request) {
	var in MLTranscribeRequest
	if err := httpx.Decode(r, &in); err != nil {
		httpx.DecodeError(w, err)
		return
	}
	if err := validateTranscribeInput(in); err != nil {
		respondErr(w, err, "invalid transcribe request")
		return
	}
	out, err := h.transcriber.TranscribeChat(r.Context(), in)
	if err != nil {
		respondErr(w, err, "could not transcribe images")
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func validateTranscribeInput(in MLTranscribeRequest) error {
	if err := validateImageRefs(in.Images); err != nil {
		return err
	}
	if utf8.RuneCountInString(in.Platform) > maxTranscribePlatformChars {
		return ErrInvalidInput
	}
	return nil
}
