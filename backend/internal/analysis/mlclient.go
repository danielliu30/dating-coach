package analysis

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"google.golang.org/api/idtoken"

	"github.com/danielliu30/dating-coach/backend/internal/coaching"
)

// MLRequest is the payload sent to the Python analyzer. It is intentionally
// model-agnostic: the LLM-prompt backend and a future fine-tuned model share it.
type MLRequest struct {
	ConversationID string `json:"conversation_id"`
	Platform       string `json:"platform"`
	MatchName      string `json:"match_name,omitempty"`
	// Preferences is the owner's users.dating_preferences text; omitted when blank
	// so the analyzer's default (untailored) path is taken.
	Preferences string `json:"preferences,omitempty"`
	// FocusAreas is the owner's users.coaching_goals: coaching-brain pillar keys
	// the analyzer scores in Overall.GoalScores. Omitted when empty.
	FocusAreas []string `json:"focus_areas,omitempty"`
	// Profile is the owner's self-reported dating profile, context for their
	// own goals; nil (omitted) when every field is empty.
	Profile *MLProfile `json:"profile,omitempty"`
	// SimilarConversations is the owner's most-similar past conversations,
	// retrieved from rag_chunks as longitudinal context for scoring; omitted
	// when empty so the analyzer takes its single-conversation path.
	SimilarConversations []MLSimilarConversation `json:"similar_conversations,omitempty"`
	// PriorState is the owner's coaching memory, digested from their past
	// analyses' patterns; nil (omitted) for a first assessment.
	PriorState *MLCoachingState `json:"prior_state,omitempty"`
	// ForceBackend asks the analyzer to score with the named backend instead of
	// the configured one; the daily token budget sets "heuristic" when spent.
	ForceBackend string      `json:"force_backend,omitempty"`
	Messages     []MLMessage `json:"messages"`
}

// MLCoachingState mirrors ml-analyzer's CoachingState: what the owner has
// already been told about themselves, so the scorer names recurrences instead
// of rediscovering them.
type MLCoachingState struct {
	OpenPatterns    []string           `json:"open_patterns,omitempty"`
	OpenReps        []MLRep            `json:"open_reps,omitempty"`
	PriorGoalScores map[string]float64 `json:"prior_goal_scores,omitempty"`
	FocusAreas      []string           `json:"focus_areas,omitempty"`
	LastAssessedAt  string             `json:"last_assessed_at,omitempty"`
	Trend           map[string]string  `json:"trend,omitempty"`
}

// MLRep mirrors ml-analyzer's Rep: an agency-safe drill assigned on a flagged
// pattern, verified on later analyses. Only non-terminal reps (assigned,
// in_progress) are carried into prior_state.
type MLRep struct {
	Pattern         string `json:"pattern"`
	Constraint      string `json:"constraint"`
	VerifyPositions int    `json:"verify_positions,omitempty"`
	Status          string `json:"status"`
}

// MLGoalScoreScore is the subset of an analyzer goal_score entry the digest
// needs: the pillar key and its score.
type MLGoalScoreScore struct {
	Goal  string  `json:"goal"`
	Score float64 `json:"score"`
}

// MLSimilarConversation mirrors the analyzer's similar_conversations entry:
// one retrieved past conversation the scorer reads as context.
type MLSimilarConversation struct {
	ConversationID string `json:"conversation_id"`
	Content        string `json:"content"`
}

// MLProfile mirrors ml-analyzer's UserProfile: the owner's users.dating_styles,
// phases_strong and phases_working_on vocabulary keys. The analyzer also
// accepts a bio and prompts, which the backend does not store.
type MLProfile struct {
	DatingStyles    []string `json:"dating_styles,omitempty"`
	PhasesStrong    []string `json:"phases_strong,omitempty"`
	PhasesWorkingOn []string `json:"phases_working_on,omitempty"`
}

// MLMessage is one transcript message as the analyzer expects it.
type MLMessage struct {
	Position int32  `json:"position"`
	Sender   string `json:"sender"`
	Body     string `json:"body"`
	SentAt   string `json:"sent_at"`
}

// MLResponse mirrors ml-analyzer's AnalyzeResponse schema.
type MLResponse struct {
	ModelVersion string        `json:"model_version"`
	Segments     []MLSegment   `json:"segments"`
	Overall      MLOverall     `json:"overall"`
	TokenUsage   *MLTokenUsage `json:"token_usage"`
}

// MLTokenUsage mirrors the analyzer's TokenUsage: what the completion cost.
type MLTokenUsage struct {
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	Source           string `json:"source"`
}

// MLSegment scores a contiguous run of messages, which is what the app
// highlights inline in the transcript.
type MLSegment struct {
	StartPosition   int32   `json:"start_position"`
	EndPosition     int32   `json:"end_position"`
	EngagementScore float64 `json:"engagement_score"`
	Label           string  `json:"label"`
	Comment         string  `json:"comment"`
}

// MLOverall is the conversation-level verdict shown at the top of the report.
// ReflectionQuestions and Patterns are the analyzer's inward-facing feedback
// (open questions for the customer and recurring behaviour named as an
// observation). Results stored before the analyzer emitted them, or from an
// analyzer that omits them, carry null for these keys, like any absent slice.
// GoalScores holds requested focus areas the analyzer could judge.
type MLOverall struct {
	EngagementScore     float64           `json:"engagement_score"`
	Summary             string            `json:"summary"`
	Strengths           []string          `json:"strengths"`
	Improvements        []string          `json:"improvements"`
	ReflectionQuestions []string          `json:"reflection_questions"`
	Patterns            []string          `json:"patterns"`
	Trajectory          map[string]string `json:"trajectory"`
	GoalScores          []MLGoalScore     `json:"goal_scores"`
	ProfileEvidence     json.RawMessage   `json:"profile_evidence,omitempty"`
}

// MLGoalScore scores the conversation against one coaching-brain pillar the
// customer chose to improve on (Goal is its key, Score is 0-1).
type MLGoalScore struct {
	Goal    string  `json:"goal"`
	Score   float64 `json:"score"`
	Comment string  `json:"comment"`
}

// MLEmbedRequest is the payload sent to the analyzer's /embed endpoint.
type MLEmbedRequest struct {
	Inputs []string `json:"inputs"`
}

// MLEmbedResponse mirrors ml-analyzer's EmbedResponse schema.
type MLEmbedResponse struct {
	Model      string      `json:"model"`
	Dims       int         `json:"dims"`
	Embeddings [][]float64 `json:"embeddings"`
}

// Embed asks the analyzer's /embed endpoint to embed a batch of texts;
// the worker uses it for RAG retrieval. Errors carry the response snippet like Analyze.
func (c *MLClient) Embed(ctx context.Context, in MLEmbedRequest) (MLEmbedResponse, error) {
	var out MLEmbedResponse
	if err := c.post(ctx, "/embed", in, &out); err != nil {
		return MLEmbedResponse{}, err
	}
	return out, nil
}

// SummarizeReviews asks ml-analyzer's /summarize/reviews to condense a coach's
// reviews; it satisfies coaching.ReviewSummarizer. Errors carry the response
// snippet like Analyze.
func (c *MLClient) SummarizeReviews(ctx context.Context, in coaching.ReviewSummaryRequest) (coaching.ReviewSummaryResult, error) {
	var out coaching.ReviewSummaryResult
	if err := c.post(ctx, "/summarize/reviews", in, &out); err != nil {
		return coaching.ReviewSummaryResult{}, err
	}
	return out, nil
}

// MLClient talks to the ml-analyzer service over HTTP only, so the ML component
// can be deployed, scaled and replaced independently.
type MLClient struct {
	baseURL string
	http    *http.Client
}

// NewMLClient returns a client for the analyzer at baseURL. The timeout bounds
// a whole scoring call, which can be slow when it goes through an LLM.
func NewMLClient(baseURL string, timeout time.Duration) *MLClient {
	return &MLClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Timeout: timeout},
	}
}

// NewAuthenticatedMLClient optionally attaches Google ID tokens for baseURL.
func NewAuthenticatedMLClient(ctx context.Context, baseURL string, timeout time.Duration, auth string) (*MLClient, error) {
	c := NewMLClient(baseURL, timeout)
	if auth == "google" {
		h, err := idtoken.NewClient(ctx, c.baseURL)
		if err != nil {
			return nil, fmt.Errorf("ML identity client: %w", err)
		}
		h.Timeout = timeout
		c.http = h
	}
	return c, nil
}

// Analyze scores one conversation by POSTing it to /analyze. Non-200 responses
// become errors carrying a snippet of the body, so the worker can record why a
// job failed. Called by Worker.Handle.
func (c *MLClient) Analyze(ctx context.Context, in MLRequest) (MLResponse, error) {
	var out MLResponse
	if err := c.post(ctx, "/analyze", in, &out); err != nil {
		return MLResponse{}, err
	}
	return out, nil
}

// post sends in as JSON to path and decodes a 200 response into out. Non-200
// responses become errors carrying a snippet of the body.
func (c *MLClient) post(ctx context.Context, path string, in any, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("encode ml request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build ml request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call ml service: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("ml service returned %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}

	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode ml response: %w", err)
	}
	return nil
}

// MLImageRef is one image for the analyzer's /analyze/images endpoint: inline
// base64 or an https URL, exactly one set (the analyzer re-validates fail-closed).
type MLImageRef struct {
	URL       string `json:"url,omitempty"`
	Base64    string `json:"base64,omitempty"`
	MediaType string `json:"media_type,omitempty"`
}

// MLImageAnalyzeRequest mirrors ml-analyzer's ImageAnalyzeRequest schema.
type MLImageAnalyzeRequest struct {
	Images      []MLImageRef `json:"images"`
	Preferences string       `json:"preferences,omitempty"`
}

// MLImageAssessment is the analyzer's verdict on one photo.
type MLImageAssessment struct {
	Index                int     `json:"index"`
	ClarityScore         float64 `json:"clarity_score"`
	IsClear              bool    `json:"is_clear"`
	SubjectFocusScore    float64 `json:"subject_focus_score"`
	IsCustomerFocalPoint bool    `json:"is_customer_focal_point"`
	Feedback             string  `json:"feedback"`
}

// MLImageOverall is the set-level summary of a photo assessment.
type MLImageOverall struct {
	Summary      string   `json:"summary"`
	Strengths    []string `json:"strengths"`
	Improvements []string `json:"improvements"`
}

// MLImageAnalyzeResponse mirrors ml-analyzer's ImageAnalyzeResponse schema.
type MLImageAnalyzeResponse struct {
	ModelVersion string              `json:"model_version"`
	Images       []MLImageAssessment `json:"images"`
	Overall      MLImageOverall      `json:"overall"`
}

// MLTranscribeRequest mirrors ml-analyzer's ChatTranscribeRequest schema.
type MLTranscribeRequest struct {
	Images   []MLImageRef `json:"images"`
	Platform string       `json:"platform,omitempty"`
}

// MLTranscribedMessage is one chat bubble read off a screenshot; Sender uses
// the analysis vocabulary (self/match).
type MLTranscribedMessage struct {
	Sender string `json:"sender"`
	Body   string `json:"body"`
}

// MLTranscribeResponse mirrors ml-analyzer's ChatTranscribeResponse schema;
// Note/Warning stay pointers so a null from the analyzer round-trips as null.
type MLTranscribeResponse struct {
	ModelVersion string                 `json:"model_version"`
	Messages     []MLTranscribedMessage `json:"messages"`
	Note         *string                `json:"note"`
	Warning      *string                `json:"warning"`
}

// MLProbeRequest is the payload sent to the analyzer's /coach/probe endpoint:
// the thread for context plus the client's unsent draft and optional goal.
// The response is
// open questions only - there is no suggested-text field anywhere in this
// contract: the client always writes their own messages.
type MLProbeRequest struct {
	Thread    []MLMessage `json:"thread,omitempty"`
	Draft     string      `json:"draft"`
	MatchName string      `json:"match_name,omitempty"`
	Goal      string      `json:"goal,omitempty"`
}

// MLProbe mirrors ml-analyzer's Probe schema: an open question of a given
// kind, optionally anchored to thread positions.
type MLProbe struct {
	Kind            string  `json:"kind"`
	Text            string  `json:"text"`
	AnchorPositions []int32 `json:"anchor_positions,omitempty"`
}

// MLProbeResponse mirrors ml-analyzer's ProbeResponse schema.
type MLProbeResponse struct {
	ModelVersion string    `json:"model_version"`
	Probes       []MLProbe `json:"probes"`
}

// AnalyzeImages asks the analyzer's /analyze/images endpoint to assess profile
// photos synchronously; nothing is stored. Errors carry the response snippet like Analyze.
func (c *MLClient) AnalyzeImages(ctx context.Context, in MLImageAnalyzeRequest) (MLImageAnalyzeResponse, error) {
	var out MLImageAnalyzeResponse
	if err := c.post(ctx, "/analyze/images", in, &out); err != nil {
		return MLImageAnalyzeResponse{}, err
	}
	return out, nil
}

// TranscribeChat asks the analyzer's /transcribe/chat endpoint to read chat
// screenshots back into transcript messages; nothing is stored. Errors carry
// the response snippet like Analyze.
func (c *MLClient) TranscribeChat(ctx context.Context, in MLTranscribeRequest) (MLTranscribeResponse, error) {
	var out MLTranscribeResponse
	if err := c.post(ctx, "/transcribe/chat", in, &out); err != nil {
		return MLTranscribeResponse{}, err
	}
	return out, nil
}

// CoachProbe asks the analyzer's /coach/probe endpoint for pre-send probes.
// Errors carry the response snippet like Analyze.
func (c *MLClient) CoachProbe(ctx context.Context, in MLProbeRequest) (MLProbeResponse, error) {
	var out MLProbeResponse
	if err := c.post(ctx, "/coach/probe", in, &out); err != nil {
		return MLProbeResponse{}, err
	}
	return out, nil
}
