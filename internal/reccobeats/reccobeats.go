// Package reccobeats reads audio features from ReccoBeats, a free API that
// still serves them for Spotify tracks. Spotify closed its own audio
// features endpoint to new apps in November 2024.
package reccobeats

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"

	"github.com/kidskoding/music-ai-agent/internal/agent"
)

const DefaultURL = "https://api.reccobeats.com/v1"

// batchSize is the most IDs ReccoBeats accepts in one request.
const batchSize = 40

type Client struct {
	http    *http.Client
	baseURL string

	mu    sync.Mutex
	known map[string]*agent.Features
}

func New(httpClient *http.Client, baseURL string) *Client {
	return &Client{http: httpClient, baseURL: strings.TrimSuffix(baseURL, "/"), known: map[string]*agent.Features{}}
}

// Features looks up Spotify track IDs and returns the features ReccoBeats
// has, keyed by ID. Tracks it doesn't know are left out. Answers are
// cached, including misses, so each track is asked about once.
func (c *Client) Features(ctx context.Context, ids []string) (map[string]agent.Features, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var missing []string
	for _, id := range ids {
		if _, ok := c.known[id]; !ok && id != "" {
			missing = append(missing, id)
		}
	}
	for start := 0; start < len(missing); start += batchSize {
		batch := missing[start:min(start+batchSize, len(missing))]
		found, err := c.fetch(ctx, batch)
		if err != nil {
			return nil, err
		}
		for _, id := range batch {
			if f, ok := found[id]; ok {
				c.known[id] = &f
			} else {
				c.known[id] = nil
			}
		}
	}

	out := map[string]agent.Features{}
	for _, id := range ids {
		if f := c.known[id]; f != nil {
			out[id] = *f
		}
	}
	return out, nil
}

type response struct {
	Content []struct {
		Href    string  `json:"href"`
		Energy  float64 `json:"energy"`
		Valence float64 `json:"valence"`
	} `json:"content"`
}

func (c *Client) fetch(ctx context.Context, ids []string) (map[string]agent.Features, error) {
	u := c.baseURL + "/audio-features?" + url.Values{"ids": {strings.Join(ids, ",")}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reccobeats: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		if wait := resp.Header.Get("Retry-After"); wait != "" {
			return nil, fmt.Errorf("reccobeats: %s, retry after %ss", resp.Status, wait)
		}
		return nil, fmt.Errorf("reccobeats: %s", resp.Status)
	}

	var body response
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("reccobeats: reading response: %w", err)
	}

	// Results come back with ReccoBeats' own IDs; the Spotify ID is only in href.
	out := map[string]agent.Features{}
	for _, item := range body.Content {
		link, err := url.Parse(item.Href)
		if err != nil {
			continue
		}
		out[path.Base(link.Path)] = agent.Features{Energy: item.Energy, Valence: item.Valence}
	}
	return out, nil
}
