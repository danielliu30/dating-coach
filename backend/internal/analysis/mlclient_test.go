package analysis

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMLClientAnalyzePostsJSONAndDecodes(t *testing.T) {
	var gotPath, gotContentType string
	var got MLRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotContentType = r.Header.Get("Content-Type")
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_ = json.NewEncoder(w).Encode(MLResponse{ModelVersion: "v1", Overall: MLOverall{Summary: "ok"}})
	}))
	defer srv.Close()

	out, err := NewMLClient(srv.URL+"/", time.Second).Analyze(context.Background(), MLRequest{ConversationID: "c", Platform: "hinge"})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if gotPath != "/analyze" || gotContentType != "application/json" {
		t.Fatalf("request went to %q with %q", gotPath, gotContentType)
	}
	if got.ConversationID != "c" || got.Platform != "hinge" {
		t.Fatalf("request body %+v", got)
	}
	if out.ModelVersion != "v1" || out.Overall.Summary != "ok" {
		t.Fatalf("response %+v", out)
	}
}

// TestMLOverallRoundTripsReflectionFields pins that the analyzer's
// reflection_questions, patterns and goal_scores survive decode -> re-encode, which is the
// path the worker uses to persist analysis_results.overall.
func TestMLOverallRoundTripsReflectionFields(t *testing.T) {
	wire := `{"engagement_score":0.4,"summary":"s","strengths":[],"improvements":["Message 2 got no reply."],` +
		`"reflection_questions":["Did you actually enjoy this conversation?"],` +
		`"patterns":["You sent about twice as many messages as they did in this conversation (4 to 2)."],` +
		`"goal_scores":[{"goal":"feedback","score":0.75,"comment":"Message 1 drew a long reply."}]}`
	var overall MLOverall
	if err := json.Unmarshal([]byte(wire), &overall); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(overall.ReflectionQuestions) != 1 || len(overall.Patterns) != 1 || len(overall.GoalScores) != 1 {
		t.Fatalf("decoded %+v, want one reflection question, one pattern and one goal score", overall)
	}
	stored, err := json.Marshal(overall)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"reflection_questions":["Did you actually enjoy this conversation?"]`,
		`"patterns":["You sent about twice as many messages as they did in this conversation (4 to 2)."]`,
		`"goal_scores":[{"goal":"feedback","score":0.75,"comment":"Message 1 drew a long reply."}]`,
	} {
		if !strings.Contains(string(stored), want) {
			t.Fatalf("persisted overall %s is missing %s", stored, want)
		}
	}
}

func TestMLClientEmbedPostsJSONAndDecodes(t *testing.T) {
	var gotPath, gotContentType string
	var got MLEmbedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotContentType = r.Header.Get("Content-Type")
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_ = json.NewEncoder(w).Encode(MLEmbedResponse{
			Model:      "e5-small",
			Dims:       2,
			Embeddings: [][]float64{{0.1, 0.2}, {0.3, 0.4}},
		})
	}))
	defer srv.Close()

	out, err := NewMLClient(srv.URL+"/", time.Second).Embed(context.Background(), MLEmbedRequest{Inputs: []string{"hello", "world"}})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if gotPath != "/embed" || gotContentType != "application/json" {
		t.Fatalf("request went to %q with %q", gotPath, gotContentType)
	}
	if len(got.Inputs) != 2 || got.Inputs[0] != "hello" || got.Inputs[1] != "world" {
		t.Fatalf("request body %+v", got)
	}
	if out.Model != "e5-small" || out.Dims != 2 || len(out.Embeddings) != 2 || out.Embeddings[1][1] != 0.4 {
		t.Fatalf("response %+v", out)
	}
}

func TestMLClientEmbedSurfacesNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"detail":"embed bad"}`, http.StatusUnprocessableEntity)
	}))
	defer srv.Close()

	_, err := NewMLClient(srv.URL, time.Second).Embed(context.Background(), MLEmbedRequest{Inputs: []string{"x"}})
	if err == nil || !strings.Contains(err.Error(), "422") || !strings.Contains(err.Error(), "embed bad") {
		t.Fatalf("got %v, want error carrying status and body snippet", err)
	}
}

func TestMLClientAnalyzeImagesPostsJSONAndDecodes(t *testing.T) {
	var gotPath string
	var got MLImageAnalyzeRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_ = json.NewEncoder(w).Encode(MLImageAnalyzeResponse{
			ModelVersion: "image-heuristic-v1",
			Images:       []MLImageAssessment{{Index: 0, ClarityScore: 0.8, IsClear: true}},
			Overall:      MLImageOverall{Summary: "ok"},
		})
	}))
	defer srv.Close()

	in := MLImageAnalyzeRequest{
		Images:      []MLImageRef{{Base64: "aGk=", MediaType: "image/png"}},
		Preferences: "hiking",
	}
	out, err := NewMLClient(srv.URL+"/", time.Second).AnalyzeImages(context.Background(), in)
	if err != nil {
		t.Fatalf("AnalyzeImages: %v", err)
	}
	if gotPath != "/analyze/images" {
		t.Fatalf("request went to %q", gotPath)
	}
	if len(got.Images) != 1 || got.Images[0].Base64 != "aGk=" || got.Preferences != "hiking" {
		t.Fatalf("request body %+v", got)
	}
	if out.ModelVersion != "image-heuristic-v1" || out.Overall.Summary != "ok" {
		t.Fatalf("response %+v", out)
	}
}

func TestMLClientAnalyzeImagesSurfacesNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"detail":"bad"}`, http.StatusUnprocessableEntity)
	}))
	defer srv.Close()

	_, err := NewMLClient(srv.URL, time.Second).AnalyzeImages(context.Background(), MLImageAnalyzeRequest{})
	if err == nil || !strings.Contains(err.Error(), "422") || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("got %v, want error carrying status and body snippet", err)
	}
}

func TestMLClientTranscribeChatPostsJSONAndDecodes(t *testing.T) {
	var gotPath string
	var got MLTranscribeRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_ = json.NewEncoder(w).Encode(MLTranscribeResponse{
			ModelVersion: "chat-transcribe-heuristic-v1",
			Messages:     []MLTranscribedMessage{{Sender: "self", Body: "hey"}},
		})
	}))
	defer srv.Close()

	in := MLTranscribeRequest{
		Images:   []MLImageRef{{Base64: "aGk=", MediaType: "image/png"}},
		Platform: "hinge",
	}
	out, err := NewMLClient(srv.URL+"/", time.Second).TranscribeChat(context.Background(), in)
	if err != nil {
		t.Fatalf("TranscribeChat: %v", err)
	}
	if gotPath != "/transcribe/chat" {
		t.Fatalf("request went to %q", gotPath)
	}
	if len(got.Images) != 1 || got.Images[0].Base64 != "aGk=" || got.Platform != "hinge" {
		t.Fatalf("request body %+v", got)
	}
	if out.ModelVersion != "chat-transcribe-heuristic-v1" || len(out.Messages) != 1 || out.Messages[0].Sender != "self" {
		t.Fatalf("response %+v", out)
	}
}

func TestMLClientTranscribeChatSurfacesNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"detail":"bad"}`, http.StatusUnprocessableEntity)
	}))
	defer srv.Close()

	_, err := NewMLClient(srv.URL, time.Second).TranscribeChat(context.Background(), MLTranscribeRequest{})
	if err == nil || !strings.Contains(err.Error(), "422") || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("got %v, want error carrying status and body snippet", err)
	}
}

func TestMLClientAnalyzeSurfacesNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"detail":"bad"}`, http.StatusUnprocessableEntity)
	}))
	defer srv.Close()

	_, err := NewMLClient(srv.URL, time.Second).Analyze(context.Background(), MLRequest{})
	if err == nil || !strings.Contains(err.Error(), "422") || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("got %v, want error carrying status and body snippet", err)
	}
}

func TestMLOverallPreservesOptionalProfileEvidence(t *testing.T) {
	const evidence = `{"rubric_version":"profile-v1","coverage":"eligible","engagement":{"level":"strong","self_positions":[2]}}`
	for _, tc := range []struct {
		name string
		wire string
		want string
	}{
		{"legacy", `{"summary":"original"}`, ""},
		{"current", `{"summary":"original","profile_evidence":` + evidence + `}`, evidence},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var overall MLOverall
			if err := json.Unmarshal([]byte(tc.wire), &overall); err != nil {
				t.Fatal(err)
			}
			stored, err := json.Marshal(overall)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(stored, &fields); err != nil {
				t.Fatal(err)
			}
			if got := string(fields["profile_evidence"]); got != tc.want {
				t.Fatalf("persisted profile_evidence = %s, want %s", got, tc.want)
			}
			if got := string(fields["summary"]); got != `"original"` {
				t.Fatalf("persisted summary = %s", got)
			}
		})
	}
}

// TestMLRequestPreferencesWireFormat pins the analyzer contract: preferences
// travel as the top-level "preferences" key and are omitted entirely when the
// user has not written any, so the analyzer takes its untailored path.
func TestMLRequestPreferencesWireFormat(t *testing.T) {
	with, err := json.Marshal(MLRequest{ConversationID: "c", Platform: "hinge", Preferences: "someone who hikes"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(with), `"preferences":"someone who hikes"`) {
		t.Fatalf("preferences missing from %s", with)
	}
	without, err := json.Marshal(MLRequest{ConversationID: "c", Platform: "hinge"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(without), "preferences") {
		t.Fatalf("blank preferences should be omitted, got %s", without)
	}
}

func TestMLRequestFocusAreasWireFormat(t *testing.T) {
	with, err := json.Marshal(MLRequest{ConversationID: "c", Platform: "hinge", FocusAreas: []string{"agency", "feedback"}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(with), `"focus_areas":["agency","feedback"]`) {
		t.Fatalf("focus_areas missing from %s", with)
	}
	for _, areas := range [][]string{nil, {}} {
		without, err := json.Marshal(MLRequest{ConversationID: "c", Platform: "hinge", FocusAreas: areas})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if strings.Contains(string(without), "focus_areas") {
			t.Fatalf("empty focus_areas should be omitted, got %s", without)
		}
	}
}

func TestMLRequestPriorStateWireFormat(t *testing.T) {
	with, err := json.Marshal(MLRequest{ConversationID: "c", Platform: "hinge",
		PriorState: &MLCoachingState{OpenPatterns: []string{"p1"}, FocusAreas: []string{"agency"}}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(with), `"prior_state":{"open_patterns":["p1"],"focus_areas":["agency"]}`) {
		t.Fatalf("prior_state missing from %s", with)
	}
	without, err := json.Marshal(MLRequest{ConversationID: "c", Platform: "hinge"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(without), "prior_state") {
		t.Fatalf("nil prior_state should be omitted, got %s", without)
	}
}

func TestMLCoachingStatePriorGoalScoresWireFormat(t *testing.T) {
	with, err := json.Marshal(MLCoachingState{
		OpenPatterns:    []string{"p1"},
		PriorGoalScores: map[string]float64{"agency": 0.8},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(with), `"prior_goal_scores":{"agency":0.8}`) {
		t.Fatalf("prior_goal_scores missing from %s", with)
	}
	without, err := json.Marshal(MLCoachingState{OpenPatterns: []string{"p1"}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(without), "prior_goal_scores") {
		t.Fatalf("empty prior_goal_scores should be omitted, got %s", without)
	}
}

func TestMLOverallRoundTripsTrajectory(t *testing.T) {
	var overall MLOverall
	if err := json.Unmarshal(
		[]byte(`{"engagement_score":0.5,"trajectory":{"You wrote about 2x as many words.":"recurring"}}`),
		&overall); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if overall.Trajectory["You wrote about 2x as many words."] != "recurring" {
		t.Fatalf("trajectory = %v", overall.Trajectory)
	}
}

func TestMLClientCoachProbePostsJSONAndDecodes(t *testing.T) {
	var gotPath string
	var got MLProbeRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_ = json.NewEncoder(w).Encode(MLProbeResponse{
			ModelVersion: "v1",
			Probes:       []MLProbe{{Kind: "before-you-send", Text: "what do you want them to feel?"}},
		})
	}))
	defer srv.Close()

	out, err := NewMLClient(srv.URL+"/", time.Second).CoachProbe(context.Background(), MLProbeRequest{
		Draft:  "how was work?",
		Thread: []MLMessage{{Position: 0, Sender: "self", Body: "hi"}},
	})
	if err != nil {
		t.Fatalf("CoachProbe: %v", err)
	}
	if gotPath != "/coach/probe" {
		t.Fatalf("request went to %q", gotPath)
	}
	if got.Draft != "how was work?" || len(got.Thread) != 1 || got.Thread[0].Position != 0 {
		t.Fatalf("request body %+v", got)
	}
	if out.ModelVersion != "v1" || len(out.Probes) != 1 || out.Probes[0].Kind != "before-you-send" {
		t.Fatalf("response %+v", out)
	}
}
