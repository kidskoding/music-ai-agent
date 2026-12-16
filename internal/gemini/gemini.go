// Package gemini asks a Gemini model to choose the next track from a
// shortlist, and to say why.
package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/genai"

	"github.com/kidskoding/music-ai-agent/internal/agent"
)

// DefaultModel is used when GEMINI_MODEL isn't set.
const DefaultModel = "gemini-3.8-flash"

const instruction = `You are a DJ choosing the next song for one listener.
You get the songs they just heard, oldest first, and a shortlist of songs
from their own top tracks, closest in sound first. Energy and valence run
from 0 to 1: energy is how intense a song feels, valence how positive.
Keep the flow going: stay near the current mood, and only move away from
it gradually. Avoid repeating an artist from the last few songs when a good
alternative exists. Reply with the chosen track_id and one short sentence,
addressed to the listener, on why it fits.`

type Picker struct {
	models *genai.Models
	model  string
}

func New(client *genai.Client, model string) *Picker {
	if model == "" {
		model = DefaultModel
	}
	return &Picker{models: client.Models, model: model}
}

// Pick returns the candidate the model chose and its reason.
func (p *Picker) Pick(ctx context.Context, recent, candidates []agent.Track) (agent.Track, string, error) {
	if len(candidates) == 0 {
		return agent.Track{}, "", errors.New("gemini: no candidates to pick from")
	}

	ids := make([]string, len(candidates))
	for i, t := range candidates {
		ids[i] = t.ID
	}
	config := &genai.GenerateContentConfig{
		SystemInstruction: genai.NewContentFromText(instruction, genai.RoleUser),
		ResponseMIMEType:  "application/json",
		ResponseSchema: &genai.Schema{
			Type: genai.TypeObject,
			Properties: map[string]*genai.Schema{
				"track_id": {Type: genai.TypeString, Enum: ids},
				"reason":   {Type: genai.TypeString},
			},
			Required:         []string{"track_id", "reason"},
			PropertyOrdering: []string{"track_id", "reason"},
		},
	}

	resp, err := p.models.GenerateContent(ctx, p.model, genai.Text(prompt(recent, candidates)), config)
	if err != nil {
		return agent.Track{}, "", fmt.Errorf("gemini: %w", err)
	}
	var answer struct {
		TrackID string `json:"track_id"`
		Reason  string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(resp.Text()), &answer); err != nil {
		return agent.Track{}, "", fmt.Errorf("gemini: unreadable answer %q: %w", resp.Text(), err)
	}
	for _, t := range candidates {
		if t.ID == answer.TrackID {
			return t, answer.Reason, nil
		}
	}
	return agent.Track{}, "", fmt.Errorf("gemini: chose %q, which isn't on the shortlist", answer.TrackID)
}

func prompt(recent, candidates []agent.Track) string {
	var b strings.Builder
	b.WriteString("Just played:\n")
	if len(recent) == 0 {
		b.WriteString("nothing yet\n")
	}
	for _, t := range recent {
		fmt.Fprintf(&b, "- %s by %s%s\n", t.Title, t.Artist, describe(t))
	}
	b.WriteString("\nShortlist:\n")
	for _, t := range candidates {
		fmt.Fprintf(&b, "- track_id %s: %s by %s%s\n", t.ID, t.Title, t.Artist, describe(t))
	}
	return b.String()
}

func describe(t agent.Track) string {
	if t.Features == nil {
		return " (sound unknown)"
	}
	f := t.Features
	return fmt.Sprintf(" (%s, energy %.2f, valence %.2f)", f.Mood(), f.Energy, f.Valence)
}
