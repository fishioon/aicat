package config

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

const DefaultMessageAgent = "codex"

type ACPCommand struct {
	Command string   `yaml:"command"`
	Args    []string `yaml:"args,omitempty"`
}

type MessageAgent struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var messageAgents = []struct {
	MessageAgent
	ACPCommand
}{
	{MessageAgent{DefaultMessageAgent, "Codex"}, ACPCommand{}},
	{MessageAgent{"claude", "Claude Code"}, ACPCommand{"claude-agent-acp", nil}},
	{MessageAgent{"gemini", "Gemini CLI"}, ACPCommand{"gemini", []string{"--acp"}}},
	{MessageAgent{"dsh", "DeepSeek Harness"}, ACPCommand{"dsh", []string{"acp"}}},
}

func (c MessageExecution) Agents() []MessageAgent {
	var result []MessageAgent
	for _, a := range messageAgents {
		result = append(result, a.MessageAgent)
	}
	var extra []string
	for id := range c.ACPAgents {
		if !slices.ContainsFunc(result, func(a MessageAgent) bool { return a.ID == id }) {
			extra = append(extra, id)
		}
	}
	sort.Strings(extra)
	for _, id := range extra {
		result = append(result, MessageAgent{id, id})
	}
	return result
}

func (c MessageExecution) ACPCommand(id string) (ACPCommand, error) {
	if cmd, ok := c.ACPAgents[id]; ok {
		return cmd, nil
	}
	for _, a := range messageAgents {
		if a.ID == id && a.Command != "" {
			return a.ACPCommand, nil
		}
	}
	return ACPCommand{}, fmt.Errorf("未知消息 Agent %q", id)
}

func (c Config) validateMessageAgents() error {
	for id, cmd := range c.MessageExecution.ACPAgents {
		if !validMCPServerName.MatchString(id) || id == DefaultMessageAgent || strings.TrimSpace(cmd.Command) == "" || strings.ContainsRune(cmd.Command, 0) {
			return fmt.Errorf("messageExecution.acpAgents.%s 配置无效", id)
		}
	}
	if id := c.RoomDefaults.Settings().Agent; id != DefaultMessageAgent {
		_, err := c.MessageExecution.ACPCommand(id)
		return err
	}
	return nil
}
