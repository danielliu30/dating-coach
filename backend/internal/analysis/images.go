package analysis

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/danielliu30/dating-coach/backend/internal/httpx"
)

// Bounds mirror ml-analyzer's ImageAnalyzeRequest - the api validates first so
// bad input fails fast, and the analyzer re-validates fail-closed.
const (
	maxAnalysisImages        = 10
	maxImageBase64Chars      = 5_600_000
	maxImageURLChars         = 2000
	maxImagePreferencesChars = 2000
)

var imageMediaTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
	"image/gif":  true,
}

// ImageAnalyzer is the narrow ml-client seam the images route needs;
// *MLClient satisfies it and tests stub it.
type ImageAnalyzer interface {
	AnalyzeImages(ctx context.Context, in MLImageAnalyzeRequest) (MLImageAnalyzeResponse, error)
}

// SetImages wires the analyzer behind POST /analysis/images; cmd/api calls it
// once at startup. Without it the route is not mounted.
func (h *Handler) SetImages(analyzer ImageAnalyzer) {
	h.images = analyzer
}

// postImages handles POST /images: synchronous profile-photo feedback from the
// analyzer. Nothing is stored - the response is returned to the caller as-is.
func (h *Handler) postImages(w http.ResponseWriter, r *http.Request) {
	var in MLImageAnalyzeRequest
	if err := httpx.Decode(r, &in); err != nil {
		httpx.DecodeError(w, err)
		return
	}
	if err := validateImagesInput(in); err != nil {
		respondErr(w, err, "invalid images request")
		return
	}
	out, err := h.images.AnalyzeImages(r.Context(), in)
	if err != nil {
		respondErr(w, err, "could not analyze images")
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func validateImagesInput(in MLImageAnalyzeRequest) error {
	if err := validateImageRefs(in.Images); err != nil {
		return err
	}
	if utf8.RuneCountInString(in.Preferences) > maxImagePreferencesChars {
		return ErrInvalidInput
	}
	return nil
}

// validateImageRefs enforces the image-set bounds both image routes share:
// 1-10 entries, url XOR base64, https-only URLs, whitelisted media types.
func validateImageRefs(images []MLImageRef) error {
	if len(images) == 0 || len(images) > maxAnalysisImages {
		return ErrInvalidInput
	}
	for _, img := range images {
		hasURL := img.URL != ""
		hasBase64 := img.Base64 != ""
		if hasURL == hasBase64 {
			return ErrInvalidInput
		}
		if hasURL && (len(img.URL) > maxImageURLChars || !strings.HasPrefix(img.URL, "https://")) {
			return ErrInvalidInput
		}
		if len(img.Base64) > maxImageBase64Chars {
			return ErrInvalidInput
		}
		if img.MediaType != "" && !imageMediaTypes[img.MediaType] {
			return ErrInvalidInput
		}
	}
	return nil
}
