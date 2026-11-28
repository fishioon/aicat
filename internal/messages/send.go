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

func (c *Channel) Send(ctx context.Context, event Event) (Receipt, error) {
	if event.SpecVersion != "1.0" || event.Type != SendRequested || event.ContentType != "application/json" ||
		event.ID == "" || len(event.ID) > 256 || (event.Source != "aicat-ui://desktop" && event.Source != "aicat-agent://mcp") ||
		event.Data.RoomID == "" || len(event.Data.RoomID) > 256 || strings.ContainsAny(event.Data.RoomID, "\r\n") ||
		event.Data.Action != "send" ||
		event.Data.ID != "" || event.Data.From != "" || event.Data.Time != nil {
		return Receipt{}, errors.New("无效的发送 CloudEvent")
	}
	switch event.Data.Type {
	case "text":
		if !validOutgoingText(event.Data.TextContent()) {
			return Receipt{}, errors.New("无效的外发文本")
		}
	case "image":
		if event.Source != "aicat-agent://mcp" || event.Subject == "" || event.Data.TextContent() != "" {
			return Receipt{}, errors.New("无效的图片发送请求")
		}
	default:
		return Receipt{}, errors.New("不支持的外发消息类型")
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
	if event.Data.Type == "image" {
		rejected := Receipt{Delivery: Delivery{Status: "failed"}}
		if !a.SendImage {
			return rejected, errors.New("这个渠道不支持发送图片")
		}
		if err := CheckRoomBinding(c.id, a.Source, event); err != nil {
			return rejected, err
		}
		file, err := roomImagePath(c.rooms.directory(a.Source, event.Data.RoomID), event.Data.Image)
		if err != nil {
			return rejected, err
		}
		outbound.Data.Image, _ = json.Marshal(outboundImage{Path: file})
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
