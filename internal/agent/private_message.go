package agent

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type PrivateMessageSigner struct {
	Node    string `json:"node"`
	Channel string `json:"channel"`
	Scope   string `json:"scope"`
	Server  string `json:"server"`
	key     []byte
}

type SenderIdentity struct {
	Authority string `json:"authority"`
	Subject   string `json:"subject"`
}

type PrivateMessage struct {
	Channel  string          `json:"channel"`
	Scope    string          `json:"scope"`
	Room     string          `json:"room"`
	Peer     string          `json:"peer"`
	ID       string          `json:"msgid"`
	Identity *SenderIdentity `json:"identity,omitempty"`
}

var signedPrivateMessageProfile string

type privateMessageProfile struct {
	PrivateMessageSigner
	KeyFD       int    `json:"keyFd"`
	Home        string `json:"home"`
	Keychain    string `json:"keychain"`
	Account     string `json:"account"`
	Requirement string `json:"requirement"`
}

func LoadPrivateMessageSigner(home string) (*PrivateMessageSigner, error) {
	raw, supplied := os.LookupEnv("AICAT_MESSAGE_ORIGIN")
	managed := signedPrivateMessageProfile != ""
	if managed {
		if supplied {
			return nil, errors.New("签名包已固定私聊消息配置")
		}
		decoded, err := base64.RawURLEncoding.DecodeString(signedPrivateMessageProfile)
		if err != nil {
			return nil, errors.New("无效的受管私聊消息配置")
		}
		raw = string(decoded)
	} else if !supplied {
		return nil, nil
	}
	var cfg privateMessageProfile
	if json.Unmarshal([]byte(raw), &cfg) != nil || cfg.Node == "" || cfg.Channel == "" || cfg.Scope == "" || cfg.Server == "" {
		return nil, errors.New("无效的私聊消息签名配置")
	}
	if managed {
		if !filepath.IsAbs(cfg.Home) || !filepath.IsAbs(cfg.Keychain) || cfg.Account == "" || cfg.Requirement == "" || cfg.KeyFD != 0 {
			return nil, errors.New("签名包缺少受管私聊消息配置")
		}
		if filepath.Clean(home) != cfg.Home {
			return nil, nil
		}
		key, err := readPrivateMessageKey(cfg)
		if err != nil {
			return nil, err
		}
		cfg.key = key
		return &cfg.PrivateMessageSigner, nil
	}
	if cfg.KeyFD < 3 {
		return nil, errors.New("无效的消息签名管道")
	}
	syscall.CloseOnExec(cfg.KeyFD)
	f := os.NewFile(uintptr(cfg.KeyFD), "private-message-key")
	if f == nil {
		return nil, errors.New("无效的消息签名管道")
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || stat.Mode()&(os.ModeNamedPipe|os.ModeSocket) == 0 {
		return nil, errors.New("需要从管道读取消息签名密钥")
	}
	key, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(key) < 32 || len(key) > 4096 {
		return nil, errors.New("无效的消息签名密钥")
	}
	cfg.key = key
	return &cfg.PrivateMessageSigner, nil
}

func (s *PrivateMessageSigner) roomBinding(room string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte("aicat/private-room/v1\x00" + s.Server + "\x00" + s.Scope + "\x00" + room))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *PrivateMessageSigner) bindRoom(config map[string]any) {
	if s == nil {
		return
	}
	prefix := "mcp_servers." + s.Server + ".http_headers.X-Aicat-"
	room, ok := config[prefix+"Room"].(string)
	if ok && config[prefix+"Room-Kind"] == "direct" && config[prefix+"Scope"] == s.Scope && config[prefix+"Channel"] == s.Channel {
		config[prefix+"Private-Room"] = s.roomBinding(room)
	}
}

func (s *PrivateMessageSigner) metadata(thread string, message *PrivateMessage) map[string]string {
	if s == nil || message == nil || message.Channel != s.Channel || message.Scope != s.Scope {
		return map[string]string{}
	}
	payload, _ := json.Marshal(struct {
		*PrivateMessage
		Node     string `json:"node"`
		Audience string `json:"audience"`
		Thread   string `json:"thread"`
		At       int64  `json:"at"`
	}{message, s.Node, s.Server, thread, time.Now().Unix()})
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte("aicat/private-message/v1\x00" + s.roomBinding(message.Room) + "\x00" + encoded))
	return map[string]string{"aicat_private_message": encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
}
