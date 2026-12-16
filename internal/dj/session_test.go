package dj_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	zmb "github.com/zmb3/spotify/v2"

	"github.com/kidskoding/music-ai-agent/internal/agent"
	"github.com/kidskoding/music-ai-agent/internal/dj"
	"github.com/kidskoding/music-ai-agent/internal/reccobeats"
	"github.com/kidskoding/music-ai-agent/internal/spotify"
	"github.com/kidskoding/music-ai-agent/internal/store"
)

// fakeSpotify keeps a player with a queue, and answers the Web API calls
// the agent makes.
type fakeSpotify struct {
	mu       sync.Mutex
	titles   map[string]string
	top      []string
	playing  string
	progress time.Duration
	queue    []string
}

func (f *fakeSpotify) track(id string) map[string]any {
	return map[string]any{"id": id, "name": f.titles[id], "duration_ms": 180000, "artists": []any{map[string]any{"name": "Artist " + id}}}
}

func (f *fakeSpotify) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body any
	switch r.Method + " " + r.URL.Path {
	case "GET /me/player/currently-playing":
		body = map[string]any{"is_playing": true, "progress_ms": f.progress.Milliseconds(), "item": f.track(f.playing)}
	case "GET /me/top/tracks":
		var items []any
		for _, id := range f.top {
			items = append(items, f.track(id))
		}
		body = map[string]any{"items": items}
	case "GET /me/player/queue":
		items := []any{}
		for _, id := range f.queue {
			items = append(items, f.track(id))
		}
		body = map[string]any{"currently_playing": f.track(f.playing), "queue": items}
	case "POST /me/player/queue":
		f.queue = append(f.queue, strings.TrimPrefix(r.URL.Query().Get("uri"), "spotify:track:"))
		w.WriteHeader(http.StatusNoContent)
		return
	default:
		http.NotFound(w, r)
		return
	}
	_ = json.NewEncoder(w).Encode(body)
}

// listen sets the player to id at progress. next plays whatever is queued.
func (f *fakeSpotify) listen(id string, progress time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.playing, f.progress = id, progress
}

func (f *fakeSpotify) next() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.playing, f.progress, f.queue = f.queue[0], 0, f.queue[1:]
	return f.playing
}

func fakeReccoBeats(sound map[string]agent.Features) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var content []any
		for _, id := range strings.Split(r.URL.Query().Get("ids"), ",") {
			if f, ok := sound[id]; ok {
				content = append(content, map[string]any{
					"id":      "recco-" + id,
					"href":    "https://open.spotify.com/track/" + id,
					"energy":  f.Energy,
					"valence": f.Valence,
				})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"content": content})
	})
}

// TestASession runs the DJ against fake Spotify and ReccoBeats servers and
// a real SQLite log, through a listener who plays one pick and skips the
// next.
func TestASession(t *testing.T) {
	ctx := context.Background()
	sound := map[string]agent.Features{
		"rain":   {Energy: 0.2, Valence: 0.7},
		"tide":   {Energy: 0.25, Valence: 0.75},
		"embers": {Energy: 0.3, Valence: 0.65},
		"drift":  {Energy: 0.35, Valence: 0.7},
		"riot":   {Energy: 0.95, Valence: 0.2},
		"sprint": {Energy: 0.9, Valence: 0.8},
	}
	sp := &fakeSpotify{titles: map[string]string{}, top: []string{"riot", "tide", "sprint", "embers", "drift", "rain"}}
	for id := range sound {
		sp.titles[id] = strings.ToUpper(id[:1]) + id[1:]
	}
	spotifyAPI := httptest.NewServer(sp)
	defer spotifyAPI.Close()
	reccoAPI := httptest.NewServer(fakeReccoBeats(sound))
	defer reccoAPI.Close()

	log, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()

	var out bytes.Buffer
	clock := time.Date(2026, 12, 16, 21, 0, 0, 0, time.UTC)
	d := &dj.DJ{
		Player:   spotify.NewClient(spotifyAPI.Client(), zmb.WithBaseURL(spotifyAPI.URL+"/")),
		Features: reccobeats.New(reccoAPI.Client(), reccoAPI.URL+"/v1"),
		Log:      log,
		Memory:   agent.NewMemory(rand.New(rand.NewPCG(7, 7))),
		Out:      &out,
		Session:  "evening",
		Interval: 10 * time.Second,
		Now:      func() time.Time { return clock },
	}
	step := func(minutes int) {
		t.Helper()
		clock = clock.Add(time.Duration(minutes) * time.Minute)
		if err := d.Step(ctx); err != nil {
			t.Fatal(err)
		}
	}

	sp.listen("rain", 0)
	step(0)
	sp.listen("rain", 175*time.Second)
	step(3)
	first := sp.next()
	step(0)
	sp.listen(first, 20*time.Second)
	step(1)
	second := sp.next()
	step(0)
	t.Logf("\n%s", out.String())

	if strings.Contains(first+second, "riot") || strings.Contains(first+second, "sprint") {
		t.Errorf("played %s then %s after a calm track", first, second)
	}
	skipped, err := log.SkippedSince(ctx, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(skipped) != fmt.Sprintf("[%s]", first) {
		t.Errorf("skipped %v, want [%s]", skipped, first)
	}
	if len(sp.queue) != 1 || sp.queue[0] == first {
		t.Errorf("queue %v after skipping %s", sp.queue, first)
	}
}
