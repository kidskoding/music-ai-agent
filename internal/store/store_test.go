package store_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kidskoding/music-ai-agent/internal/store"
)

func open(t *testing.T, path string) *store.Store {
	t.Helper()
	s, err := store.OpenSQLite(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestSkipsOutliveTheSession(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "Application Support", "events.db")
	now := time.Now()

	first := open(t, path)
	for _, e := range []store.Event{
		{SessionID: "s1", TrackID: "old", TrackName: "Old Skip", Skipped: true, Time: now.Add(-10 * 24 * time.Hour)},
		{SessionID: "s1", TrackID: "kept", TrackName: "Kept", Mood: "happy", Energy: 0.8, Reason: "fits", Time: now.Add(-time.Hour)},
		{SessionID: "s1", TrackID: "new", TrackName: "New Skip", Skipped: true, Time: now.Add(-time.Hour)},
	} {
		if err := first.Log(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	got, err := open(t, path).SkippedSince(ctx, now.Add(-7*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"new"}) {
		t.Fatalf("skipped this week = %v, want [new]", got)
	}
}

func TestOpenDatabricksChecksTheTableName(t *testing.T) {
	for _, table := range []string{"events; DROP TABLE x", "a.b.c.d", "1events", ""} {
		if _, err := store.OpenDatabricks(context.Background(), "host", "/path", "token", table); err == nil {
			t.Errorf("OpenDatabricks accepted table %q", table)
		}
	}
}
