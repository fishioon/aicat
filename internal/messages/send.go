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

func validOutgoingText(text string) bool {
	return strings.TrimSpace(text) != "" && len(text) <= 256<<10 && utf8.ValidString(text)
}

func (c *Channel) send(ctx context.Context, event Event) (Receipt, error) {
	if strings.ContainsAny(event.Data.RoomID, "\r\n") {
		return Receipt{}, errors.New("无效的发送 CloudEvent")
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
	outbound := event
	if event.Data.Type == "file" {
		rejected := Receipt{Delivery: Delivery{Status: "failed"}}
		if !a.SendFile {
			return rejected, errors.New("这个渠道不支持发送文件")
		}
		if err := checkRoomBinding(c.id, a.Source, event); err != nil {
			return rejected, err
		}
		file, err := roomFilePath(c.rooms.directory(a.Source, event.Data.RoomID), event.Data.File)
		if err != nil {
			return rejected, err
		}
		outbound.Data.File, _ = json.Marshal(outboundFile{Path: file})
	}
	receipt := Receipt{Delivery: Delivery{Source: event.Source, ID: event.ID}}
	sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	raw, sendErr := a.Send(sendCtx, outbound)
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
