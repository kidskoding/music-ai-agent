package agent

import (
	"cmp"
	"math"
	"math/rand/v2"
	"slices"
)

const (
	// recentLimit is how many past tracks are held back from being picked again.
	recentLimit = 20
	// moodWindow is how many of the latest tracks set the mood to follow.
	moodWindow = 3
	// shortlist is how many of the closest candidates a pick is drawn from,
	// so the same session doesn't always play out the same way.
	shortlist = 5
	// spread is how much further from the mood than the closest candidate a
	// track may be and still make the shortlist, so variety never means a
	// jump from calm to loud.
	spread = 0.15
)

// Memory is what the agent knows about the listening session: what played
// and what the listener skipped.
type Memory struct {
	played  []Track
	skipped map[string]bool
	rng     *rand.Rand
}

func NewMemory(rng *rand.Rand) *Memory {
	return &Memory{skipped: map[string]bool{}, rng: rng}
}

// Played records a track that started playing.
func (m *Memory) Played(t Track) {
	m.played = append(m.played, t)
	if len(m.played) > recentLimit {
		m.played = m.played[len(m.played)-recentLimit:]
	}
}

// Skipped records a track the listener skipped, so it isn't picked again.
func (m *Memory) Skipped(id string) {
	m.skipped[id] = true
}

// Recent returns the tracks played lately, oldest first.
func (m *Memory) Recent() []Track {
	return slices.Clone(m.played)
}

// Target is the average sound of the latest tracks with known features,
// which the next track should stay close to.
func (m *Memory) Target() (Features, bool) {
	var sum Features
	n := 0
	for i := len(m.played) - 1; i >= 0 && n < moodWindow; i-- {
		if f := m.played[i].Features; f != nil {
			sum.Energy += f.Energy
			sum.Valence += f.Valence
			n++
		}
	}
	if n == 0 {
		return Features{}, false
	}
	return Features{Energy: sum.Energy / float64(n), Valence: sum.Valence / float64(n)}, true
}

// Candidates returns the tracks in pool that may play next, closest to the
// current mood first. Skipped tracks never come back. Recently played ones
// only do when nothing else is left, since a repeat beats silence.
func (m *Memory) Candidates(pool []Track) []Track {
	out := m.filter(pool, func(t Track) bool { return !m.wasPlayed(t.ID) })
	if len(out) == 0 {
		out = m.filter(pool, func(t Track) bool { return !m.isCurrent(t.ID) })
	}
	target, ok := m.Target()
	if !ok {
		return out
	}
	slices.SortStableFunc(out, func(a, b Track) int {
		return cmp.Compare(distance(a.Features, target), distance(b.Features, target))
	})
	return out
}

// Pick chooses the next track from among the closest candidates.
func (m *Memory) Pick(pool []Track) (Track, bool) {
	candidates := m.Candidates(pool)
	if len(candidates) == 0 {
		return Track{}, false
	}
	n := min(shortlist, len(candidates))
	if target, ok := m.Target(); ok {
		limit := distance(candidates[0].Features, target) + spread
		for i := 1; i < n; i++ {
			if distance(candidates[i].Features, target) > limit {
				n = i
				break
			}
		}
	}
	return candidates[m.rng.IntN(n)], true
}

func (m *Memory) filter(pool []Track, keep func(Track) bool) []Track {
	var out []Track
	for _, t := range pool {
		if !m.skipped[t.ID] && keep(t) {
			out = append(out, t)
		}
	}
	return out
}

func (m *Memory) wasPlayed(id string) bool {
	return slices.ContainsFunc(m.played, func(t Track) bool { return t.ID == id })
}

func (m *Memory) isCurrent(id string) bool {
	return len(m.played) > 0 && m.played[len(m.played)-1].ID == id
}

// distance ranks tracks without features after every track that has them.
func distance(f *Features, target Features) float64 {
	if f == nil {
		return math.Inf(1)
	}
	return math.Hypot(f.Energy-target.Energy, f.Valence-target.Valence)
}
