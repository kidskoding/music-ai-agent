package spotify

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zmb3/spotify/v2"
)

func newTestClient(t *testing.T, routes map[string]http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, ok := routes[r.Method+" "+r.URL.Path]
		if !ok {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return NewClient(srv.Client(), spotify.WithBaseURL(srv.URL+"/"))
}

func trackJSON(id, name string, artists ...string) string {
	var list []string
	for _, a := range artists {
		list = append(list, fmt.Sprintf(`{"name":%q}`, a))
	}
	return fmt.Sprintf(`{"id":%q,"name":%q,"duration_ms":215000,"artists":[%s]}`, id, name, strings.Join(list, ","))
}

func TestNowPlaying(t *testing.T) {
	c := newTestClient(t, map[string]http.HandlerFunc{
		"GET /me/player/currently-playing": func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprintf(w, `{"progress_ms":42000,"is_playing":true,"item":%s}`, trackJSON("t1", "Get Lucky", "Daft Punk", "Pharrell Williams"))
		},
	})

	got, err := c.NowPlaying(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Track.ID != "t1" || got.Track.String() != "Get Lucky · Daft Punk, Pharrell Williams" {
		t.Errorf("track: %+v", got.Track)
	}
	if got.Progress != 42*time.Second || got.Duration != 215*time.Second {
		t.Errorf("progress %v of %v", got.Progress, got.Duration)
	}
}

func TestNowPlayingWhenNothingIs(t *testing.T) {
	c := newTestClient(t, map[string]http.HandlerFunc{
		"GET /me/player/currently-playing": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		},
	})

	got, err := c.NowPlaying(context.Background())
	if err != nil || got != nil {
		t.Fatalf("got %+v, %v; want nothing playing", got, err)
	}
}

func TestTopTracksCombinesBothPeriods(t *testing.T) {
	c := newTestClient(t, map[string]http.HandlerFunc{
		"GET /me/top/tracks": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("limit") != "50" {
				t.Errorf("limit: %s", r.URL.Query().Get("limit"))
			}
			switch r.URL.Query().Get("time_range") {
			case "short_term":
				_, _ = fmt.Fprintf(w, `{"items":[%s,%s]}`, trackJSON("a", "A", "X"), trackJSON("b", "B", "Y"))
			case "medium_term":
				_, _ = fmt.Fprintf(w, `{"items":[%s,%s]}`, trackJSON("b", "B", "Y"), trackJSON("c", "C", "Z"))
			default:
				t.Errorf("time_range: %s", r.URL.Query().Get("time_range"))
			}
		},
	})

	got, err := c.TopTracks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, tr := range got {
		ids = append(ids, tr.ID)
	}
	if strings.Join(ids, ",") != "a,b,c" {
		t.Fatalf("ids: %v", ids)
	}
}

func TestUpcoming(t *testing.T) {
	c := newTestClient(t, map[string]http.HandlerFunc{
		"GET /me/player/queue": func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprintf(w, `{"currently_playing":%s,"queue":[%s,%s]}`, trackJSON("now", "Now", "X"), trackJSON("n1", "Next", "Y"), trackJSON("n2", "Later", "Z"))
		},
	})

	got, err := c.Upcoming(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"n1", "n2"}) {
		t.Fatalf("upcoming: %v", got)
	}
}

func TestQueue(t *testing.T) {
	var queued string
	c := newTestClient(t, map[string]http.HandlerFunc{
		"POST /me/player/queue": func(w http.ResponseWriter, r *http.Request) {
			queued = r.URL.Query().Get("uri")
			w.WriteHeader(http.StatusNoContent)
		},
	})

	if err := c.Queue(context.Background(), "t2"); err != nil {
		t.Fatal(err)
	}
	if queued != "spotify:track:t2" {
		t.Fatalf("queued %q", queued)
	}
}

func TestQueueExplainsCommonFailures(t *testing.T) {
	for status, want := range map[int]string{
		http.StatusNotFound:  "no active Spotify device",
		http.StatusForbidden: "Premium",
	} {
		c := newTestClient(t, map[string]http.HandlerFunc{
			"POST /me/player/queue": func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				_, _ = fmt.Fprintf(w, `{"error":{"status":%d,"message":"nope"}}`, status)
			},
		})
		if err := c.Queue(context.Background(), "t2"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("status %d: %v, want it to mention %q", status, err, want)
		}
	}
}
