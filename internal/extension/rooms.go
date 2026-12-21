package extension

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/kit"
	"github.com/fishioon/aicat/internal/messages"
)

func (h *Host) ListRooms(ctx context.Context) ([]messages.RoomSummary, error) {
	return messages.ListRooms(ctx, h.home)
}

func (h *Host) SetRoomDefaultModel(ctx context.Context, agentID, model string) error {
	if model != "" {
		models, err := messages.ListRoomModels(ctx, h.home, "")
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(models, func(m agent.Model) bool { return m.Model == model }) {
			return errors.New("模型不可用，请重新选择")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := config.SetRoomDefaultModel(h.home, agentID, model); err != nil {
		return err
	}
	h.notifyRooms()
	return nil
}

func (h *Host) ReadRoomByID(ctx context.Context, id string) (messages.RoomSummary, error) {
	return messages.ReadRoom(ctx, h.home, id)
}

func (h *Host) SetRoomModel(ctx context.Context, id, model string) error {
	if err := messages.SetRoomModel(ctx, h.home, id, model); err != nil {
		return err
	}
	h.notifyRooms()
	return nil
}

func (h *Host) UpdateRoomSettings(ctx context.Context, id string, patch messages.RoomPatch) error {
	if err := messages.UpdateRoomSettings(ctx, h.home, id, patch); err != nil {
		return err
	}
	h.notifyRooms()
	return nil
}

func (h *Host) ReceiveMessage(ctx context.Context, id string, msg messages.Message) (messages.Record, error) {
	it := h.find(id)
	if it == nil || !it.on.Load() {
		return messages.Record{}, errors.New("消息扩展未启用")
	}
	if it.channel == nil {
		return messages.Record{}, errors.New("扩展没有入站能力")
	}
	return it.channel.Receive(ctx, msg)
}

func (h *Host) SendRoomMessage(ctx context.Context, targetRoomID, text string) (messages.Receipt, error) {
	return h.sendRoom(ctx, targetRoomID, messages.SendRequest{MsgType: "text", Text: &messages.Text{Content: text}})
}

func (h *Host) SendRoomFile(ctx context.Context, targetRoomID, path string) (messages.Receipt, error) {
	file, _ := json.Marshal(map[string]string{"path": path})
	return h.sendRoom(ctx, targetRoomID, messages.SendRequest{MsgType: "file", File: file})
}

func (h *Host) sendRoom(ctx context.Context, targetRoomID string, req messages.SendRequest) (messages.Receipt, error) {
	room, err := messages.RoomIdentityByID(h.home, targetRoomID)
	if err != nil {
		return messages.Receipt{}, err
	}
	it := h.find(config.ChannelKey(room.Channel, room.Username))
	if it == nil || it.channel == nil || !it.on.Load() {
		return messages.Receipt{}, errors.New("消息渠道未启用")
	}
	if !it.channel.CanSend() {
		return messages.Receipt{}, errors.New("这个渠道不支持外部发送")
	}
	username := it.channel.Account.Username
	req.RequestID, req.RoomID = messages.NewEventID(), room.Conversation
	return it.channel.Deliver(ctx, targetRoomID, username, req, func() error {
		if !it.on.Load() {
			return errors.New("消息渠道已停用")
		}
		return nil
	})
}

func (h *Host) ReadRoom(ctx context.Context, id, room string) (map[string]any, error) {
	it := h.find(id)
	if it == nil {
		return nil, errors.New("没有这个扩展")
	}
	if it.channel == nil {
		return nil, errors.New("扩展没有 Room 读取能力")
	}
	return it.channel.ReadRoom(ctx, room)
}

func (h *Host) GetRoomMedia(ctx context.Context, roomID, mediaID string) (messages.RoomMedia, error) {
	room, err := messages.RoomIdentityByID(h.home, roomID)
	if err != nil {
		return messages.RoomMedia{}, err
	}
	if it := h.find(config.ChannelKey(room.Channel, room.Username)); it != nil && it.channel != nil {
		return it.channel.GetRoomMedia(ctx, room, mediaID)
	}
	return messages.RoomMedia{Status: "unavailable"}, nil
}

func (h *Host) RelayDirectMessage(ctx context.Context, sourceRoomID string, req messages.RelayRequest) (messages.RelayResult, error) {
	room, err := messages.RoomIdentityByID(h.home, sourceRoomID)
	if err != nil {
		return messages.RelayResult{}, err
	}
	it := h.find(config.ChannelKey(room.Channel, room.Username))
	if it == nil || it.channel == nil || !it.on.Load() {
		return messages.RelayResult{}, errors.New("消息渠道未启用")
	}
	return it.channel.ReceiveRelay(ctx, room, req)
}

func writeRoomResponse(w http.ResponseWriter, data any, err error, errorStatus int) {
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		kit.WriteError(w, errorStatus, err.Error())
		return
	}
	kit.WriteJSON(w, http.StatusOK, data)
}

func (h *Host) MountRooms(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/rooms", func(w http.ResponseWriter, r *http.Request) {
		data, err := h.ListRooms(r.Context())
		writeRoomResponse(w, data, err, http.StatusInternalServerError)
	})
	mux.HandleFunc("GET /api/rooms/{id}", func(w http.ResponseWriter, r *http.Request) {
		data, err := h.ReadRoomByID(r.Context(), r.PathValue("id"))
		writeRoomResponse(w, data, err, http.StatusBadRequest)
	})
	mux.HandleFunc("PUT /api/rooms/{id}/settings", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var settings config.RoomSettings
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
		dec.DisallowUnknownFields()
		var extra any
		if dec.Decode(&settings) != nil || dec.Decode(&extra) != io.EOF {
			kit.WriteError(w, http.StatusBadRequest, "无效 Room 配置")
			return
		}
		if err := h.UpdateRoomSettings(r.Context(), r.PathValue("id"), messages.FullRoomPatch(settings)); err != nil {
			kit.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/messages/receive/{channel}", func(w http.ResponseWriter, r *http.Request) {
		var msg messages.Message
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, messages.MaxEventBytes)).Decode(&msg) != nil {
			kit.WriteError(w, http.StatusBadRequest, "无效入站消息")
			return
		}
		record, err := h.ReceiveMessage(r.Context(), r.PathValue("channel"), msg)
		writeRoomResponse(w, record, err, http.StatusBadRequest)
	})
	mux.HandleFunc("GET /api/rooms/{channel}/{room}", func(w http.ResponseWriter, r *http.Request) {
		data, err := h.ReadRoom(r.Context(), r.PathValue("channel"), r.PathValue("room"))
		writeRoomResponse(w, data, err, http.StatusBadRequest)
	})
}
