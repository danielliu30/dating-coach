package httpx

import "net/http"

const (
	MaxJSONBodyBytes       = 1 << 20
	MaxTranscriptBodyBytes = 16 << 20
	// Base64 image payloads for the analysis image routes; matches the
	// client_max_body_size nginx grants those paths.
	MaxImageBodyBytes = 16 << 20
)

func LimitRequestBody(maxBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			}
			next.ServeHTTP(w, r)
		})
	}
}
