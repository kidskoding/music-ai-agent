// Command music-ai-agent watches what you play on Spotify and keeps the next
// track queued, picked from your top tracks to match the mood.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"time"

	"github.com/joho/godotenv"
	"google.golang.org/genai"

	"github.com/kidskoding/music-ai-agent/internal/agent"
	"github.com/kidskoding/music-ai-agent/internal/dj"
	"github.com/kidskoding/music-ai-agent/internal/gemini"
	"github.com/kidskoding/music-ai-agent/internal/reccobeats"
	"github.com/kidskoding/music-ai-agent/internal/spotify"
	"github.com/kidskoding/music-ai-agent/internal/store"
)

func main() {
	interval := flag.Duration("interval", 10*time.Second, "how often to check what's playing")
	dryRun := flag.Bool("dry-run", false, "show what would be queued without queueing it")
	flag.Parse()
	log.SetFlags(0)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *interval, *dryRun); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}

func run(ctx context.Context, interval time.Duration, dryRun bool) error {
	if err := godotenv.Load(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	clientID := os.Getenv("SPOTIFY_CLIENT_ID")
	if clientID == "" {
		return errors.New("SPOTIFY_CLIENT_ID isn't set. Create an app at https://developer.spotify.com/dashboard and put its client ID in .env")
	}
	redirectURI := os.Getenv("SPOTIFY_REDIRECT_URI")
	if redirectURI == "" {
		redirectURI = "http://127.0.0.1:8888/callback"
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dataDir := filepath.Join(configDir, "music-ai-agent")

	events, err := openStore(ctx, dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = events.Close() }()

	picker, err := openPicker(ctx)
	if err != nil {
		return err
	}

	httpClient, err := spotify.Login(ctx, spotify.Config(clientID, redirectURI), filepath.Join(dataDir, "spotify-token.json"), func(loginURL string) {
		fmt.Println("Open this link to log in to Spotify:")
		fmt.Println(loginURL)
	})
	if err != nil {
		return err
	}

	memory := agent.NewMemory(rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())))
	skipped, err := events.SkippedSince(ctx, time.Now().AddDate(0, 0, -7))
	if err != nil {
		return err
	}
	for _, id := range skipped {
		memory.Skipped(id)
	}

	d := &dj.DJ{
		Player:   spotify.NewClient(httpClient),
		Features: reccobeats.New(&http.Client{Timeout: 10 * time.Second}, reccobeats.DefaultURL),
		Log:      events,
		Memory:   memory,
		Out:      os.Stdout,
		Session:  fmt.Sprintf("session-%d", time.Now().Unix()),
		Interval: interval,
		DryRun:   dryRun,
		Now:      time.Now,
	}
	// A nil *gemini.Picker in the interface would not compare equal to nil.
	if picker != nil {
		d.Picker = picker
	}
	fmt.Println("Listening. Play something on Spotify; Ctrl+C stops.")
	d.Run(ctx)
	return nil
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

// openPicker returns nil when Gemini isn't configured, so the DJ picks by
// mood and energy alone.
func openPicker(ctx context.Context) (*gemini.Picker, error) {
	vertex, _ := strconv.ParseBool(os.Getenv("GOOGLE_GENAI_USE_VERTEXAI"))
	if os.Getenv("GEMINI_API_KEY") == "" && os.Getenv("GOOGLE_API_KEY") == "" && !vertex {
		fmt.Println("GEMINI_API_KEY isn't set, so tracks are picked by mood and energy alone.")
		return nil, nil
	}
	client, err := genai.NewClient(ctx, nil)
	if err != nil {
		return nil, err
	}
	return gemini.New(client, os.Getenv("GEMINI_MODEL")), nil
}
