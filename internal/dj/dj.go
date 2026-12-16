// Package dj runs the agent: it watches what the listener plays, notices
// what they skip, and keeps one track queued that fits the mood.
package dj

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/kidskoding/music-ai-agent/internal/agent"
	"github.com/kidskoding/music-ai-agent/internal/store"
)

type Player interface {
	NowPlaying(ctx context.Context) (*agent.Playback, error)
	TopTracks(ctx context.Context) ([]agent.Track, error)
	Upcoming(ctx context.Context) ([]string, error)
	Queue(ctx context.Context, trackID string) error
}

type FeatureSource interface {
	Features(ctx context.Context, ids []string) (map[string]agent.Features, error)
}

type Picker interface {
	Pick(ctx context.Context, recent, candidates []agent.Track) (agent.Track, string, error)
}

type Log interface {
	Log(ctx context.Context, e store.Event) error
}

const (
	// poolAge is how long the top tracks are used before they're read again.
	poolAge = 30 * time.Minute
	// skipGrace allows for polling jitter: a track that changes with more
	// than one poll interval plus this much left was skipped.
	skipGrace = 5 * time.Second
	// shortlist is how many of the closest tracks the picker chooses from.
	shortlist = 12
)

// DJ keeps one track queued ahead of the listener and logs how each
// track went.
type DJ struct {
	Player   Player
	Features FeatureSource
	Picker   Picker // nil picks by mood and energy alone
	Log      Log
	Memory   *agent.Memory
	Out      io.Writer
	Session  string
	Interval time.Duration
	DryRun   bool
	Now      func() time.Time

	current   agent.Track
	started   time.Time
	left      time.Duration // how much of current was left at the last poll
	queuedFor string        // the track playing when the DJ last queued
	pending   string        // the DJ's last pick, until it starts playing
	reasons   map[string]string
	pool      []agent.Track
	poolRead  time.Time
	lastErr   string
}

// Run polls the player every Interval until ctx is done.
func (d *DJ) Run(ctx context.Context) {
	tick := time.NewTicker(d.Interval)
	defer tick.Stop()
	for {
		err := d.Step(ctx)
		if ctx.Err() != nil {
			return
		}
		// The same error every poll, like a stopped player, is shown once.
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		if msg != "" && msg != d.lastErr {
			d.say("error", msg)
		}
		d.lastErr = msg
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Step reads what's playing once, and queues the next track if the one
// playing is new.
func (d *DJ) Step(ctx context.Context) error {
	now, err := d.Player.NowPlaying(ctx)
	if err != nil || now == nil {
		return err
	}
	var errs []error
	if now.Track.ID != d.current.ID {
		if d.current.ID != "" {
			errs = append(errs, d.finish(ctx))
		}
		errs = append(errs, d.start(ctx, now.Track))
	}
	d.left = now.Duration - now.Progress
	if d.queuedFor != d.current.ID {
		err := d.queueNext(ctx)
		if err == nil {
			d.queuedFor = d.current.ID
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (d *DJ) start(ctx context.Context, t agent.Track) error {
	found, err := d.Features.Features(ctx, []string{t.ID})
	if f, ok := found[t.ID]; ok {
		t.Features = &f
	}
	d.current, d.started = t, d.Now()
	d.Memory.Played(t)
	if t.ID == d.pending {
		d.pending = ""
	}
	d.say("playing", describe(t))
	return err
}

func (d *DJ) finish(ctx context.Context) error {
	t := d.current
	skipped := d.left > d.Interval+skipGrace
	if skipped {
		d.Memory.Skipped(t.ID)
		d.say("skipped", t.String())
	}
	e := store.Event{
		SessionID: d.Session,
		TrackID:   t.ID,
		TrackName: t.Title,
		Skipped:   skipped,
		Reason:    d.reasons[t.ID],
		Time:      d.started,
	}
	if f := t.Features; f != nil {
		e.Mood, e.Energy = string(f.Mood()), f.Energy
	}
	delete(d.reasons, t.ID)
	return d.Log.Log(ctx, e)
}

func (d *DJ) queueNext(ctx context.Context) error {
	if d.pending != "" && !d.DryRun {
		upcoming, err := d.Player.Upcoming(ctx)
		if err != nil {
			return err
		}
		if slices.Contains(upcoming, d.pending) {
			return nil
		}
	}
	pool, err := d.topTracks(ctx)
	if err != nil {
		return err
	}
	next, reason, err := d.pick(ctx, pool)
	if err != nil {
		return err
	}
	if d.DryRun {
		d.say("would queue", describe(next))
	} else {
		if err := d.Player.Queue(ctx, next.ID); err != nil {
			return err
		}
		d.pending = next.ID
		d.say("queued", describe(next))
	}
	if d.reasons == nil {
		d.reasons = map[string]string{}
	}
	d.reasons[next.ID] = reason
	d.say("", reason)
	return nil
}

// topTracks returns the pool to pick from, reading it again when it's old.
// A failed read keeps the old pool if there is one.
func (d *DJ) topTracks(ctx context.Context) ([]agent.Track, error) {
	if d.pool != nil && d.Now().Sub(d.poolRead) < poolAge {
		return d.pool, nil
	}
	tracks, err := d.Player.TopTracks(ctx)
	if err != nil {
		if d.pool != nil {
			d.say("error", err.Error())
			return d.pool, nil
		}
		return nil, err
	}
	ids := make([]string, len(tracks))
	for i, t := range tracks {
		ids[i] = t.ID
	}
	found, err := d.Features.Features(ctx, ids)
	if err != nil {
		d.say("error", err.Error())
	}
	for i := range tracks {
		if f, ok := found[tracks[i].ID]; ok {
			tracks[i].Features = &f
		}
	}
	d.pool, d.poolRead = tracks, d.Now()
	return tracks, nil
}

// pick asks the picker to choose from the closest tracks, and picks by
// mood and energy alone when there's no picker or it fails.
func (d *DJ) pick(ctx context.Context, pool []agent.Track) (agent.Track, string, error) {
	if candidates := d.Memory.Candidates(pool); d.Picker != nil && len(candidates) > 0 {
		t, reason, err := d.Picker.Pick(ctx, d.Memory.Recent(), candidates[:min(shortlist, len(candidates))])
		if err == nil {
			return t, reason, nil
		}
		d.say("error", err.Error()+", so picking by mood instead")
	}
	t, ok := d.Memory.Pick(pool)
	if !ok {
		return agent.Track{}, "", errors.New("nothing left to queue: every other top track was skipped")
	}
	return t, "Closest in mood and energy to what you've been playing.", nil
}

func (d *DJ) say(what, text string) {
	stamp := "        "
	if what != "" {
		stamp = d.Now().Format("15:04:05")
	}
	_, _ = fmt.Fprintf(d.Out, "%s  %-11s  %s\n", stamp, what, text)
}

func describe(t agent.Track) string {
	if t.Features == nil {
		return t.String()
	}
	return fmt.Sprintf("%s  (%s, energy %.2f)", t, t.Features.Mood(), t.Features.Energy)
}
