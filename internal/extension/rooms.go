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

type roomReceiver interface {
	Receive(context.Context, messages.Event) (messages.Record, error)
}
type roomReader interface {
	ReadRoom(context.Context, string) (map[string]any, error)
}

func (h *Host) ListRooms(ctx context.Context) ([]messages.RoomSummary, error) {
	return messages.ListRooms(ctx, h.home)
}

func (h *Host) ReadRoomByID(ctx context.Context, id string) (messages.RoomSummary, error) {
	return messages.ReadRoom(ctx, h.home, id)
}

func (h *Host) ReceiveMessage(ctx context.Context, id string, event messages.Event) (messages.Record, error) {
	it := h.find(id)
	if it == nil || !it.on.Load() {
		return messages.Record{}, errors.New("消息扩展未启用")
	}
	receiver, ok := it.parts.Messages.(roomReceiver)
	if !ok {
		return messages.Record{}, errors.New("扩展没有入站能力")
	}
	return receiver.Receive(ctx, event)
}

func (h *Host) SendRoomMessage(ctx context.Context, targetRoomID, text string) (messages.Receipt, error) {
	return h.sendRoom(ctx, targetRoomID, messages.Message{Type: "text", ArchiveBody: messages.ArchiveBody{Text: &messages.Text{Content: text}}})
}

func (h *Host) SendRoomImage(ctx context.Context, targetRoomID, path string) (messages.Receipt, error) {
	image, _ := json.Marshal(map[string]string{"path": path})
	return h.sendRoom(ctx, targetRoomID, messages.Message{Type: "image", ArchiveBody: messages.ArchiveBody{Image: image}})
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
	reader, ok := it.parts.Messages.(roomReader)
	if !ok {
		return nil, errors.New("扩展没有 Room 读取能力")
	}
	return reader.ReadRoom(ctx, room)
}

func (h *Host) GetRoomMedia(ctx context.Context, roomID, mediaID string) (messages.RoomMedia, error) {
	room, err := messages.RoomIdentityByID(h.home, roomID)
	if err != nil {
		return messages.RoomMedia{}, err
	}
	it := h.find(room.Channel)
	if it == nil {
		return messages.RoomMedia{Status: "unavailable"}, nil
	}
	reader, ok := it.parts.Messages.(interface {
		GetRoomMedia(context.Context, messages.RoomIdentity, string) (messages.RoomMedia, error)
	})
	if !ok {
		return messages.RoomMedia{Status: "unavailable"}, nil
	}
	return reader.GetRoomMedia(ctx, room, mediaID)
}

func (h *Host) mountRooms(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/rooms", func(w http.ResponseWriter, r *http.Request) {
		data, err := h.ListRooms(r.Context())
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(data)
	})
	mux.HandleFunc("GET /api/rooms/{id}", func(w http.ResponseWriter, r *http.Request) {
		data, err := h.ReadRoomByID(r.Context(), r.PathValue("id"))
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(data)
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
		if err := messages.UpdateRoomSettings(r.Context(), h.home, r.PathValue("id"), settings); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if h.changed != nil {
			h.changed()
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/messages/receive/{channel}", func(w http.ResponseWriter, r *http.Request) {
		var event messages.Event
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, messages.MaxEventBytes)).Decode(&event) != nil {
			http.Error(w, "无效入站消息", 400)
			return
		}
		record, err := h.ReceiveMessage(r.Context(), r.PathValue("channel"), event)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		_ = json.NewEncoder(w).Encode(record)
	})
	mux.HandleFunc("GET /api/rooms/{channel}/{room}", func(w http.ResponseWriter, r *http.Request) {
		data, err := h.ReadRoom(r.Context(), r.PathValue("channel"), r.PathValue("room"))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		_ = json.NewEncoder(w).Encode(data)
	})
}
