package agent

import "time"

// Track is a Spotify track, with its audio features when they are known.
type Track struct {
	ID       string
	Title    string
	Artist   string
	Features *Features
}

func (t Track) String() string {
	return t.Title + " · " + t.Artist
}

// Playback is the track playing now and how far into it the listener is.
type Playback struct {
	Track    Track
	Progress time.Duration
	Duration time.Duration
}

// Features score how energetic and how positive a track sounds, from 0 to 1.
type Features struct {
	Energy  float64
	Valence float64
}

type Mood string

const (
	Happy   Mood = "happy"
	Relaxed Mood = "relaxed"
	Tense   Mood = "tense"
	Sad     Mood = "sad"
	Neutral Mood = "neutral"
)

// Mood names the quarter of the valence-energy plane the track sits in.
func (f Features) Mood() Mood {
	switch {
	case f.Valence > 0.6 && f.Energy > 0.5:
		return Happy
	case f.Valence > 0.6:
		return Relaxed
	case f.Valence < 0.4 && f.Energy > 0.5:
		return Tense
	case f.Valence < 0.4:
		return Sad
	default:
		return Neutral
	}
}
