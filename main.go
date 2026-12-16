package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/joho/godotenv"
	"github.com/kidskoding/music-ai-agent/internal/agent"
	"github.com/kidskoding/music-ai-agent/internal/events"
	"github.com/kidskoding/music-ai-agent/internal/llm"
	"github.com/kidskoding/music-ai-agent/internal/reccobeats"
	"github.com/kidskoding/music-ai-agent/internal/spotify"
	"github.com/kidskoding/music-ai-agent/internal/store"
)

func main() {
	err := godotenv.Load()
	if err != nil {
		fmt.Printf("no .env file found! - error: %v\n", err)
	}

	ctx := context.Background()
	sessionID := fmt.Sprintf("session-%d", time.Now().Unix())

	var eventStore store.EventStore
	if os.Getenv("DATABRICKS_TOKEN") != "" {
		eventStore, err = store.NewDatabricksStore()
		if err != nil {
			fmt.Printf("failed to connect to Databricks: %v\n", err)
			return
		} else {
			fmt.Println("connected to Databricks Delta Lake")
		}
	} else {
		fmt.Println("no Databricks credentials found")
		return
	}

	llmClient, err := llm.NewLLMClient(ctx)
	if err != nil {
		log.Printf("gemini warning: %v", err)
	}

	clientID := os.Getenv("SPOTIFY_CLIENT_ID")
	if clientID == "" {
		log.Fatal("SPOTIFY_CLIENT_ID is not set")
	}
	redirectURI := os.Getenv("SPOTIFY_REDIRECT_URI")
	if redirectURI == "" {
		redirectURI = "http://127.0.0.1:8888/callback"
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	httpClient, err := spotify.Login(ctx, spotify.Config(clientID, redirectURI), filepath.Join(configDir, "music-ai-agent", "spotify-token.json"), func(loginURL string) {
		fmt.Println("log in to Spotify:", loginURL)
	})
	if err != nil {
		log.Fatal(err)
	}
	spotifyClient := spotify.NewClient(httpClient)

	features := reccobeats.New(&http.Client{Timeout: 10 * time.Second}, reccobeats.DefaultURL)

	var lastProcessedTrackID string
	for {
		time.Sleep(15 * time.Second)
		playback, err := spotifyClient.NowPlaying(ctx)
		if err != nil {
			log.Printf("%v", err)
			continue
		}
		if playback == nil {
			continue
		}
		currentTrack := &playback.Track
		fmt.Printf("listening to: %s\n", currentTrack)

		if currentTrack.ID == lastProcessedTrackID {
			continue
		}

		availableTracks, err := spotifyClient.TopTracks(ctx)
		if err != nil {
			log.Fatalf("could not fetch top tracks: %v", err)
		}
		fmt.Printf("loaded %d tracks into the crate\n", len(availableTracks))

		tracks := append([]agent.Track{*currentTrack}, availableTracks...)
		if err := attachFeatures(ctx, features, tracks); err != nil {
			log.Printf("could not get audio features: %v", err)
		}
		*currentTrack, availableTracks = tracks[0], tracks[1:]

		if llmClient != nil {
			history := []agent.Track{*currentTrack}
			targetMood := string(agent.Neutral)
			if currentTrack.Features != nil {
				targetMood = string(currentTrack.Features.Mood())
			}

			selected, reason, err := llmClient.SelectNextTrack(ctx, history, availableTracks, targetMood)
			if err != nil {
				fmt.Printf("LLM Error: %v\n", err)
				continue
			} else {
				fmt.Println("------------------------------------------------")
				fmt.Printf("selected %s\n", selected)
				fmt.Printf("reason: %s\n", reason)
				fmt.Println("------------------------------------------------")

				err := spotifyClient.Queue(ctx, selected.ID)
				if err != nil {
					log.Printf("failed to queue track: %v", err)
				} else {
					lastProcessedTrackID = currentTrack.ID

					if eventStore != nil {
						event := events.TrackEvent{
							SessionID: sessionID,
							TrackID:   selected.ID,
							TrackName: selected.Title,
							Skipped:   false,
							Reason:    reason,
							Timestamp: time.Now(),
						}
						if f := selected.Features; f != nil {
							event.Mood, event.Energy = string(f.Mood()), f.Energy
						}

						go func() {
							err := eventStore.LogEvent(ctx, event)
							if err != nil {
								log.Printf("failed to log Databricks: %v", err)
							} else {
								fmt.Println("event logged to Databricks")
							}
						}()
					}
				}
			}
		}
	}
}

func attachFeatures(ctx context.Context, source *reccobeats.Client, tracks []agent.Track) error {
	ids := make([]string, len(tracks))
	for i, t := range tracks {
		ids[i] = t.ID
	}
	found, err := source.Features(ctx, ids)
	if err != nil {
		return err
	}
	for i := range tracks {
		if f, ok := found[tracks[i].ID]; ok {
			tracks[i].Features = &f
		}
	}
	return nil
}
