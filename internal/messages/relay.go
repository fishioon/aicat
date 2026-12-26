package messages

import (
	"bufio"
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

func FindDirectRoom(ctx context.Context, home, channel, accountID, peerID string) (RoomIdentity, error) {
	db, err := openRoomDB(home)
	if err != nil {
		return RoomIdentity{}, err
	}
	return db.findDirectRoom(ctx, channel, accountID, peerID)
}

func (c *Channel) ReceiveRelay(ctx context.Context, sourceRoom RoomIdentity, req RelayRequest) (RelayResult, error) {
	if err := ctx.Err(); err != nil {
		return RelayResult{}, err
	}
	accountID := c.BoundID()
	if sourceRoom.Channel != c.id || sourceRoom.AccountID != accountID {
		return RelayResult{}, errors.New("当前 Room 不属于已连接的渠道账号")
	}
	sourceMsgID, note := strings.TrimSpace(req.SourceMessageID), strings.TrimSpace(req.Message)
	if sourceMsgID == "" || len(sourceMsgID) > 256 || len(note) > 2000 || !utf8.ValidString(note) || len(req.ContextMessageIDs) > 5 {
		return RelayResult{}, errors.New("无效的转交请求参数")
	}
	sourceMeta, err := readRoomMeta(c.home, sourceRoom.ID)
	if err != nil {
		return RelayResult{}, err
	}
	if sourceMeta.Type == "direct" {
		return RelayResult{}, errors.New("当前会话已经是私聊，无需转交")
	}

	c.mu.Lock()
	d := c.dispatcher
	ready := d != nil && d.selfID == accountID && c.connectedLocked()
	c.mu.Unlock()
	if !ready {
		return RelayResult{}, errors.New("消息渠道未连接，无法转交")
	}

	sourceDir := c.rooms.dirByID(sourceRoom.ID)
	var srcMsg Message
	if err := scanRoomLog(ctx, sourceDir, func(m Message) bool {
		if m.MsgID == sourceMsgID {
			srcMsg = m
		}
		return true
	}); err != nil {
		return RelayResult{}, err
	}
	if srcMsg.MsgID == "" {
		return RelayResult{}, errors.New("当前会话中找不到对应的原始消息")
	}
	if srcMsg.RoomID != sourceMeta.ID || !srcMsg.canTrigger(sourceMeta.Type) || srcMsg.From == d.selfID || srcMsg.validateExternal() != nil {
		return RelayResult{}, errors.New("该消息不可转交到私聊")
	}
	if age := time.Since(time.UnixMilli(srcMsg.MsgTime)); age > 24*time.Hour || age < -time.Minute {
		return RelayResult{}, errors.New("该消息已超出可转交的时间范围")
	}

	targetRoom, err := FindDirectRoom(ctx, c.home, c.id, accountID, srcMsg.From)
	if errors.Is(err, ErrNoDirectRoom) {
		return RelayResult{Status: "no_direct_room", Message: "发起人尚未建立私聊会话"}, nil
	}
	if err != nil {
		return RelayResult{}, err
	}
	targetSnap, err := loadRoom(c.home, targetRoom.ID, c.runner)
	if err != nil {
		return RelayResult{}, err
	}
	if !targetSnap.settings.Automatic {
		return RelayResult{}, errors.New("目标私聊会话未开启自动处理")
	}

	contextMsgs, err := relayContext(ctx, sourceDir, srcMsg, req.ContextMessageIDs)
	if err != nil {
		return RelayResult{}, err
	}
	id := "relay-" + newID()
	msg := Message{
		MessageHeader: MessageHeader{MsgID: id, MsgType: TypeRelay},
		Content: Content{Relay: &Relay{
			Message: srcMsg.toRelayMessage(),
			Context: contextMsgs,
			Note:    note,
		}},
	}
	if err = c.receiveInternal(targetRoom, &targetSnap, d, msg); err != nil {
		return RelayResult{}, err
	}

	slog.Info("room message relayed", "channel", c.id, "source_room_id", sourceRoom.ID, "target_room_id", targetRoom.ID, "source_message", srcMsg.MsgID, "relay_id", id, "requester", srcMsg.From)
	c.roomsChanged()
	return RelayResult{Status: "relayed", RelayID: id, Message: "已转交到发起人的私聊会话处理"}, nil
}

func relayContext(ctx context.Context, dir string, src Message, ids []string) ([]RelayMessage, error) {
	wanted := make(map[string]bool)
	if src.ReplyTo != "" {
		wanted[src.ReplyTo] = false
	}
	for _, raw := range ids {
		if id := strings.TrimSpace(raw); id != "" && id != src.MsgID {
			wanted[id] = true
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	var result []RelayMessage
	err := scanRoomLog(ctx, dir, func(m Message) bool {
		if _, ok := wanted[m.MsgID]; ok && m.RoomID == src.RoomID && m.validateExternal() == nil {
			delete(wanted, m.MsgID)
			result = append(result, m.toRelayMessage())
		}
		return len(wanted) != 0
	})
	if err != nil {
		return nil, err
	}
	for _, required := range wanted {
		if required {
			return nil, errors.New("context_message_ids 中包含当前会话不存在的消息")
		}
	}
	return result, nil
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
