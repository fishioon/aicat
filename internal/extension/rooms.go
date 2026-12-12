package extension

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/messages"
)

func (h *Host) ListRooms(ctx context.Context) ([]messages.RoomSummary, error) {
	return messages.ListRooms(ctx, h.home)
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

func (h *Host) ReceiveMessage(ctx context.Context, id string, event messages.Event) (messages.Record, error) {
	it := h.find(id)
	if it == nil || !it.on.Load() {
		return messages.Record{}, errors.New("消息扩展未启用")
	}
	if it.channel == nil {
		return messages.Record{}, errors.New("扩展没有入站能力")
	}
	return it.channel.Receive(ctx, event)
}

func (h *Host) SendRoomMessage(ctx context.Context, targetRoomID, text string) (messages.Receipt, error) {
	return h.sendRoom(ctx, targetRoomID, messages.Message{Type: "text", ArchiveBody: messages.ArchiveBody{Text: &messages.Text{Content: text}}})
}

func (h *Host) SendRoomFile(ctx context.Context, targetRoomID, path string) (messages.Receipt, error) {
	file, _ := json.Marshal(map[string]string{"path": path})
	return h.sendRoom(ctx, targetRoomID, messages.Message{Type: "file", ArchiveBody: messages.ArchiveBody{File: file}})
}

func (h *Host) sendRoom(ctx context.Context, targetRoomID string, message messages.Message) (messages.Receipt, error) {
	room, err := messages.RoomIdentityByID(h.home, targetRoomID)
	if err != nil {
		return messages.Receipt{}, err
	}
	message.Action = "send"
	message.RoomID = room.Conversation
	event := messages.Event{
		Subject:     targetRoomID,
		SpecVersion: "1.0",
		ID:          messages.NewEventID(),
		Source:      "aicat-agent://mcp",
		Type:        messages.SendRequested,
		ContentType: "application/json",
		Data:        message,
	}
	return h.SendMessage(ctx, room.Channel, event)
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
	it := h.find(room.Channel)
	if it == nil || it.channel == nil {
		return messages.RoomMedia{Status: "unavailable"}, nil
	}
	return it.channel.GetRoomMedia(ctx, room, mediaID)
}

func writeRoomResponse(w http.ResponseWriter, data any, err error, errorStatus int) {
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		http.Error(w, err.Error(), errorStatus)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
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
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
		decoder.DisallowUnknownFields()
		var extra any
		if decoder.Decode(&settings) != nil || decoder.Decode(&extra) != io.EOF {
			http.Error(w, "无效 Room 配置", http.StatusBadRequest)
			return
		}
		if err := messages.ReplaceRoomSettings(r.Context(), h.home, r.PathValue("id"), settings); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		h.notifyRooms()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/messages/receive/{channel}", func(w http.ResponseWriter, r *http.Request) {
		var event messages.Event
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, messages.MaxEventBytes)).Decode(&event) != nil {
			http.Error(w, "无效入站消息", 400)
			return
		}
		record, err := h.ReceiveMessage(r.Context(), r.PathValue("channel"), event)
		writeRoomResponse(w, record, err, http.StatusBadRequest)
	})
	mux.HandleFunc("GET /api/rooms/{channel}/{room}", func(w http.ResponseWriter, r *http.Request) {
		data, err := h.ReadRoom(r.Context(), r.PathValue("channel"), r.PathValue("room"))
		writeRoomResponse(w, data, err, http.StatusBadRequest)
	})
}
