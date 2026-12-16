package reccobeats

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kidskoding/music-ai-agent/internal/agent"
)

// fakeAPI answers like ReccoBeats for the tracks it knows and records the
// ids of each request.
type fakeAPI struct {
	mu       sync.Mutex
	known    map[string]agent.Features
	requests [][]string
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path != "/v1/audio-features" {
		http.NotFound(w, r)
		return
	}
	ids := strings.Split(r.URL.Query().Get("ids"), ",")
	if len(ids) > batchSize {
		http.Error(w, "too many ids", http.StatusBadRequest)
		return
	}
	f.requests = append(f.requests, ids)

	var items []string
	for i, id := range ids {
		if feat, ok := f.known[id]; ok {
			items = append(items, fmt.Sprintf(
				`{"id":"recco-%d","href":"https://open.spotify.com/track/%s","energy":%g,"valence":%g,"tempo":120.0}`,
				i, id, feat.Energy, feat.Valence))
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"content":[%s]}`, strings.Join(items, ","))
}

func newTestClient(t *testing.T, api http.Handler) *Client {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	return New(srv.Client(), srv.URL+"/v1/")
}

func TestFeaturesAreKeyedBySpotifyID(t *testing.T) {
	api := &fakeAPI{known: map[string]agent.Features{
		"4uLU6hMCjMI75M1A2tKUQC": {Energy: 0.82, Valence: 0.65},
	}}
	c := newTestClient(t, api)

	got, err := c.Features(context.Background(), []string{"4uLU6hMCjMI75M1A2tKUQC", "unknownTrack"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]agent.Features{"4uLU6hMCjMI75M1A2tKUQC": {Energy: 0.82, Valence: 0.65}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestFeaturesAreFetchedInBatchesAndCached(t *testing.T) {
	api := &fakeAPI{known: map[string]agent.Features{}}
	var ids []string
	for i := range 90 {
		id := fmt.Sprintf("track%02d", i)
		ids = append(ids, id)
		if i%2 == 0 {
			api.known[id] = agent.Features{Energy: 0.5, Valence: 0.5}
		}
	}
	c := newTestClient(t, api)

	got, err := c.Features(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 45 {
		t.Fatalf("got %d tracks, want 45", len(got))
	}
	if len(api.requests) != 3 {
		t.Fatalf("made %d requests for 90 ids, want 3", len(api.requests))
	}

	if _, err := c.Features(context.Background(), ids[:10]); err != nil {
		t.Fatal(err)
	}
	if len(api.requests) != 3 {
		t.Fatal("asked again about tracks it already looked up, including misses")
	}
}

func TestFeaturesReportsRateLimits(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))

	_, err := c.Features(context.Background(), []string{"a"})
	if err == nil || !strings.Contains(err.Error(), "retry after 30s") {
		t.Fatalf("err: %v", err)
	}
	if _, cached := c.known["a"]; cached {
		t.Fatal("cached a failed lookup as a miss")
	}
}
