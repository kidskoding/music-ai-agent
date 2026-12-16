package agent_test

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/kidskoding/music-ai-agent/internal/agent"
)

func track(id string, energy, valence float64) agent.Track {
	return agent.Track{ID: id, Title: "Track " + id, Artist: "Artist", Features: &agent.Features{Energy: energy, Valence: valence}}
}

func newMemory() *agent.Memory {
	return agent.NewMemory(rand.New(rand.NewPCG(1, 2)))
}

func ids(tracks []agent.Track) []string {
	var out []string
	for _, t := range tracks {
		out = append(out, t.ID)
	}
	return out
}

func TestMood(t *testing.T) {
	cases := []struct {
		energy, valence float64
		want            agent.Mood
	}{
		{0.8, 0.9, agent.Happy},
		{0.2, 0.8, agent.Relaxed},
		{0.9, 0.1, agent.Tense},
		{0.2, 0.2, agent.Sad},
		{0.5, 0.5, agent.Neutral},
	}
	for _, c := range cases {
		f := agent.Features{Energy: c.energy, Valence: c.valence}
		if got := f.Mood(); got != c.want {
			t.Errorf("energy %.1f valence %.1f: got %s, want %s", c.energy, c.valence, got, c.want)
		}
	}
}

func TestTargetFollowsTheLatestTracks(t *testing.T) {
	m := newMemory()
	if _, ok := m.Target(); ok {
		t.Fatal("empty memory has a target")
	}

	m.Played(track("old", 0.9, 0.9))
	m.Played(track("a", 0.1, 0.2))
	m.Played(agent.Track{ID: "unknown"})
	m.Played(track("b", 0.3, 0.4))
	m.Played(track("c", 0.2, 0.3))

	got, ok := m.Target()
	if !ok || !near(got.Energy, 0.2) || !near(got.Valence, 0.3) {
		t.Fatalf("target: %+v %v", got, ok)
	}
}

func TestCandidatesAreClosestToTheMoodFirst(t *testing.T) {
	m := newMemory()
	m.Played(track("now", 0.2, 0.2))

	pool := []agent.Track{
		track("loud", 0.9, 0.9),
		{ID: "unknown"},
		track("close", 0.25, 0.2),
		track("middle", 0.5, 0.5),
		track("now", 0.2, 0.2),
	}
	got := ids(m.Candidates(pool))
	want := []string{"close", "middle", "loud", "unknown"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestSkippedTracksNeverComeBack(t *testing.T) {
	m := newMemory()
	m.Skipped("b")
	m.Played(track("a", 0.5, 0.5))

	got := ids(m.Candidates([]agent.Track{track("a", 0.5, 0.5), track("b", 0.5, 0.5)}))
	if len(got) != 0 {
		t.Fatalf("got %v, want nothing", got)
	}
	if _, ok := m.Pick([]agent.Track{track("b", 0.5, 0.5)}); ok {
		t.Fatal("picked a skipped track")
	}
}

func TestRecentTracksRepeatOnlyWhenNothingElseIsLeft(t *testing.T) {
	m := newMemory()
	m.Played(track("a", 0.5, 0.5))
	m.Played(track("b", 0.5, 0.5))

	if got := ids(m.Candidates([]agent.Track{track("a", 0.5, 0.5), track("b", 0.5, 0.5), track("c", 0.1, 0.1)})); !slices.Equal(got, []string{"c"}) {
		t.Fatalf("with a fresh track left: %v", got)
	}
	if got := ids(m.Candidates([]agent.Track{track("a", 0.5, 0.5), track("b", 0.5, 0.5)})); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("with only recent tracks: %v, want the one not playing now", got)
	}
}

func TestPickFallsBackToAnotherMood(t *testing.T) {
	m := newMemory()
	m.Played(track("party", 0.9, 0.9))

	got, ok := m.Pick([]agent.Track{track("sad", 0.1, 0.1)})
	if !ok || got.ID != "sad" {
		t.Fatalf("got %v %v, want the only other track", got.ID, ok)
	}
}

func TestPickVariesAmongTheClosest(t *testing.T) {
	m := newMemory()
	m.Played(track("now", 0.5, 0.5))
	pool := []agent.Track{
		track("1", 0.5, 0.5), track("2", 0.5, 0.55), track("3", 0.55, 0.5),
		track("4", 0.45, 0.5), track("5", 0.5, 0.45), track("far", 0.0, 0.0),
	}

	seen := map[string]bool{}
	for range 100 {
		got, _ := m.Pick(pool)
		seen[got.ID] = true
	}
	if seen["far"] {
		t.Error("picked a track outside the shortlist")
	}
	if len(seen) < 3 {
		t.Errorf("only picked %v in 100 tries", seen)
	}
}

func TestPickNeverJumpsFarForVariety(t *testing.T) {
	m := newMemory()
	m.Played(track("calm", 0.2, 0.7))
	pool := []agent.Track{
		track("loud", 0.95, 0.2), track("close", 0.25, 0.75), track("bright", 0.9, 0.8),
		track("dark", 0.6, 0.1), track("fast", 0.8, 0.5),
	}

	for range 100 {
		if got, _ := m.Pick(pool); got.ID != "close" {
			t.Fatalf("picked %s, far from a calm track, over the close one", got.ID)
		}
	}
}

func TestMemoryForgetsOldTracks(t *testing.T) {
	m := newMemory()
	m.Played(track("first", 0.5, 0.5))
	for i := range 20 {
		m.Played(track(string(rune('a'+i)), 0.5, 0.5))
	}
	if got := ids(m.Candidates([]agent.Track{track("first", 0.5, 0.5)})); !slices.Equal(got, []string{"first"}) {
		t.Fatalf("got %v, want the track played 21 tracks ago to be fair game", got)
	}
}

func near(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}
