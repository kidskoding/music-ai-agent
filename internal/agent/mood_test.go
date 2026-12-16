package agent_test

import (
	"github.com/kidskoding/music-ai-agent/internal/agent"
	"testing"
)

func TestUpdateMoodBasedOnEnergy(t *testing.T) {
	memory := &agent.SessionMemory{
		EnergyHistory: []float64{},
		CurrentMode:   "medium",
	}

	// Test Case 1: Low Energy -> Chill
	memory.EnergyHistory = []float64{0.1, 0.2, 0.3}
	agent.UpdateMoodBasedOnEnergy(memory)
	if memory.CurrentMode != "chill" {
		t.Errorf("expected 'chill', got %s", memory.CurrentMode)
	}

	// Test Case 2: Medium Energy -> Medium
	memory.EnergyHistory = []float64{0.4, 0.5, 0.6}
	agent.UpdateMoodBasedOnEnergy(memory)
	if memory.CurrentMode != "medium" {
		t.Errorf("expected 'medium', got %s", memory.CurrentMode)
	}

	// Test Case 3: High Energy -> High
	memory.EnergyHistory = []float64{0.8, 0.9, 0.85}
	agent.UpdateMoodBasedOnEnergy(memory)
	if memory.CurrentMode != "high" {
		t.Errorf("expected 'high', got %s", memory.CurrentMode)
	}
}
