package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"

	"github.com/fishioon/aicat/internal/kit"
)

type Message = kit.RPCMessage

type Client struct {
	rpc    *kit.StdioRPC
	Events <-chan Message
	Done   <-chan struct{}
}

func Start(command *exec.Cmd, version string) (*Client, error) {
	command.Env = ProtectProxyCredentials(command.Environ())
	events := make(chan Message, 1024)
	rpc, err := kit.StartStdioRPC(command, kit.StdioRPCOptions{
		Version:  version,
		MaxFrame: 16 * 1024 * 1024,
		OnMessage: func(c *kit.StdioRPC, msg kit.RPCMessage) {
			select {
			case events <- msg:
			case <-c.Done():
			}
		},
	})
	if err != nil {
		return nil, err
	}
	return &Client{rpc: rpc, Events: events, Done: rpc.Done()}, nil
}

func (c *Client) Request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := c.rpc.Call(ctx, method, params)
	if err != nil {
		var rpcErr *kit.RPCError
		if errors.As(err, &rpcErr) && rpcErr.Code != -32000 {
			return nil, fmt.Errorf("%s failed (%d): %s", method, rpcErr.Code, rpcErr.Message)
		}
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	return raw, nil
}

func (c *Client) Notify(method string, params any) error { return c.rpc.Notify(method, params) }

func (c *Client) Respond(id json.RawMessage, result any) error { return c.rpc.Respond(id, result) }

func (c *Client) RejectServerRequest(msg Message) error {
	return c.rpc.RespondError(msg.ID, -32601, "aicat does not support interactive server requests")
}

func (c *Client) Stop() { c.rpc.Close() }

func (c *Client) IsDone() bool { return c.rpc.IsDone() }
