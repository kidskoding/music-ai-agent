package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/joho/godotenv"
	"github.com/kidskoding/music-ai-agent/internal/agent"
	"github.com/kidskoding/music-ai-agent/internal/events"
	"github.com/kidskoding/music-ai-agent/internal/llm"
	"github.com/kidskoding/music-ai-agent/internal/spotify_api"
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

	spotifyClient, err := spotify_api.NewSpotifyClient(ctx)
	if err != nil {
		log.Fatalf("failed to create Spotify client: %v", err)
	}

	var lastProcessedTrackID string
	for {
		time.Sleep(15 * time.Second)
		currentTrack, err := spotifyClient.GetCurrentlyPlaying(ctx)
		if err != nil {
			log.Fatalf("please ensure you are playing music on Spotify! error: %v", err)
		}
		fmt.Printf("listening to: %s\n", currentTrack)

		if currentTrack.ID == lastProcessedTrackID {
			continue
		}

		availableTracks, err := spotifyClient.GetUserTopTracks(ctx)
		if err != nil {
			log.Fatalf("could not fetch top tracks: %v", err)
		}
		fmt.Printf("loaded %d tracks into the crate\n", len(availableTracks))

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

				err := spotifyClient.QueueTrack(ctx, selected.ID)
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
