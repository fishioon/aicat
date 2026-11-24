package messages

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"
)

func (c *Channel) Send(ctx context.Context, event Event) (Receipt, error) {
	if event.SpecVersion != "1.0" || event.Type != SendRequested || event.ContentType != "application/json" ||
		event.ID == "" || len(event.ID) > 256 || (event.Source != "aicat-ui://desktop" && event.Source != "aicat-agent://mcp") ||
		event.Data.RoomID == "" || len(event.Data.RoomID) > 256 || strings.ContainsAny(event.Data.RoomID, "\r\n") ||
		event.Data.Action != "send" || event.Data.Type != "text" || strings.TrimSpace(event.Data.Text.Content) == "" || len(event.Data.Text.Content) > 256<<10 || !utf8.ValidString(event.Data.Text.Content) ||
		event.Data.ID != "" || event.Data.From != "" || event.Data.Time != nil {
		return Receipt{}, errors.New("无效的文本发送 CloudEvent")
	}
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	c.mu.Lock()
	a := c.account
	phase := c.state.Phase
	c.mu.Unlock()
	if a == nil || phase != "connected" {
		return Receipt{}, errors.New("账号尚未连接")
	}
	receipt := Receipt{Delivery: Delivery{Source: event.Source, ID: event.ID}}
	sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	raw, sendErr := a.Send(sendCtx, event)
	cancel()
	var platformResult PlatformResult
	if sendErr == nil {
		sendErr = json.Unmarshal(raw, &platformResult)
		if sendErr == nil && platformResult.Confirmation == "" && platformResult.MessageID == "" {
			sendErr = errors.New("渠道没有返回发送确认")
		}
	}
	if sendErr != nil {
		receipt.Status = "unknown"
		receipt.Error = "发送结果不明，请勿重新发送"
		slog.Error("message send failed", "channel", c.id, "request", event.ID, "error", sendErr)
	} else {
		receipt.Status = "sent"
		receipt.Result = &platformResult
		slog.Info("message sent", "channel", c.id, "request", event.ID)
	}
	c.mu.Lock()
	c.state.Records = append(c.state.Records, Record{ID: event.ID, Event: event, Status: receipt.Status, RecordedAt: time.Now().UTC().Format(time.RFC3339Nano)})
	if len(c.state.Records) > 50 {
		c.state.Records = c.state.Records[len(c.state.Records)-50:]
	}
	c.mu.Unlock()
	c.changed()
	return receipt, nil
}
