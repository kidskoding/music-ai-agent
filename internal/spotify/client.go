// Package spotify reads what the listener is playing and their top tracks,
// and queues the next track.
package spotify

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/zmb3/spotify/v2"

	"github.com/kidskoding/music-ai-agent/internal/agent"
)

type Client struct {
	api *spotify.Client
}

func NewClient(httpClient *http.Client, opts ...spotify.ClientOption) *Client {
	return &Client{api: spotify.New(httpClient, append([]spotify.ClientOption{spotify.WithRetry(true)}, opts...)...)}
}

// NowPlaying returns the track playing now, or nil when nothing is, or when
// what's playing isn't a track, such as a podcast episode.
func (c *Client) NowPlaying(ctx context.Context) (*agent.Playback, error) {
	playing, err := c.api.PlayerCurrentlyPlaying(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading what's playing: %w", err)
	}
	if playing.Item == nil {
		return nil, nil
	}
	return &agent.Playback{
		Track:    toTrack(playing.Item.SimpleTrack),
		Progress: time.Duration(playing.Progress) * time.Millisecond,
		Duration: playing.Item.TimeDuration(),
	}, nil
}

// TopTracks returns the listener's most played tracks over the last month
// and the last six months, without duplicates.
func (c *Client) TopTracks(ctx context.Context) ([]agent.Track, error) {
	var out []agent.Track
	seen := map[string]bool{}
	for _, period := range []spotify.Range{spotify.ShortTermRange, spotify.MediumTermRange} {
		page, err := c.api.CurrentUsersTopTracks(ctx, spotify.Limit(50), spotify.Timerange(period))
		if err != nil {
			return nil, fmt.Errorf("reading top tracks: %w", err)
		}
		for _, t := range page.Tracks {
			if id := string(t.ID); id != "" && !seen[id] {
				seen[id] = true
				out = append(out, toTrack(t.SimpleTrack))
			}
		}
	}
	return out, nil
}

// Upcoming returns the IDs of the tracks waiting in the listener's queue.
func (c *Client) Upcoming(ctx context.Context) ([]string, error) {
	queue, err := c.api.GetQueue(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading the queue: %w", err)
	}
	ids := make([]string, len(queue.Items))
	for i, t := range queue.Items {
		ids[i] = string(t.ID)
	}
	return ids, nil
}

// Queue adds a track to the end of the listener's queue.
func (c *Client) Queue(ctx context.Context, trackID string) error {
	err := c.api.QueueSong(ctx, spotify.ID(trackID))
	var apiErr spotify.Error
	if errors.As(err, &apiErr) {
		switch apiErr.Status {
		case http.StatusNotFound:
			return errors.New("queueing a track: no active Spotify device. Start playback somewhere first")
		case http.StatusForbidden:
			return errors.New("queueing a track: Spotify only allows this for Premium accounts")
		}
	}
	if err != nil {
		return fmt.Errorf("queueing a track: %w", err)
	}
	return nil
}

func toTrack(t spotify.SimpleTrack) agent.Track {
	names := make([]string, len(t.Artists))
	for i, a := range t.Artists {
		names[i] = a.Name
	}
	return agent.Track{ID: string(t.ID), Title: t.Name, Artist: strings.Join(names, ", ")}
}
