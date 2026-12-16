package messages

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrNoDirectRoom = errors.New("发起人尚未建立私聊会话")

func FindDirectRoom(ctx context.Context, home, channel, source, peerID string) (RoomIdentity, error) {
	db, err := openRoomDB(home)
	if err != nil {
		return RoomIdentity{}, err
	}
	return db.findDirectRoom(ctx, channel, source, peerID)
}

func (c *Channel) ReceiveRelay(ctx context.Context, sourceRoom RoomIdentity, req RelayRequest) (RelayResult, error) {
	if err := ctx.Err(); err != nil {
		return RelayResult{}, err
	}
	source, err := c.BoundSource()
	if err != nil {
		return RelayResult{}, err
	}
	if sourceRoom.Channel != c.id || sourceRoom.Source != source {
		return RelayResult{}, errors.New("当前 Room 不属于已连接的渠道账号")
	}
	sourceMsgID, note := strings.TrimSpace(req.SourceMessageID), strings.TrimSpace(req.Message)
	if sourceMsgID == "" || len(sourceMsgID) > 256 || len(note) > 2000 || !utf8.ValidString(note) || len(req.ContextMessageIDs) > 5 {
		return RelayResult{}, errors.New("无效的转交请求参数")
	}
	sourcePres, err := readPresentation(c.home, sourceRoom.ID)
	if err != nil {
		return RelayResult{}, err
	}
	if sourcePres.Kind == "direct" {
		return RelayResult{}, errors.New("当前会话已经是私聊，无需转交")
	}

	c.mu.Lock()
	d := c.dispatcher
	ready := d != nil && d.source == source && c.account != nil && c.state.Phase == "connected"
	c.mu.Unlock()
	if !ready {
		return RelayResult{}, errors.New("消息渠道未连接，无法转交")
	}

	sourceDir := c.rooms.directory(source, sourceRoom.Conversation)
	srcMsg, foundSrc := d.runningTrigger(sourceRoom.Conversation, sourceMsgID)
	needScan := !foundSrc || srcMsg.ReplyTo != "" || len(req.ContextMessageIDs) > 0
	var bundle []Message
	if !needScan {
		bundle = []Message{srcMsg}
	} else {
		byID, order := map[string]Message{}, []string{}
		if err := scanRoomLog(ctx, sourceDir, func(m Message) bool {
			if m.ID != "" {
				if _, exists := byID[m.ID]; !exists {
					order = append(order, m.ID)
				}
				byID[m.ID] = m
			}
			return true
		}); err != nil {
			return RelayResult{}, err
		}
		if !foundSrc {
			srcMsg, foundSrc = byID[sourceMsgID]
		}
		if !foundSrc {
			return RelayResult{}, errors.New("当前会话中找不到对应的原始消息")
		}
		selected := map[string]bool{srcMsg.ID: true}
		if srcMsg.ReplyTo != "" {
			selected[srcMsg.ReplyTo] = true
		}
		for _, rawID := range req.ContextMessageIDs {
			id := strings.TrimSpace(rawID)
			if id == "" {
				continue
			}
			if _, exists := byID[id]; !exists {
				return RelayResult{}, errors.New("context_message_ids 中包含当前会话不存在的消息")
			}
			selected[id] = true
		}
		for _, id := range order {
			if selected[id] {
				bundle = append(bundle, byID[id])
			}
		}
		if len(bundle) == 0 {
			bundle = []Message{srcMsg}
		}
	}

	if srcMsg.Self || srcMsg.From == "" || srcMsg.Historical || srcMsg.Schedule != nil || srcMsg.Relay != nil ||
		srcMsg.RoomType == "direct" || srcMsg.SenderKind == "system" || srcMsg.SenderKind == "room" || srcMsg.SenderKind == "relay" {
		return RelayResult{}, errors.New("该消息不可转交到私聊")
	}
	if srcMsg.Time != nil {
		if age := time.Since(time.UnixMilli(*srcMsg.Time)); age > 24*time.Hour || age < -time.Minute {
			return RelayResult{}, errors.New("该消息已超出可转交的时间范围")
		}
	}

	targetRoom, err := FindDirectRoom(ctx, c.home, c.id, source, srcMsg.From)
	if errors.Is(err, ErrNoDirectRoom) {
		return RelayResult{Status: "no_direct_room", Message: "发起人尚未建立私聊会话"}, nil
	}
	if err != nil {
		return RelayResult{}, err
	}
	targetSnap, err := loadRoom(c.home, targetRoom.ID)
	if err != nil {
		return RelayResult{}, err
	}
	if !targetSnap.settings.Automatic {
		return RelayResult{}, errors.New("目标私聊会话未开启自动处理")
	}

	targetDir := c.rooms.directory(source, targetRoom.Conversation)
	for _, m := range bundle {
		if err := copyRelayImage(sourceDir, targetDir, m); err != nil {
			return RelayResult{}, err
		}
	}

	sourceName := cmp.Or(sourcePres.Name, sourceRoom.Conversation)
	now := time.Now().UTC()
	stamp := now.UnixMilli()
	id := "relay-" + newID()
	summary := "来自群聊「" + sourceName + "」的转交"
	if preview := cmp.Or(srcMsg.Summary, srcMsg.TextContent(), srcMsg.Type); preview != "" {
		summary += "：" + preview
	}
	bodyText := summary
	if note != "" {
		bodyText += "\n" + note
	}
	event := Event{
		Subject: targetRoom.ID, SpecVersion: "1.0", ID: id, Source: "aicat://relay", Type: Received,
		Time: now.Format(time.RFC3339Nano), ContentType: "application/json",
		Data: Message{
			SenderIdentity: srcMsg.SenderIdentity,
			Relay: &RelayContext{
				SourceRoomID: sourceRoom.ID, SourceConversation: sourceRoom.Conversation, SourceRoomName: sourceName,
				SourceMessageID: srcMsg.ID, RequesterID: srcMsg.From, RequesterName: sourcePres.Members[srcMsg.From].Name,
				Note: note, Messages: bundle,
			},
			ID: id, Action: "send", From: "aicat://relay", RoomID: targetRoom.Conversation, RoomType: "direct",
			Time: &stamp, Type: "text", SenderKind: "relay", Summary: summary,
			ArchiveBody: ArchiveBody{Text: &Text{Content: bodyText}},
		},
	}
	record := Record{ID: id, RecordedAt: event.Time, Event: event}
	c.inbox.ingressMu.Lock()
	err = c.rooms.appendRoom(source, targetRoom.Conversation, []*Record{&record})
	c.inbox.ingressMu.Unlock()
	if err != nil {
		return RelayResult{}, err
	}

	slog.Info("room message relayed", "channel", c.id, "source_room_id", sourceRoom.ID, "target_room_id", targetRoom.ID, "source_message", srcMsg.ID, "relay_id", id, "requester", srcMsg.From)
	c.remember(d, record)
	d.enqueueRoom([]*Record{&record}, "", &targetSnap, nil)
	c.roomsChanged()
	return RelayResult{Status: "relayed", RelayID: id, Message: "已转交到发起人的私聊会话处理"}, nil
}

func copyRelayImage(sourceDir, targetDir string, m Message) error {
	if m.Type != "image" || m.MediaStatus != "available" || len(m.Image) == 0 {
		return nil
	}
	var fields struct {
		AttachmentID string `json:"attachment_id"`
	}
	if json.Unmarshal(m.Image, &fields) != nil || !validAttachmentID(fields.AttachmentID) {
		return nil
	}
	md5sum, filename, _ := strings.Cut(fields.AttachmentID, "/")
	return (imageAttachment{name: filename, id: fields.AttachmentID}).storeWithLimit(filepath.Join(sourceDir, "attachments", md5sum), targetDir, maxImageBytes)
}

func scanRoomLog(ctx context.Context, roomDir string, fn func(Message) bool) error {
	file, err := os.Open(filepath.Join(roomDir, "context", "messages.log"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 2<<20)
	for scanner.Scan() {
		if err = ctx.Err(); err != nil {
			return err
		}
		var m Message
		if json.Unmarshal(scanner.Bytes(), &m) != nil {
			continue
		}
		if !fn(m) {
			break
		}
	}
	return scanner.Err()
}
