package main

import (
	"context"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/joho/godotenv"
	"github.com/kidskoding/music-ai-agent/internal/agent"
	"github.com/kidskoding/music-ai-agent/internal/events"
	"github.com/kidskoding/music-ai-agent/internal/gemini"
	"github.com/kidskoding/music-ai-agent/internal/reccobeats"
	"github.com/kidskoding/music-ai-agent/internal/spotify"
	"github.com/kidskoding/music-ai-agent/internal/store"
	"google.golang.org/genai"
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

	var picker *gemini.Picker
	if os.Getenv("GEMINI_API_KEY") == "" && os.Getenv("GOOGLE_API_KEY") == "" && os.Getenv("GOOGLE_GENAI_USE_VERTEXAI") == "" {
		fmt.Println("Gemini isn't set up, so tracks are picked by mood alone")
	} else {
		genaiClient, err := genai.NewClient(ctx, nil)
		if err != nil {
			log.Fatal(err)
		}
		picker = gemini.New(genaiClient, os.Getenv("GEMINI_MODEL"))
	}
	memory := agent.NewMemory(rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())))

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

		memory.Played(*currentTrack)
		selected, reason, ok := pick(ctx, picker, memory, availableTracks)
		if !ok {
			continue
		}
		fmt.Printf("selected %s\n", selected)
		fmt.Printf("reason: %s\n", reason)

		if err := spotifyClient.Queue(ctx, selected.ID); err != nil {
			log.Printf("failed to queue track: %v", err)
			continue
		}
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

// pick asks Gemini to choose from the closest candidates, and picks by
// mood alone when Gemini isn't set up or fails.
func pick(ctx context.Context, picker *gemini.Picker, memory *agent.Memory, pool []agent.Track) (agent.Track, string, bool) {
	if picker != nil {
		candidates := memory.Candidates(pool)
		t, reason, err := picker.Pick(ctx, memory.Recent(), candidates[:min(12, len(candidates))])
		if err == nil {
			return t, reason, true
		}
		log.Printf("%v; picking by mood instead", err)
	}
	t, ok := memory.Pick(pool)
	return t, "closest in mood and energy", ok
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
