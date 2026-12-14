package kit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("rpc error (%d): %s", e.Code, e.Message)
}

type RPCMessage struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}

type StdioRPCOptions struct {
	Version      string
	IDPrefix     string
	MaxFrame     int
	CloseTimeout time.Duration
	OnMessage    func(*StdioRPC, RPCMessage)
}

type StdioRPC struct {
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	version    string
	idPrefix   string
	writeMu    sync.Mutex
	mu         sync.Mutex
	pending    map[string]chan RPCMessage
	done       chan struct{}
	endErr     error
	endOnce    sync.Once
	closeInput func() *time.Timer
	nextID     atomic.Uint64
}

func StartStdioRPC(cmd *exec.Cmd, opts StdioRPCOptions) (*StdioRPC, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("open stdout: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", cmd.Path, err)
	}
	maxFrame := opts.MaxFrame
	if maxFrame <= 0 {
		maxFrame = 16 << 20
	}
	closeTimeout := opts.CloseTimeout
	if closeTimeout <= 0 {
		closeTimeout = 5 * time.Second
	}
	c := &StdioRPC{
		cmd:      cmd,
		stdin:    stdin,
		version:  opts.Version,
		idPrefix: opts.IDPrefix,
		pending:  make(map[string]chan RPCMessage),
		done:     make(chan struct{}),
	}
	c.closeInput = sync.OnceValue(func() *time.Timer {
		_ = stdin.Close()
		return time.AfterFunc(closeTimeout, func() {
			_ = cmd.Process.Kill()
			_ = stdout.Close()
		})
	})
	go c.readLoop(stdout, maxFrame, opts.OnMessage)
	return c, nil
}

func (c *StdioRPC) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id, key := c.nextRequestID()
	ch := make(chan RPCMessage, 1)
	c.mu.Lock()
	c.pending[key] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, key)
		c.mu.Unlock()
	}()
	if err := c.write(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	select {
	case msg := <-ch:
		return rpcMessageResult(msg)
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.done:
		select {
		case msg := <-ch:
			return rpcMessageResult(msg)
		default:
		}
		return nil, c.Err()
	}
}

func (c *StdioRPC) Notify(method string, params any) error {
	return c.write(map[string]any{"method": method, "params": params})
}

func (c *StdioRPC) Respond(id json.RawMessage, result any) error {
	return c.write(map[string]any{"id": id, "result": result})
}

func (c *StdioRPC) RespondError(id json.RawMessage, code int, message string) error {
	return c.write(map[string]any{"id": id, "error": map[string]any{"code": code, "message": message}})
}

func (c *StdioRPC) Close() {
	c.closeInput()
	<-c.done
}

func (c *StdioRPC) Done() <-chan struct{} { return c.done }

func (c *StdioRPC) IsDone() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

func (c *StdioRPC) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.endErr == nil {
		return errors.New("process stopped")
	}
	return c.endErr
}

func (c *StdioRPC) PID() int { return c.cmd.Process.Pid }

func (c *StdioRPC) nextRequestID() (any, string) {
	n := c.nextID.Add(1)
	if c.idPrefix != "" {
		id := c.idPrefix + strconv.FormatUint(n, 10)
		return id, strconv.Quote(id)
	}
	return n, strconv.FormatUint(n, 10)
}

func (c *StdioRPC) write(msg map[string]any) error {
	if c.version != "" {
		msg["jsonrpc"] = c.version
	}
	encoded, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("encode JSON-RPC: %w", err)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.IsDone() {
		return c.Err()
	}
	if _, err := c.stdin.Write(append(encoded, '\n')); err != nil {
		return fmt.Errorf("write JSON-RPC: %w", err)
	}
	return nil
}

func (c *StdioRPC) readLoop(stdout io.ReadCloser, maxFrame int, onMessage func(*StdioRPC, RPCMessage)) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, min(64*1024, maxFrame)), maxFrame)
	var readErr error
	for scanner.Scan() {
		var msg RPCMessage
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			readErr = fmt.Errorf("decode JSON-RPC: %w", err)
			break
		}
		if msg.Method != "" {
			if onMessage != nil {
				onMessage(c, msg)
			}
			continue
		}
		key := string(bytes.TrimSpace(msg.ID))
		if key == "" {
			continue
		}
		c.mu.Lock()
		ch := c.pending[key]
		delete(c.pending, key)
		c.mu.Unlock()
		if ch != nil {
			select {
			case ch <- msg:
			default:
			}
		}
	}
	if readErr == nil && scanner.Err() != nil {
		readErr = fmt.Errorf("read stdout: %w", scanner.Err())
	}
	_ = stdout.Close()
	if readErr != nil {
		_ = c.cmd.Process.Kill()
	}
	timer := c.closeInput()
	processErr := c.cmd.Wait()
	timer.Stop()
	if readErr != nil {
		c.finish(readErr)
	} else if processErr != nil {
		c.finish(processErr)
	} else {
		c.finish(io.EOF)
	}
}

func (c *StdioRPC) finish(err error) {
	c.endOnce.Do(func() {
		if err == nil {
			err = io.EOF
		}
		c.mu.Lock()
		c.endErr = err
		c.mu.Unlock()
		close(c.done)
	})
}

func rpcMessageResult(msg RPCMessage) (json.RawMessage, error) {
	if msg.Error != nil {
		return nil, msg.Error
	}
	return msg.Result, nil
}
