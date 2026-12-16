package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/joho/godotenv"
	"github.com/kidskoding/music-ai-agent/internal/agent"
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

	configDir, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	dataDir := filepath.Join(configDir, "music-ai-agent")

	events, err := openStore(ctx, dataDir)
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = events.Close() }()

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
	skipped, err := events.SkippedSince(ctx, time.Now().AddDate(0, 0, -7))
	if err != nil {
		log.Fatal(err)
	}
	for _, id := range skipped {
		memory.Skipped(id)
	}

	clientID := os.Getenv("SPOTIFY_CLIENT_ID")
	if clientID == "" {
		log.Fatal("SPOTIFY_CLIENT_ID is not set")
	}
	redirectURI := os.Getenv("SPOTIFY_REDIRECT_URI")
	if redirectURI == "" {
		redirectURI = "http://127.0.0.1:8888/callback"
	}
	httpClient, err := spotify.Login(ctx, spotify.Config(clientID, redirectURI), filepath.Join(dataDir, "spotify-token.json"), func(loginURL string) {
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

		event := store.Event{
			SessionID: sessionID,
			TrackID:   selected.ID,
			TrackName: selected.Title,
			Reason:    reason,
			Time:      time.Now(),
		}
		if f := selected.Features; f != nil {
			event.Mood, event.Energy = string(f.Mood()), f.Energy
		}
		if err := events.Log(ctx, event); err != nil {
			log.Print(err)
		}
	}
}

// openStore logs to Databricks when it's configured, and to SQLite in
// dataDir otherwise.
func openStore(ctx context.Context, dataDir string) (*store.Store, error) {
	host := os.Getenv("DATABRICKS_HOST")
	if host == "" {
		return store.OpenSQLite(ctx, filepath.Join(dataDir, "events.db"))
	}
	httpPath, token := os.Getenv("DATABRICKS_HTTP_PATH"), os.Getenv("DATABRICKS_TOKEN")
	if httpPath == "" || token == "" {
		return nil, errors.New("DATABRICKS_HOST is set, so DATABRICKS_HTTP_PATH and DATABRICKS_TOKEN are needed too")
	}
	table := os.Getenv("DATABRICKS_TABLE")
	if table == "" {
		table = "agent_events"
	}
	return store.OpenDatabricks(ctx, host, httpPath, token, table)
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
