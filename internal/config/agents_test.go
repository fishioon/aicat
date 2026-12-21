package config

import (
	"slices"
	"testing"
)

func TestRoomAgents(t *testing.T) {
	var execution MessageExecution
	want := []MessageAgent{{"codex", "Codex"}}
	if got := execution.Agents(); !slices.Equal(got, want) {
		t.Fatalf("default agents = %v, want %v", got, want)
	}
	execution.ACPAgents = map[string]ACPCommand{
		"work": {Command: "my-agent", Args: []string{"--acp"}},
		"dev":  {Command: "other-agent"},
	}
	want = append(want, MessageAgent{"dev", "dev"}, MessageAgent{"work", "work"})
	if got := execution.Agents(); !slices.Equal(got, want) {
		t.Fatalf("configured agents = %v, want %v", got, want)
	}
	if _, err := execution.ACPCommand("missing"); err == nil {
		t.Fatal("accepted an unconfigured ACP agent")
	}
}
