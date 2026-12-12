//go:build e2e

package messages

func (c *Channel) RecentTasks() ([]Task, error) {
	source, err := c.BoundSource()
	if err != nil {
		return nil, err
	}
	return c.rooms.tasks.list(source), nil
}
