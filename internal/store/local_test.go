package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/kidskoding/music-ai-agent/internal/events"
	"github.com/kidskoding/music-ai-agent/internal/store"
)

func TestLocalStoreKeepsEvents(t *testing.T) {
	s := store.NewLocalStore()
	event := events.TrackEvent{
		SessionID: "test-session-123",
		TrackID:   "1",
		TrackName: "Morning Breeze",
		Mood:      "chill",
		Energy:    0.2,
		Reason:    "Test selection",
		Timestamp: time.Now(),
	}

	if err := s.LogLocalEvent(context.Background(), event); err != nil {
		t.Fatalf("LogLocalEvent: %v", err)
	}
	if len(s.Events) != 1 || s.Events[0] != event {
		t.Fatalf("events: %+v", s.Events)
	}
}
