package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/fishioon/aicat/internal/config"
)

const (
	defaultWeComUploadURL  = "https://qyapi.weixin.qq.com/cli/file/upload"
	maxWeComUploadBytes    = 100 << 20
	maxWeComResponseBytes  = 1 << 20
	wecomTokenTimeout      = 20 * time.Second
	wecomFileUploadTimeout = 120 * time.Second
)

var validRoomIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type roomHeadersKey struct{}

type roomHeaders struct {
	Room         string
	RoomKind     string
	Channel      string
	Scope        string
	Peer         string
	PeerIdentity string
	PeerProfile  string
}

func withRoomHeaders(ctx context.Context, h http.Header) context.Context {
	return context.WithValue(ctx, roomHeadersKey{}, roomHeaders{
		Room:         strings.TrimSpace(h.Get("X-Aicat-Room")),
		RoomKind:     strings.TrimSpace(h.Get("X-Aicat-Room-Kind")),
		Channel:      strings.TrimSpace(h.Get("X-Aicat-Channel")),
		Scope:        strings.TrimSpace(h.Get("X-Aicat-Scope")),
		Peer:         strings.TrimSpace(h.Get("X-Aicat-Peer")),
		PeerIdentity: strings.TrimSpace(h.Get("X-Aicat-Peer-Identity")),
		PeerProfile:  strings.TrimSpace(h.Get("X-Aicat-Peer-Profile")),
	})
}

func roomHeadersFromContext(ctx context.Context) roomHeaders {
	h, _ := ctx.Value(roomHeadersKey{}).(roomHeaders)
	return h
}

type WeComUploadInput struct {
	Path string `json:"path" jsonschema:"Path relative to the current Room workspace directory. Regular file up to 100 MiB."`
}

type WeComUploadOutput struct {
	Status   string `json:"status"`
	MediaID  string `json:"media_id,omitempty"`
	FileName string `json:"file_name,omitempty"`
	Size     int64  `json:"size,omitempty"`
	BindURL  string `json:"bind_url,omitempty"`
	Message  string `json:"message,omitempty"`
}

type wecomUploader struct {
	home     string
	cfg      config.WeComUpload
	client   *http.Client
	maxBytes int64
}

func addWeComUpload(server *builtinTools, home string, cfg *config.WeComUpload) {
	if cfg == nil {
		return
	}
	uploader := &wecomUploader{
		home:     home,
		cfg:      *cfg,
		client:   &http.Client{},
		maxBytes: maxWeComUploadBytes,
	}
	add(server, "wecom_upload_file", "Upload a local file from the current direct-chat Room workspace directly to WeCom and return media_id for subsequent WeCom operations such as disk.files.upload (file_content_media + file_name).", false, false, uploader.upload)
}

func (u *wecomUploader) upload(ctx context.Context, in WeComUploadInput) (WeComUploadOutput, error) {
	headers := roomHeadersFromContext(ctx)
	if headers.RoomKind != "direct" || !validRoomIDPattern.MatchString(headers.Room) || headers.Channel == "" || headers.Scope == "" || headers.Peer == "" {
		return WeComUploadOutput{}, errors.New("仅支持在本人企微私聊会话中上传当前工作区文件")
	}
	file, info, err := openRoomUploadFile(u.home, headers.Room, in.Path, u.maxBytes)
	if err != nil {
		return WeComUploadOutput{}, err
	}
	defer file.Close()

	tokenResp, err := u.fetchAccessToken(ctx, headers)
	if err != nil {
		return WeComUploadOutput{}, err
	}
	if tokenResp.Status == "not_bound" {
		return WeComUploadOutput{Status: "not_bound", BindURL: tokenResp.BindURL, Message: tokenResp.Message}, nil
	}
	if tokenResp.Status != "connected" || tokenResp.AccessToken == "" {
		return WeComUploadOutput{}, errors.New("无法获取当前用户的企微上传凭据")
	}

	uploadURL := strings.TrimSpace(u.cfg.UploadURL)
	if uploadURL == "" {
		uploadURL = defaultWeComUploadURL
	}
	fileName := filepath.Base(filepath.FromSlash(in.Path))
	mediaID, err := u.postMultipart(ctx, uploadURL, tokenResp.AccessToken, file, info.Size(), fileName)
	if err != nil {
		return WeComUploadOutput{}, err
	}
	return WeComUploadOutput{
		Status:   "uploaded",
		MediaID:  mediaID,
		FileName: fileName,
		Size:     info.Size(),
	}, nil
}

func openRoomUploadFile(home, roomID, relPath string, maxBytes int64) (*os.File, os.FileInfo, error) {
	if !fs.ValidPath(relPath) || relPath == "." || strings.ContainsRune(relPath, '\\') || strings.ContainsFunc(relPath, unicode.IsControl) {
		return nil, nil, errors.New("文件路径必须是当前 Room 工作区内的相对路径")
	}
	roomDir := filepath.Join(home, "rooms", roomID)
	root, err := os.OpenRoot(roomDir)
	if err != nil {
		return nil, nil, errors.New("无法打开当前 Room 工作区")
	}
	defer root.Close()

	file, err := root.OpenFile(relPath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, errors.New("无法读取当前 Room 工作区文件")
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxBytes {
		file.Close()
		return nil, nil, fmt.Errorf("文件必须是 %d MiB 以内的非空普通文件", maxBytes>>20)
	}
	roomPath, err := filepath.Abs(roomDir)
	if err != nil {
		file.Close()
		return nil, nil, errors.New("无法解析当前 Room 目录")
	}
	roomPath, err = filepath.EvalSymlinks(roomPath)
	if err != nil {
		file.Close()
		return nil, nil, errors.New("无法解析当前 Room 目录")
	}
	resolvedPath, err := filepath.EvalSymlinks(filepath.Join(roomPath, filepath.FromSlash(relPath)))
	if err != nil {
		file.Close()
		return nil, nil, errors.New("无法解析目标文件路径")
	}
	relative, err := filepath.Rel(roomPath, resolvedPath)
	if err != nil || !filepath.IsLocal(relative) {
		file.Close()
		return nil, nil, errors.New("文件路径超出了当前 Room 工作区")
	}
	resolvedInfo, err := os.Stat(resolvedPath)
	if err != nil || !os.SameFile(info, resolvedInfo) {
		file.Close()
		return nil, nil, errors.New("目标文件在校验期间发生变化")
	}
	return file, info, nil
}

type wecomTokenResponse struct {
	Status      string `json:"status"`
	AccessToken string `json:"accessToken"`
	BindURL     string `json:"bind_url"`
	Message     string `json:"message"`
}

func (u *wecomUploader) serviceToken() (string, error) {
	if path := strings.TrimSpace(u.cfg.TokenFile); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return "", errors.New("无法读取企微上传服务凭据文件")
		}
		token := strings.TrimSpace(string(raw))
		if token == "" {
			return "", errors.New("企微上传服务凭据为空")
		}
		return token, nil
	}
	token := strings.TrimSpace(os.Getenv(strings.TrimSpace(u.cfg.TokenEnv)))
	if token == "" {
		return "", errors.New("企微上传服务凭据环境变量未设置")
	}
	return token, nil
}

func (u *wecomUploader) fetchAccessToken(ctx context.Context, headers roomHeaders) (wecomTokenResponse, error) {
	serviceToken, err := u.serviceToken()
	if err != nil {
		return wecomTokenResponse{}, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, wecomTokenTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, strings.TrimSpace(u.cfg.TokenURL), nil)
	if err != nil {
		return wecomTokenResponse{}, errors.New("企微凭据请求地址无效")
	}
	req.Header.Set("Authorization", "Bearer "+serviceToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Aicat-Room", headers.Room)
	req.Header.Set("X-Aicat-Room-Kind", headers.RoomKind)
	req.Header.Set("X-Aicat-Channel", headers.Channel)
	req.Header.Set("X-Aicat-Scope", headers.Scope)
	req.Header.Set("X-Aicat-Peer", headers.Peer)
	req.Header.Set("X-Aicat-Peer-Profile", headers.PeerProfile)
	if headers.PeerIdentity != "" {
		req.Header.Set("X-Aicat-Peer-Identity", headers.PeerIdentity)
	}

	res, err := u.client.Do(req)
	if err != nil {
		return wecomTokenResponse{}, errors.New("请求企微凭据服务失败")
	}
	defer res.Body.Close()

	body, err := io.ReadAll(io.LimitReader(res.Body, maxWeComResponseBytes+1))
	if err != nil || len(body) > maxWeComResponseBytes {
		return wecomTokenResponse{}, errors.New("企微凭据服务响应无效")
	}
	if res.StatusCode != http.StatusOK {
		return wecomTokenResponse{}, fmt.Errorf("企微凭据服务拒绝请求（HTTP %d）", res.StatusCode)
	}
	var parsed wecomTokenResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return wecomTokenResponse{}, errors.New("企微凭据服务响应格式无效")
	}
	return parsed, nil
}

func (u *wecomUploader) postMultipart(ctx context.Context, uploadURL, accessToken string, file *os.File, size int64, fileName string) (string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, wecomFileUploadTimeout)
	defer cancel()

	pr, pw := io.Pipe()
	writer := multipart.NewWriter(pw)
	go func() {
		part, err := writer.CreateFormFile("media", fileName)
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if _, err = io.Copy(part, io.LimitReader(file, size)); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if err = writer.WriteField("type", "file"); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		_ = pw.CloseWithError(writer.Close())
	}()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, uploadURL, pr)
	if err != nil {
		_ = pr.Close()
		return "", errors.New("企微上传地址无效")
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Accept", "application/json")

	res, err := u.client.Do(req)
	if err != nil {
		return "", errors.New("上传文件到企业微信失败")
	}
	defer res.Body.Close()

	body, err := io.ReadAll(io.LimitReader(res.Body, maxWeComResponseBytes+1))
	if err != nil || len(body) > maxWeComResponseBytes {
		return "", errors.New("企业微信上传响应无效")
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("企业微信上传失败（HTTP %d）", res.StatusCode)
	}
	return parseWeComUploadResponse(body)
}

func parseWeComUploadResponse(raw []byte) (string, error) {
	var outer struct {
		Errcode     int    `json:"errcode"`
		ResultsJSON string `json:"results_json"`
		MediaID     string `json:"media_id"`
	}
	if err := json.Unmarshal(raw, &outer); err != nil {
		return "", errors.New("企业微信上传响应 JSON 无效")
	}
	if outer.Errcode != 0 {
		return "", fmt.Errorf("企业微信上传返回错误码 %d", outer.Errcode)
	}
	if outer.ResultsJSON != "" {
		var inner struct {
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code int `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(outer.ResultsJSON), &inner); err != nil {
			return "", errors.New("企业微信上传内层响应无效")
		}
		if inner.Error != nil && inner.Error.Code != 0 {
			return "", fmt.Errorf("企业微信上传业务错误码 %d", inner.Error.Code)
		}
		resultBytes := inner.Result
		if len(resultBytes) > 0 && resultBytes[0] == '"' {
			var unquoted string
			if err := json.Unmarshal(resultBytes, &unquoted); err != nil {
				return "", errors.New("企业微信上传结果解析失败")
			}
			resultBytes = []byte(unquoted)
		}
		var payload struct {
			Errcode int    `json:"errcode"`
			MediaID string `json:"media_id"`
		}
		if err := json.Unmarshal(resultBytes, &payload); err != nil {
			return "", errors.New("企业微信上传结果缺少 media_id")
		}
		if payload.Errcode != 0 {
			return "", fmt.Errorf("企业微信上传返回错误码 %d", payload.Errcode)
		}
		if payload.MediaID == "" {
			return "", errors.New("企业微信上传未返回 media_id")
		}
		return payload.MediaID, nil
	}
	if outer.MediaID != "" {
		return outer.MediaID, nil
	}
	return "", errors.New("企业微信上传未返回 media_id")
}
