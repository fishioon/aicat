package messages

import (
	"encoding/json"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelhost"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/scheduler"
)

const (
	MaxEventBytes     = 256 << 10
	roomRecordVersion = 2
)

type SendRequest struct {
	RequestID  string          `json:"request_id"`
	RoomID     string          `json:"roomid"`
	ReplyTo    string          `json:"reply_to,omitempty"`
	MentionIDs []string        `json:"mention_ids,omitempty"`
	MsgType    string          `json:"msgtype"`
	Text       *Text           `json:"text,omitempty"`
	File       json.RawMessage `json:"file,omitempty"`
	Image      json.RawMessage `json:"image,omitempty"`
}

type Text struct {
	Content string `json:"content"`
}

type ArchiveBody struct {
	Text                *Text           `json:"text,omitempty"`
	Image               json.RawMessage `json:"image,omitempty"`
	Voice               json.RawMessage `json:"voice,omitempty"`
	Video               json.RawMessage `json:"video,omitempty"`
	File                json.RawMessage `json:"file,omitempty"`
	Link                json.RawMessage `json:"link,omitempty"`
	Card                json.RawMessage `json:"card,omitempty"`
	Location            json.RawMessage `json:"location,omitempty"`
	Emotion             json.RawMessage `json:"emotion,omitempty"`
	Weapp               json.RawMessage `json:"weapp,omitempty"`
	ChatRecord          json.RawMessage `json:"chatrecord,omitempty"`
	Revoke              json.RawMessage `json:"revoke,omitempty"`
	Agree               json.RawMessage `json:"agree,omitempty"`
	Disagree            json.RawMessage `json:"disagree,omitempty"`
	Todo                json.RawMessage `json:"todo,omitempty"`
	Vote                json.RawMessage `json:"vote,omitempty"`
	Collect             json.RawMessage `json:"collect,omitempty"`
	RedPacket           json.RawMessage `json:"redpacket,omitempty"`
	Transfer            json.RawMessage `json:"transfer,omitempty"`
	Meeting             json.RawMessage `json:"meeting,omitempty"`
	DocMsg              json.RawMessage `json:"docmsg,omitempty"`
	Markdown            json.RawMessage `json:"markdown,omitempty"`
	Info                json.RawMessage `json:"info,omitempty"`
	Calendar            json.RawMessage `json:"calendar,omitempty"`
	Mixed               json.RawMessage `json:"mixed,omitempty"`
	MeetingVoiceCall    json.RawMessage `json:"meeting_voice_call,omitempty"`
	VoipDocShare        json.RawMessage `json:"voip_doc_share,omitempty"`
	ExternalRedPacket   json.RawMessage `json:"external_redpacket,omitempty"`
	SphFeed             json.RawMessage `json:"sphfeed,omitempty"`
	VoipText            json.RawMessage `json:"voiptext,omitempty"`
	QydiskFile          json.RawMessage `json:"qydiskfile,omitempty"`
	MeetingNotification json.RawMessage `json:"meeting_notification,omitempty"`
	Unknown             json.RawMessage `json:"unknown,omitempty"`
}

type SenderIdentity struct {
	Authority string `json:"authority"`
	Subject   string `json:"subject"`
}

type RelayContext struct {
	SourceRoomID       string    `json:"source_room_id,omitempty"`
	SourceConversation string    `json:"source_conversation,omitempty"`
	SourceRoomName     string    `json:"source_room_name,omitempty"`
	SourceMessageID    string    `json:"source_message_id"`
	RequesterID        string    `json:"requester_id"`
	RequesterName      string    `json:"requester_name,omitempty"`
	Note               string    `json:"note,omitempty"`
	Messages           []Message `json:"messages,omitempty"`
}

type RelayRequest struct {
	SourceMessageID   string   `json:"source_message_id"`
	ContextMessageIDs []string `json:"context_message_ids,omitempty"`
	Message           string   `json:"message,omitempty"`
}

type RelayResult struct {
	Status  string `json:"status"`
	RelayID string `json:"relay_id,omitempty"`
	Message string `json:"message,omitempty"`
}

type Message struct {
	SenderIdentity *SenderIdentity       `json:"sender_identity,omitempty"`
	Schedule       *scheduler.Occurrence `json:"schedule,omitempty"`
	Relay          *RelayContext         `json:"relay,omitempty"`
	Historical     bool                  `json:"historical,omitempty"`
	Summary        string                `json:"summary,omitempty"`
	ContextKey     string                `json:"context_key,omitempty"`
	LocalID        string                `json:"local_id,omitempty"`
	ServerID       string                `json:"server_id,omitempty"`
	Sequence       string                `json:"sequence,omitempty"`
	ContentType    int64                 `json:"content_type,omitempty"`
	Flag           int64                 `json:"flag,omitempty"`
	Self           bool                  `json:"self,omitempty"`
	RoomType       string                `json:"room_type,omitempty"`
	MentionIDs     []string              `json:"mention_ids,omitempty"`
	MentionStatus  string                `json:"mention_status,omitempty"`
	SenderKind     string                `json:"sender_kind,omitempty"`
	SenderRemark   string                `json:"sender_remark,omitempty"`
	MediaStatus    string                `json:"media_status,omitempty"`
	ID             string                `json:"msgid,omitempty"`
	ReplyTo        string                `json:"reply_to,omitempty"`
	Action         string                `json:"action"`
	From           string                `json:"from,omitempty"`
	ToList         []string              `json:"tolist,omitempty"`
	RoomID         string                `json:"roomid"`
	Time           *int64                `json:"msgtime,omitempty"`
	Type           string                `json:"msgtype"`
	ArchiveBody
}

func (m Message) TextContent() string {
	if m.Text == nil {
		return ""
	}
	return m.Text.Content
}

type AccountConfig struct {
	Values    map[string]any `json:"values,omitempty"`
	AccountID string         `json:"accountId"`
	Secret    string         `json:"secret"`
}

type Receipt struct {
	Delivery
}

type Delivery struct {
	Source string          `json:"source"`
	ID     string          `json:"id"`
	Status string          `json:"status"`
	Result *PlatformResult `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

type PlatformResult struct {
	MessageID    string `json:"messageId,omitempty"`
	ChatID       string `json:"chatId"`
	Channel      string `json:"channel"`
	Confirmation string `json:"confirmation,omitempty"`
}

type Record struct {
	ID           string  `json:"id"`
	RecordedAt   string  `json:"recordedAt"`
	Offset       int64   `json:"offset"`
	Outbound     bool    `json:"outbound,omitempty"`
	Message      Message `json:"message"`
	Status       string  `json:"status,omitempty"`
	TaskStatus   string  `json:"taskStatus,omitempty"`
	Error        string  `json:"error,omitempty"`
	Confirmation string  `json:"confirmation,omitempty"`
}

type State struct {
	Endpoint     string                `json:"endpoint,omitempty"`
	Icon         string                `json:"icon,omitempty"`
	ServiceName  string                `json:"-"`
	SavedSecrets []string              `json:"savedSecrets,omitempty"`
	AccountID    string                `json:"accountId"`
	Configured   bool                  `json:"configured"`
	Validated    bool                  `json:"validated"`
	Phase        string                `json:"phase"`
	Progress     *channelhost.Progress `json:"progress,omitempty"`
	Error        string                `json:"error"`
	PID          int                   `json:"pid"`
}

type RoomMedia struct {
	Status   string `json:"status"`
	Path     string `json:"path,omitempty"`
	Filename string `json:"filename,omitempty"`
}

type PersonPresentation struct {
	Name     string `json:"name"`
	Username string `json:"username,omitempty"`
	Avatar   string `json:"avatar"`
}

type RoomPresentation struct {
	RoomID  string                        `json:"roomid"`
	Name    string                        `json:"name"`
	Avatar  string                        `json:"avatar"`
	Kind    string                        `json:"kind"`
	Members map[string]PersonPresentation `json:"members"`
}

type RoomIdentity struct {
	ID           string `json:"id"`
	Channel      string `json:"channel"`
	Source       string `json:"source"`
	Conversation string `json:"conversation"`
	CreatedAt    string `json:"createdAt"`
}

type RoomRecord struct {
	Version int `json:"version"`
	RoomIdentity
	Settings *roomOverrides      `json:"settings,omitempty"`
	Runtime  *agent.SessionState `json:"runtime,omitempty"`
}

type RoomSummary struct {
	RoomIdentity
	MessageBytes    int64               `json:"messageBytes"`
	DisplayName     string              `json:"displayName"`
	Presentation    RoomPresentation    `json:"presentation"`
	LastMessage     string              `json:"lastMessage"`
	LastMessageType string              `json:"lastMessageType,omitempty"`
	UpdatedAt       time.Time           `json:"updatedAt"`
	Settings        config.RoomSettings `json:"settings"`
}

type RoomPatch struct {
	Name  *string `json:"name,omitempty"`
	Agent *string `json:"agent,omitempty"`
	config.RoomTemplate
}

type Task struct {
	Settings             config.RoomSettings `json:"settings"`
	ConfigurationVersion string              `json:"configurationVersion"`
	ID                   string              `json:"id"`
	Account              string              `json:"account"`
	Source               string              `json:"source"`
	Room                 string              `json:"room"`
	Log                  string              `json:"log"`
	Status               string              `json:"status"`
	Error                string              `json:"error,omitempty"`
	CreatedAt            string              `json:"createdAt"`
	Trigger              Message             `json:"trigger"`
}
