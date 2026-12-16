package dj_test

import (
	"bytes"
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kidskoding/music-ai-agent/internal/agent"
	"github.com/kidskoding/music-ai-agent/internal/dj"
	"github.com/kidskoding/music-ai-agent/internal/store"
)

type player struct {
	playing  *agent.Playback
	top      []agent.Track
	upcoming []string
	queued   []string
	queueErr error
}

func (p *player) NowPlaying(context.Context) (*agent.Playback, error) { return p.playing, nil }
func (p *player) TopTracks(context.Context) ([]agent.Track, error)    { return p.top, nil }
func (p *player) Upcoming(context.Context) ([]string, error)          { return p.upcoming, nil }

func (p *player) Queue(_ context.Context, id string) error {
	if p.queueErr != nil {
		return p.queueErr
	}
	p.queued = append(p.queued, id)
	return nil
}

func (p *player) play(t agent.Track, progress time.Duration) {
	p.playing = &agent.Playback{Track: t, Progress: progress, Duration: 3 * time.Minute}
}

type features map[string]agent.Features

func (f features) Features(_ context.Context, ids []string) (map[string]agent.Features, error) {
	out := map[string]agent.Features{}
	for _, id := range ids {
		if v, ok := f[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}

type picker struct {
	shortlists [][]string
	err        error
}

func (p *picker) Pick(_ context.Context, _, candidates []agent.Track) (agent.Track, string, error) {
	ids := make([]string, len(candidates))
	for i, t := range candidates {
		ids[i] = t.ID
	}
	p.shortlists = append(p.shortlists, ids)
	if p.err != nil {
		return agent.Track{}, "", p.err
	}
	return candidates[0], "Same warm mood.", nil
}

type events []store.Event

func (e *events) Log(_ context.Context, ev store.Event) error {
	*e = append(*e, ev)
	return nil
}

var (
	calm  = agent.Track{ID: "calm", Title: "Calm", Artist: "A"}
	soft  = agent.Track{ID: "soft", Title: "Soft", Artist: "B"}
	loud  = agent.Track{ID: "loud", Title: "Loud", Artist: "C"}
	warm  = agent.Track{ID: "warm", Title: "Warm", Artist: "D"}
	sound = features{
		"calm": {Energy: 0.2, Valence: 0.7},
		"soft": {Energy: 0.25, Valence: 0.65},
		"loud": {Energy: 0.95, Valence: 0.3},
		"warm": {Energy: 0.5, Valence: 0.8},
	}
)

func newDJ(p *player, pk dj.Picker) (*dj.DJ, *events, *bytes.Buffer) {
	log, out := &events{}, &bytes.Buffer{}
	clock := time.Date(2026, 12, 16, 21, 4, 5, 0, time.UTC)
	return &dj.DJ{
		Player:   p,
		Features: sound,
		Picker:   pk,
		Log:      log,
		Memory:   agent.NewMemory(rand.New(rand.NewPCG(1, 2))),
		Out:      out,
		Session:  "s1",
		Interval: 10 * time.Second,
		Now:      func() time.Time { return clock },
	}, log, out
}

func step(t *testing.T, d *dj.DJ) {
	t.Helper()
	if err := d.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestQueuesTheClosestTrackWhenOneStarts(t *testing.T) {
	p := &player{top: []agent.Track{loud, soft, calm}}
	pk := &picker{}
	d, _, out := newDJ(p, pk)

	p.play(calm, 0)
	step(t, d)
	step(t, d)

	if !slices.Equal(p.queued, []string{"soft"}) {
		t.Fatalf("queued %v, want [soft] once", p.queued)
	}
	if !slices.Equal(pk.shortlists[0], []string{"soft", "loud"}) {
		t.Errorf("shortlist %v, want the closest first and the playing track left out", pk.shortlists[0])
	}
	want := "21:04:05  playing      Calm · A  (relaxed, energy 0.20)\n" +
		"21:04:05  queued       Soft · B  (relaxed, energy 0.25)\n" +
		"                       Same warm mood.\n"
	if out.String() != want {
		t.Errorf("output:\n%s\nwant:\n%s", out, want)
	}
}

func TestASkippedTrackIsLoggedAndNotPickedAgain(t *testing.T) {
	p := &player{top: []agent.Track{loud, soft, calm, warm}}
	d, log, out := newDJ(p, &picker{})

	p.play(calm, 0)
	step(t, d)
	p.play(soft, 30*time.Second)
	step(t, d)
	p.upcoming = []string{"warm"}
	p.play(loud, 0)
	step(t, d)

	if len(*log) != 2 || !(*log)[0].Skipped || (*log)[0].TrackID != "calm" {
		t.Fatalf("events: %+v", *log)
	}
	if e := (*log)[1]; e.TrackID != "soft" || !e.Skipped || e.Reason == "" || e.Mood != "relaxed" || e.SessionID != "s1" {
		t.Errorf("the DJ's own pick, skipped: %+v", e)
	}
	if !slices.Equal(p.queued, []string{"soft", "warm"}) {
		t.Errorf("queued %v, want soft and then warm", p.queued)
	}
	p.upcoming = nil
	p.play(loud, 3*time.Minute-time.Second)
	step(t, d)
	p.play(warm, 0)
	step(t, d)
	if len(p.queued) != 3 || p.queued[2] != "loud" {
		t.Errorf("queued %v, want loud again: a repeat beats queueing a skipped track", p.queued)
	}
	if !strings.Contains(out.String(), "skipped      Calm · A\n") {
		t.Errorf("output doesn't mention the skip:\n%s", out)
	}
}

func TestATrackThatPlaysToTheEndIsNotASkip(t *testing.T) {
	p := &player{top: []agent.Track{loud, soft, calm}}
	d, log, _ := newDJ(p, nil)

	p.play(calm, 0)
	step(t, d)
	p.play(calm, 3*time.Minute-8*time.Second)
	step(t, d)
	p.play(soft, 0)
	step(t, d)

	if len(*log) != 1 || (*log)[0].Skipped {
		t.Fatalf("events: %+v", *log)
	}
}

func TestWaitsWhileItsPickIsStillQueued(t *testing.T) {
	p := &player{top: []agent.Track{loud, soft, calm}}
	d, _, _ := newDJ(p, nil)

	p.play(calm, 0)
	step(t, d)
	p.upcoming = []string{"someone else's", p.queued[0]}
	p.play(loud, 0)
	step(t, d)

	if len(p.queued) != 1 {
		t.Fatalf("queued %v while its first pick was still waiting", p.queued)
	}
}

func TestPicksByMoodWhenThePickerFails(t *testing.T) {
	p := &player{top: []agent.Track{loud, soft}}
	d, _, out := newDJ(p, &picker{err: errors.New("gemini: quota exceeded")})

	p.play(calm, 0)
	step(t, d)

	if len(p.queued) != 1 {
		t.Fatalf("queued %v", p.queued)
	}
	if !strings.Contains(out.String(), "gemini: quota exceeded, so picking by mood instead") {
		t.Errorf("output:\n%s", out)
	}
}

func TestDryRunQueuesNothing(t *testing.T) {
	p := &player{top: []agent.Track{loud, soft}}
	d, _, out := newDJ(p, nil)
	d.DryRun = true

	p.play(calm, 0)
	step(t, d)

	if len(p.queued) != 0 {
		t.Fatalf("queued %v in a dry run", p.queued)
	}
	if !strings.Contains(out.String(), "would queue") {
		t.Errorf("output:\n%s", out)
	}
}

func TestRetriesQueueingOnTheNextPoll(t *testing.T) {
	p := &player{top: []agent.Track{loud, soft}, queueErr: errors.New("no active Spotify device")}
	d, _, _ := newDJ(p, nil)

	p.play(calm, 0)
	if err := d.Step(context.Background()); err == nil {
		t.Fatal("Step hid the queue error")
	}
	p.queueErr = nil
	step(t, d)

	if len(p.queued) != 1 {
		t.Fatalf("queued %v, want a retry once the player is back", p.queued)
	}
}

func TestRunShowsARepeatedErrorOnce(t *testing.T) {
	p := &player{top: []agent.Track{loud, soft}, queueErr: errors.New("no active Spotify device")}
	d, _, out := newDJ(p, nil)
	d.Interval = time.Millisecond
	p.play(calm, 0)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	d.Run(ctx)

	if n := strings.Count(out.String(), "no active Spotify device"); n != 1 {
		t.Errorf("error shown %d times:\n%s", n, out)
	}
}
