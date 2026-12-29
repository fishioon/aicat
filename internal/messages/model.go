package messages

import (
	"cmp"
	"encoding/json"
	"errors"
	"iter"
	"reflect"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/scheduler"
)

type MessageType string

const (
	TypeText       MessageType = "text"
	TypeImage      MessageType = "image"
	TypeVoice      MessageType = "voice"
	TypeVideo      MessageType = "video"
	TypeFile       MessageType = "file"
	TypeLink       MessageType = "link"
	TypeCard       MessageType = "card"
	TypeLocation   MessageType = "location"
	TypeEmotion    MessageType = "emotion"
	TypeWeapp      MessageType = "weapp"
	TypeRevoke     MessageType = "revoke"
	TypeRedPacket  MessageType = "redpacket"
	TypeTransfer   MessageType = "transfer"
	TypeSphFeed    MessageType = "sphfeed"
	TypeNews       MessageType = "news"
	TypeSystem     MessageType = "system"
	TypeEvent      MessageType = "event"
	TypeVoip       MessageType = "voip"
	TypeMixed      MessageType = "mixed"
	TypeChatRecord MessageType = "chatrecord"
	TypeSchedule   MessageType = "schedule"
	TypeRelay      MessageType = "relay"
	TypeUnknown    MessageType = "unknown"
)

const (
	MaxMessageBytes = 256 << 10
	InternalFrom    = "aicat"
)

type Progress struct {
	Steps   []string `json:"steps,omitempty"`
	Current int      `json:"current"`
	Hint    string   `json:"hint,omitempty"`
	URL     string   `json:"url,omitempty"`
}

type SenderIdentity struct {
	Authority string `json:"authority"`
	Subject   string `json:"subject"`
}

type Text struct {
	Content string `json:"content"`
}

type Image struct {
	MediaID  string `json:"media_id,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Filesize int64  `json:"filesize,omitempty"`
}

type Voice struct {
	MediaID    string `json:"media_id,omitempty"`
	VoiceSize  int64  `json:"voice_size,omitempty"`
	PlayLength int    `json:"play_length,omitempty"`
}

type Video struct {
	MediaID    string `json:"media_id,omitempty"`
	Filesize   int64  `json:"filesize,omitempty"`
	PlayLength int    `json:"play_length,omitempty"`
}

type File struct {
	MediaID  string `json:"media_id,omitempty"`
	Filename string `json:"filename,omitempty"`
	FileExt  string `json:"fileext,omitempty"`
	Filesize int64  `json:"filesize,omitempty"`
}

type Link struct {
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	LinkURL     string `json:"link_url,omitempty"`
	ImageURL    string `json:"image_url,omitempty"`
}

type Card struct {
	CorpName string `json:"corpname,omitempty"`
	UserID   string `json:"userid,omitempty"`
}

type Location struct {
	Longitude float64 `json:"longitude,omitempty"`
	Latitude  float64 `json:"latitude,omitempty"`
	Address   string  `json:"address,omitempty"`
	Title     string  `json:"title,omitempty"`
	Zoom      int     `json:"zoom,omitempty"`
}

type Emotion struct {
	MediaID   string `json:"media_id,omitempty"`
	Type      int    `json:"type,omitempty"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
	ImageSize int64  `json:"imagesize,omitempty"`
}

type Weapp struct {
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Username    string `json:"username,omitempty"`
	DisplayName string `json:"displayname,omitempty"`
}

type Revoke struct {
	PreMsgID string `json:"pre_msgid,omitempty"`
}

type RedPacket struct {
	Type        int    `json:"type,omitempty"`
	Wish        string `json:"wish,omitempty"`
	TotalCnt    int    `json:"totalcnt,omitempty"`
	TotalAmount int64  `json:"totalamount,omitempty"`
}

type Transfer struct {
	AmountFen int64  `json:"amount_fen,omitempty"`
	Status    string `json:"status,omitempty"`
}

type SphFeed struct {
	FeedType int    `json:"feed_type,omitempty"`
	SphName  string `json:"sph_name,omitempty"`
	FeedDesc string `json:"feed_desc,omitempty"`
}

type NewsItem struct {
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	URL         string `json:"url,omitempty"`
	PicURL      string `json:"picurl,omitempty"`
}

type News struct {
	Item []NewsItem `json:"item,omitempty"`
}

type SystemItem struct {
	Title string `json:"title,omitempty"`
	Value string `json:"value,omitempty"`
}

type System struct {
	Title           string       `json:"title,omitempty"`
	Description     string       `json:"description,omitempty"`
	Filename        string       `json:"filename,omitempty"`
	SizeDescription string       `json:"size_description,omitempty"`
	AmountFen       int64        `json:"amount_fen,omitempty"`
	Source          string       `json:"source,omitempty"`
	From            string       `json:"from,omitempty"`
	To              string       `json:"to,omitempty"`
	URL             string       `json:"url,omitempty"`
	Item            []SystemItem `json:"item,omitempty"`
}

type EventItem struct {
	UserID      string `json:"user_id,omitempty"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
}

type Event struct {
	Event       string      `json:"event,omitempty"`
	Description string      `json:"description,omitempty"`
	Item        []EventItem `json:"item,omitempty"`
}

type Voip struct {
	Description string `json:"description,omitempty"`
}

type MixedItem struct {
	MsgType MessageType `json:"msgtype"`
	Payload
}

type Mixed struct {
	Item []MixedItem `json:"item"`
}

type ChatRecordItem struct {
	MsgType MessageType `json:"msgtype"`
	MsgTime int64       `json:"msgtime,omitempty"`
	Payload
}

type ChatRecord struct {
	Title string           `json:"title,omitempty"`
	Item  []ChatRecordItem `json:"item"`
}

type Unknown struct {
	MsgType     string `json:"msgtype"`
	Description string `json:"description,omitempty"`
}

type Payload struct {
	Text       *Text       `json:"text,omitempty"`
	Image      *Image      `json:"image,omitempty"`
	Voice      *Voice      `json:"voice,omitempty"`
	Video      *Video      `json:"video,omitempty"`
	File       *File       `json:"file,omitempty"`
	Link       *Link       `json:"link,omitempty"`
	Card       *Card       `json:"card,omitempty"`
	Location   *Location   `json:"location,omitempty"`
	Emotion    *Emotion    `json:"emotion,omitempty"`
	Weapp      *Weapp      `json:"weapp,omitempty"`
	Revoke     *Revoke     `json:"revoke,omitempty"`
	RedPacket  *RedPacket  `json:"redpacket,omitempty"`
	Transfer   *Transfer   `json:"transfer,omitempty"`
	SphFeed    *SphFeed    `json:"sphfeed,omitempty"`
	News       *News       `json:"news,omitempty"`
	System     *System     `json:"system,omitempty"`
	Event      *Event      `json:"event,omitempty"`
	Voip       *Voip       `json:"voip,omitempty"`
	Mixed      *Mixed      `json:"mixed,omitempty"`
	ChatRecord *ChatRecord `json:"chatrecord,omitempty"`
	Unknown    *Unknown    `json:"unknown,omitempty"`
}

type MessageHeader struct {
	MsgID          string          `json:"msgid"`
	From           string          `json:"from,omitempty"`
	MsgTime        int64           `json:"msgtime"`
	MsgType        MessageType     `json:"msgtype"`
	ReplyTo        string          `json:"reply_to,omitempty"`
	MentionIDs     []string        `json:"mention_ids,omitempty"`
	SenderIdentity *SenderIdentity `json:"sender_identity,omitempty"`
}

type RelayMessage struct {
	MessageHeader
	Payload
}

type Relay struct {
	Message RelayMessage   `json:"message"`
	Context []RelayMessage `json:"context,omitempty"`
	Note    string         `json:"note,omitempty"`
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

type Content struct {
	Payload
	Schedule *scheduler.Occurrence `json:"schedule,omitempty"`
	Relay    *Relay                `json:"relay,omitempty"`
}

type Message struct {
	MessageHeader
	RoomID string `json:"roomid"`
	Content
}

func (m Message) toRelayMessage() RelayMessage {
	return RelayMessage{MessageHeader: m.MessageHeader, Payload: m.Payload}
}

func (m Message) isInternal() bool {
	return m.From == InternalFrom
}

func (m Message) ShouldArchive() bool {
	return m.MsgType != TypeSchedule
}

func (m Message) TextContent() string {
	if m.Text == nil {
		return ""
	}
	return m.Text.Content
}

var payloadTypes = func() []MessageType {
	t := reflect.TypeFor[Payload]()
	names := make([]MessageType, t.NumField())
	for i := range names {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		names[i] = MessageType(name)
	}
	return names
}()

func (p *Payload) matches(kind MessageType) bool {
	fields := reflect.ValueOf(p).Elem()
	var found bool
	for i, name := range payloadTypes {
		if fields.Field(i).IsNil() {
			continue
		}
		if found || name != kind {
			return false
		}
		found = true
	}
	return found
}

const maxMessageDepth = 32

func (p *Payload) children() iter.Seq2[MessageType, *Payload] {
	return func(yield func(MessageType, *Payload) bool) {
		if p.Mixed != nil {
			for i := range p.Mixed.Item {
				item := &p.Mixed.Item[i]
				if !yield(item.MsgType, &item.Payload) {
					return
				}
			}
		}
		if p.ChatRecord != nil {
			for i := range p.ChatRecord.Item {
				item := &p.ChatRecord.Item[i]
				if !yield(item.MsgType, &item.Payload) {
					return
				}
			}
		}
	}
}

func (p *Payload) validate(msgType MessageType, depth int) error {
	if depth > maxMessageDepth || !p.matches(msgType) {
		return errors.New("无效消息体")
	}
	if p.Unknown != nil && strings.TrimSpace(p.Unknown.MsgType) == "" {
		return errors.New("未知消息缺少原始类型")
	}
	if p.Mixed != nil && len(p.Mixed.Item) == 0 || p.ChatRecord != nil && len(p.ChatRecord.Item) == 0 {
		return errors.New("组合消息不能为空")
	}
	for kind, child := range p.children() {
		if err := child.validate(kind, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (m Message) validateExternal() error {
	if m.From == InternalFrom {
		return errors.New("外部消息不允许使用内部发送者")
	}
	return m.ValidateMessage()
}

func (m Message) ValidateMessage() error {
	if m.MsgID == "" || len(m.MsgID) > 256 || m.RoomID == "" || len(m.RoomID) > 256 || m.MsgType == "" {
		return errors.New("无效消息")
	}
	if m.MsgTime <= 0 || m.MsgTime > 253402300799999 {
		return errors.New("无效消息时间")
	}
	if len(m.ReplyTo) > 256 || (m.ReplyTo != "" && m.ReplyTo == m.MsgID) {
		return errors.New("无效引用消息")
	}
	if m.From == InternalFrom {
		switch m.MsgType {
		case TypeSchedule:
			if m.Schedule == nil || m.Relay != nil || m.Payload != (Payload{}) {
				return errors.New("无效定时消息")
			}
		case TypeRelay:
			if m.Relay == nil || m.Schedule != nil || m.Payload != (Payload{}) || m.Relay.Message.MsgID == "" {
				return errors.New("无效转交消息")
			}
			if err := m.Relay.Message.Payload.validate(m.Relay.Message.MsgType, 0); err != nil {
				return err
			}
			for _, ctxMsg := range m.Relay.Context {
				if err := ctxMsg.Payload.validate(ctxMsg.MsgType, 0); err != nil {
					return err
				}
			}
		default:
			return errors.New("无效内部消息")
		}
	} else {
		if m.MsgType == TypeSchedule || m.MsgType == TypeRelay || m.Schedule != nil || m.Relay != nil {
			return errors.New("外部消息不允许使用内部消息类型")
		}
		if err := m.Payload.validate(m.MsgType, 0); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(m)
	if err != nil || len(raw) > MaxMessageBytes {
		return errors.New("消息体过大或无法序列化")
	}
	return nil
}

func (p *Payload) previewText(msgType MessageType) string {
	var text string
	switch msgType {
	case TypeText:
		if p.Text != nil {
			text = p.Text.Content
		}
	case TypeLink:
		if p.Link != nil {
			if p.Link.Title != "" && p.Link.LinkURL != "" {
				text = p.Link.Title + " " + p.Link.LinkURL
			} else {
				text = cmp.Or(p.Link.Title, p.Link.LinkURL)
			}
		}
	case TypeFile:
		if p.File != nil {
			text = p.File.Filename
		}
	case TypeNews:
		if p.News != nil && len(p.News.Item) > 0 {
			text = cmp.Or(p.News.Item[0].Title, p.News.Item[0].URL)
		}
	case TypeLocation:
		if p.Location != nil {
			text = cmp.Or(p.Location.Title, p.Location.Address)
		}
	case TypeWeapp:
		if p.Weapp != nil {
			text = cmp.Or(p.Weapp.Title, p.Weapp.DisplayName)
		}
	case TypeCard:
		if p.Card != nil {
			text = cmp.Or(p.Card.CorpName, p.Card.UserID)
		}
	case TypeMixed, TypeChatRecord:
		var parts []string
		if p.ChatRecord != nil {
			parts = append(parts, p.ChatRecord.Title)
		}
		for kind, child := range p.children() {
			parts = append(parts, child.previewText(kind))
		}
		text = strings.Join(parts, " ")
	case TypeSphFeed:
		if p.SphFeed != nil {
			text = cmp.Or(p.SphFeed.FeedDesc, p.SphFeed.SphName)
		}
	case TypeSystem:
		if p.System != nil {
			text = cmp.Or(p.System.Title, p.System.Description)
		}
	case TypeEvent:
		if p.Event != nil {
			text = cmp.Or(p.Event.Description, p.Event.Event)
		}
	case TypeVoip:
		if p.Voip != nil {
			text = p.Voip.Description
		}
	case TypeUnknown:
		if p.Unknown != nil {
			text = p.Unknown.Description
		}
	}
	return text
}

func (m Message) Preview() string {
	if m.Relay != nil {
		m.MsgType, m.Payload = m.Relay.Message.MsgType, m.Relay.Message.Payload
	}
	text := strings.Join(strings.Fields(m.Payload.previewText(m.MsgType)), " ")
	if runes := []rune(text); len(runes) > 160 {
		return string(runes[:160]) + "…"
	}
	return text
}

func (p Payload) findMediaType(msgType MessageType, mediaID string, depth int) MessageType {
	if depth > maxMessageDepth || mediaID == "" {
		return ""
	}
	switch msgType {
	case TypeImage:
		if p.Image != nil && p.Image.MediaID == mediaID {
			return TypeImage
		}
	case TypeFile:
		if p.File != nil && p.File.MediaID == mediaID {
			return TypeFile
		}
	case TypeVoice:
		if p.Voice != nil && p.Voice.MediaID == mediaID {
			return TypeVoice
		}
	case TypeVideo:
		if p.Video != nil && p.Video.MediaID == mediaID {
			return TypeVideo
		}
	case TypeEmotion:
		if p.Emotion != nil && p.Emotion.MediaID == mediaID {
			return TypeEmotion
		}
	case TypeMixed, TypeChatRecord:
		for kind, child := range p.children() {
			if found := child.findMediaType(kind, mediaID, depth+1); found != "" {
				return found
			}
		}
	}
	return ""
}

type SendFile struct {
	MediaID string `json:"media_id"`
}

type SendRequest struct {
	RequestID string      `json:"request_id"`
	RoomID    string      `json:"roomid"`
	MsgType   MessageType `json:"msgtype"`
	Text      *Text       `json:"text,omitempty"`
	File      *SendFile   `json:"file,omitempty"`
}

type Receipt struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	MsgID  string `json:"msgid,omitempty"`
	Error  string `json:"error,omitempty"`
}

type AccountConfig struct {
	Values map[string]any `json:"values,omitempty"`
	Secret string         `json:"secret,omitempty"`
}

type AccountRoomSettings struct {
	config.RoomSettings
	AgentOverride bool `json:"agentOverride"`
	ModelOverride bool `json:"modelOverride"`
}

type State struct {
	TriggerDefaults map[string]AccountRoomSettings `json:"triggerDefaults,omitempty"`
	CanOpenWeb      bool                           `json:"canOpenWeb,omitempty"`
	Endpoint        string                         `json:"endpoint,omitempty"`
	Username        string                         `json:"username,omitempty"`
	AccountName     string                         `json:"accountName,omitempty"`
	OrganizationID  string                         `json:"organizationId,omitempty"`
	Icon            string                         `json:"icon,omitempty"`
	ServiceName     string                         `json:"-"`
	SavedSecrets    []string                       `json:"savedSecrets,omitempty"`
	AccountID       string                         `json:"accountId"`
	Configured      bool                           `json:"configured"`
	Validated       bool                           `json:"validated"`
	Phase           string                         `json:"phase"`
	Progress        *Progress                      `json:"progress,omitempty"`
	Error           string                         `json:"error"`
	PID             int                            `json:"pid"`
}

type RoomMedia struct {
	Status   string `json:"status"`
	Path     string `json:"path,omitempty"`
	Filename string `json:"filename,omitempty"`
}

type User struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
	Remark string `json:"remark,omitempty"`
}

type Room struct {
	ID string `json:"id"`
	RoomProfile
}

type RoomProfile struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Avatar  string `json:"avatar,omitempty"`
	Members []User `json:"members,omitempty"`
}

func (r Room) Member(id string) (User, bool) {
	for _, u := range r.Members {
		if u.ID == id {
			return u, true
		}
	}
	return User{}, false
}

type RoomIdentity struct {
	ID           string `json:"id"`
	Channel      string `json:"channel"`
	AccountID    string `json:"accountId"`
	Conversation string `json:"conversation"`
	CreatedAt    string `json:"createdAt"`
}

type RoomRecord struct {
	RoomIdentity
	pluginID string
	kind     string
	Settings *config.RoomOverrides `json:"settings,omitempty"`
	Runtime  *agent.SessionState   `json:"runtime,omitempty"`
}

type RoomSummary struct {
	AgentOverride bool `json:"agentOverride"`
	ModelOverride bool `json:"modelOverride"`
	RoomIdentity
	MessageBytes    int64               `json:"messageBytes"`
	DisplayName     string              `json:"displayName"`
	Room            RoomProfile         `json:"room"`
	LastMessage     string              `json:"lastMessage"`
	LastMessageType string              `json:"lastMessageType,omitempty"`
	UpdatedAt       time.Time           `json:"updatedAt"`
	Settings        config.RoomSettings `json:"settings"`
}

type RoomPatch struct {
	Model *string `json:"model,omitempty"`
	Name  *string `json:"name,omitempty"`
	Agent *string `json:"agent,omitempty"`
	config.RoomTemplate
}
