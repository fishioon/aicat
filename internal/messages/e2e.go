//go:build e2e

package messages

import "os"

func addNativeTestContext(values map[string]string) {
	if script := os.Getenv("AICAT_E2E_WECOM_INITIALIZER"); script != "" {
		values["initializer"] = script
	}
	if script := os.Getenv("AICAT_E2E_WECOM_SEND_SCRIPT"); script != "" {
		values["sendScript"] = script
	}
}

func (c *Channel) RecentTasks() ([]Task, error) {
	source, err := c.BoundSource()
	if err != nil {
		return nil, err
	}
	return c.rooms.tasks.list(source), nil
}
