package spotify_api

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/kidskoding/music-ai-agent/internal/agent"
	"github.com/zmb3/spotify/v2"
	spotifyauth "github.com/zmb3/spotify/v2/auth"
)

type Client struct {
	api *spotify.Client
}

const redirectURI = "http://127.0.0.1:8888/callback"

func NewSpotifyClient(ctx context.Context) (*Client, error) {
	clientID := os.Getenv("SPOTIFY_CLIENT_ID")
	clientSecret := os.Getenv("SPOTIFY_CLIENT_SECRET")

	if clientID == "" || clientSecret == "" {
		return nil, fmt.Errorf("missing SPOTIFY_CLIENT_ID or SPOTIFY_CLIENT_SECRET")
	}

	auth := spotifyauth.New(
		spotifyauth.WithClientID(clientID),
		spotifyauth.WithClientSecret(clientSecret),
		spotifyauth.WithRedirectURL(redirectURI),
		spotifyauth.WithScopes(
			spotifyauth.ScopeUserReadCurrentlyPlaying,
			spotifyauth.ScopeUserReadPlaybackState,
			spotifyauth.ScopeUserModifyPlaybackState,
			spotifyauth.ScopeUserTopRead,
		),
	)

	ch := make(chan *spotify.Client)

	completeAuth := func(w http.ResponseWriter, r *http.Request) {
		token, err := auth.Token(r.Context(), "random-state-string", r)
		if err != nil {
			http.Error(w, "couldn't get token", http.StatusForbidden)
			log.Fatal(err)
		}

		client := spotify.New(auth.Client(r.Context(), token))
		_, _ = fmt.Fprint(w, "login completed! you can close this tab")
		ch <- client
	}

	http.HandleFunc("/callback", completeAuth)

	go func() {
		fmt.Println("please log in to Spotify!: ", auth.AuthURL("random-state-string"))
		err := http.ListenAndServe(":8888", nil)
		if err != nil {
			log.Fatal(err)
		}
	}()

	client := <-ch
	return &Client{api: client}, nil
}

func (c *Client) GetUserTopTracks(ctx context.Context) ([]agent.Track, error) {
	limit := 50
	topTracks, err := c.api.CurrentUsersTopTracks(ctx, spotify.Limit(limit))
	if err != nil {
		return nil, err
	}

	var tracks []agent.Track
	for _, fullTrack := range topTracks.Tracks {
		tracks = append(tracks, agent.Track{
			ID:     string(fullTrack.ID),
			Title:  fullTrack.Name,
			Artist: fullTrack.Artists[0].Name,
		})
	}
	return tracks, nil
}

func (c *Client) GetCurrentlyPlaying(ctx context.Context) (*agent.Track, error) {
	currentlyPlaying, err := c.api.PlayerCurrentlyPlaying(ctx)

	if err != nil {
		return nil, err
	}

	if currentlyPlaying.Item == nil {
		return nil, fmt.Errorf("nothing playing")
	}

	fullTrack := currentlyPlaying.Item
	return &agent.Track{
		ID:     string(fullTrack.ID),
		Title:  fullTrack.Name,
		Artist: fullTrack.Artists[0].Name,
	}, nil
}

func (c *Client) QueueTrack(ctx context.Context, trackID string) error {
	uri := spotify.ID(trackID)
	return c.api.QueueSong(ctx, uri)
}
