package gemini

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/genai"

	"github.com/kidskoding/music-ai-agent/internal/agent"
)

// newTestPicker points the real SDK at a server that answers with reply and
// hands back the request body it got.
func newTestPicker(t *testing.T, reply string) (*Picker, *map[string]any) {
	t.Helper()
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/models/test-model:generateContent") {
			http.Error(w, "unexpected path "+r.URL.Path, http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":%q}]}}]}`, reply)
	}))
	t.Cleanup(srv.Close)
	client, err := genai.NewClient(context.Background(), &genai.ClientConfig{
		APIKey:      "test-key",
		Backend:     genai.BackendGeminiAPI,
		HTTPOptions: genai.HTTPOptions{BaseURL: srv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	return New(client, "test-model"), &got
}

var (
	recent     = []agent.Track{{ID: "r1", Title: "Midnight City", Artist: "M83", Features: &agent.Features{Energy: 0.71, Valence: 0.32}}}
	candidates = []agent.Track{
		{ID: "c1", Title: "Kids", Artist: "MGMT", Features: &agent.Features{Energy: 0.72, Valence: 0.45}},
		{ID: "c2", Title: "Mystery Track", Artist: "Someone"},
	}
)

func TestPickReturnsTheChosenTrackAndReason(t *testing.T) {
	p, req := newTestPicker(t, `{"track_id":"c1","reason":"Same synth lift as Midnight City."}`)

	got, reason, err := p.Pick(context.Background(), recent, candidates)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "c1" || reason != "Same synth lift as Midnight City." {
		t.Fatalf("got %s, %q", got.ID, reason)
	}

	config := (*req)["generationConfig"].(map[string]any)
	enum := config["responseSchema"].(map[string]any)["properties"].(map[string]any)["track_id"].(map[string]any)["enum"]
	if fmt.Sprint(enum) != "[c1 c2]" {
		t.Errorf("track_id enum: %v, want only the shortlist", enum)
	}
	text := fmt.Sprint((*req)["contents"])
	for _, want := range []string{"Midnight City by M83 (tense, energy 0.71, valence 0.32)", "track_id c1: Kids by MGMT", "track_id c2: Mystery Track by Someone (sound unknown)"} {
		if !strings.Contains(text, want) {
			t.Errorf("prompt is missing %q:\n%s", want, text)
		}
	}
}

func TestPickRejectsATrackOffTheShortlist(t *testing.T) {
	p, _ := newTestPicker(t, `{"track_id":"r1","reason":"Again!"}`)

	if _, _, err := p.Pick(context.Background(), recent, candidates); err == nil || !strings.Contains(err.Error(), "isn't on the shortlist") {
		t.Fatalf("err: %v", err)
	}
}

func TestPickRejectsAnUnreadableAnswer(t *testing.T) {
	p, _ := newTestPicker(t, `I'd go with Kids by MGMT.`)

	if _, _, err := p.Pick(context.Background(), recent, candidates); err == nil || !strings.Contains(err.Error(), "unreadable answer") {
		t.Fatalf("err: %v", err)
	}
}

func TestPickNeedsCandidates(t *testing.T) {
	p, _ := newTestPicker(t, `{}`)

	if _, _, err := p.Pick(context.Background(), recent, nil); err == nil {
		t.Fatal("picked from an empty shortlist")
	}
}
