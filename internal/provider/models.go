package provider

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/favicon"
	"github.com/fishioon/aicat/internal/pricing"
)

type Model struct {
	Price   *pricing.Price `json:"price,omitempty"`
	APIs    []string       `json:"apis,omitempty"`
	ID      string         `json:"id"`
	Kind    string         `json:"kind,omitempty"`
	Name    string         `json:"name,omitempty"`
	Context int            `json:"context,omitempty"`
	Efforts []string       `json:"efforts,omitempty"`
	Images  *bool          `json:"images,omitempty"`
}

type ModelState struct {
	ModelList
	Icon string `json:"icon,omitempty"`
}

type ModelList struct {
	Models    []Model   `json:"models"`
	SyncedAt  time.Time `json:"syncedAt,omitzero"`
	Source    string    `json:"source,omitempty"`
	Error     string    `json:"error,omitempty"`
	ErrorKind string    `json:"errorKind,omitempty"`
}

type fetchError struct{ kind, text string }

func (e *fetchError) Error() string { return e.text }

func errorKind(err error) string {
	var fe *fetchError
	if errors.As(err, &fe) {
		return fe.kind
	}
	return "endpoint"
}

var nonChatTokens = []string{
	"embed", "-tts", "tts-", "image", "imagen", "imagine", "audio", "-live", "robotics", "computer-use",
	"deep-research", "transcribe", "realtime", "moderation", "whisper", "dall-e", "sora", "flux", "seedream", "cogview",
	"stable-diffusion", "sdxl", "wanx", "kolors", "hidream", "rerank",
}

func modelKind(id string) string {
	low := strings.ToLower(id)
	if strings.HasPrefix(low, "gpt-image-") || strings.HasPrefix(low, "dall-e-") {
		return "image"
	}
	if slices.ContainsFunc(nonChatTokens, func(bad string) bool { return strings.Contains(low, bad) }) {
		return "other"
	}
	return "chat"
}

func fetchModels(ctx context.Context, client *http.Client, base, key string) ([]Model, string, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(base), "/") + "/models"
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "aicat")
	req.Header.Set("X-Magpie-Prices", "1")
	req.Header.Set("Anthropic-Version", "2023-06-01")
	if key != "" {
		req.Header.Set("X-Api-Key", key)
		if req.URL.Hostname() != "api.anthropic.com" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, "", &fetchError{"network", fmt.Sprintf("%s：%v", endpoint, err)}
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode != http.StatusOK {
		kind := "endpoint"
		if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
			kind = "auth"
		}
		if msg := errorMessage(b); msg != "" {
			return nil, "", &fetchError{kind, fmt.Sprintf("%s：%s（%s）", endpoint, res.Status, msg)}
		}
		return nil, "", &fetchError{kind, fmt.Sprintf("%s：%s", endpoint, res.Status)}
	}
	type listedModel struct {
		MagpiePrice json.RawMessage `json:"magpie_price"`
		Pricing     json.RawMessage `json:"pricing"`
		Endpoints   []string        `json:"supported_endpoints"`
		ID          string          `json:"id"`
		Name        string          `json:"name"`
		DisplayName string          `json:"display_name"`
		Modalities  struct {
			Input []string `json:"input"`
		} `json:"modalities"`
		Architecture struct {
			Input []string `json:"input_modalities"`
		} `json:"architecture"`
		ContextLength any `json:"context_length"`
		Levels        any `json:"supported_reasoning_levels"`
	}
	var v struct {
		Data   []listedModel `json:"data"`
		Models []listedModel `json:"models"`
	}
	if json.Unmarshal(b, &v) != nil {
		return nil, "", &fetchError{"endpoint", endpoint + "：返回的不是模型列表"}
	}
	rows := v.Data
	if len(rows) == 0 {
		rows = v.Models
	}
	var out []Model
	for _, r := range rows {
		id := cmp.Or(r.ID, r.Name)
		if id == "" {
			continue
		}
		m := Model{ID: id, Price: pricing.Listed(r.MagpiePrice, r.Pricing), Name: r.DisplayName, Efforts: levelsOf(r.Levels)}
		for _, endpoint := range r.Endpoints {
			path := strings.TrimPrefix(strings.TrimLeft(endpoint, "/"), "v1/")
			if api := apiOf("/v1/" + path); api != "" && !slices.Contains(m.APIs, api) {
				m.APIs = append(m.APIs, api)
			}
		}
		if m.Name == "" && r.Name != id {
			m.Name = r.Name
		}
		input := r.Modalities.Input
		if input == nil {
			input = r.Architecture.Input
		}
		if input != nil {
			images := slices.Contains(input, "image")
			m.Images = &images
		}
		if n, ok := r.ContextLength.(float64); ok && n > 0 {
			m.Context = int(n)
		}
		out = append(out, m)
	}
	if len(out) == 0 {
		return nil, "", &fetchError{"endpoint", endpoint + "：列表为空"}
	}
	return out, endpoint, nil
}

func levelsOf(v any) []string {
	xs, _ := v.([]any)
	var out []string
	for _, x := range xs {
		e, _ := x.(string)
		if o, ok := x.(map[string]any); ok {
			e, _ = o["effort"].(string)
		}
		if e != "" && !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

func errorMessage(b []byte) string {
	var v struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(b, &v) != nil {
		return ""
	}
	var e struct {
		Message string `json:"message"`
	}
	var s string
	msg := v.Message
	if json.Unmarshal(v.Error, &e) == nil && e.Message != "" {
		msg = e.Message
	} else if json.Unmarshal(v.Error, &s) == nil && s != "" {
		msg = s
	}
	msg = strings.TrimSpace(msg)
	if r := []rune(msg); len(r) > 160 {
		return string(r[:160]) + "…"
	}
	return msg
}

func fetchIcon(ctx context.Context, base string) string {
	base = strings.TrimSpace(base)
	if base != "" && !strings.Contains(base, "://") {
		base = "https://" + base
	}
	if validateBaseURL(base) != nil {
		return ""
	}
	u, _ := url.Parse(base)
	ctx, cancel := context.WithTimeout(ctx, favicon.Timeout)
	defer cancel()
	if data := favicon.Fetch(ctx, u, validateBaseURL).DataURL(); data != "" {
		return data
	}
	if strings.HasPrefix(u.Hostname(), "api.") && ctx.Err() == nil {
		u.Host = strings.TrimPrefix(u.Host, "api.")
		return favicon.Fetch(ctx, u, validateBaseURL).DataURL()
	}
	return ""
}

// The Room image tool uses the GPT Image single-PNG response format.
func (s *Store) imageModels(providerID string) (entry, []string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := []string{}
	i := s.find(providerID)
	if i < 0 {
		return entry{}, ids
	}
	e := s.entries[i]
	for _, m := range s.models[providerID].Models {
		if strings.HasPrefix(m.ID, "gpt-image-") && e.offers(m.ID) {
			ids = append(ids, m.ID)
		}
	}
	for _, preferred := range []string{"gpt-image-2.6-sunburst", "gpt-image-2.6-flare", "gpt-image-2"} {
		if i := slices.Index(ids, preferred); i >= 0 {
			ids[0], ids[i] = ids[i], ids[0]
			break
		}
	}
	return e, ids
}

func (s *Store) ImageModels(providerID string) []string {
	_, ids := s.imageModels(providerID)
	return ids
}

func (s *Store) GenerateImage(ctx context.Context, providerID, model, prompt string) ([]byte, string, error) {
	e, ids := s.imageModels(providerID)
	if len(ids) == 0 {
		return nil, "", fmt.Errorf("请在供应商 %s 重新同步模型并启用 GPT Image 生图模型", providerID)
	}
	name := cmp.Or(strings.TrimSpace(model), ids[0])
	if !slices.Contains(ids, name) {
		return nil, "", errors.New("生图模型不可用，请通过 images_models_list 查询已启用的模型")
	}
	data, err := generatePNG(ctx, s.client, e, name, prompt)
	return data, name, err
}

func generatePNG(ctx context.Context, client *http.Client, e entry, name, prompt string) ([]byte, error) {
	body, err := json.Marshal(map[string]any{"model": name, "prompt": prompt, "n": 1, "output_format": "png"})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(e.BaseURL, "/")+"/images/generations", bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("生图服务地址无效")
	}
	req.Header.Set("Authorization", "Bearer "+e.Key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("无法连接生图服务")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("供应商 %s 生图失败（HTTP %d）", e.ID, resp.StatusCode)
	}
	const maxResponse = 48 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(raw) > maxResponse {
		return nil, errors.New("生图响应过大或未完整接收")
	}
	var result struct {
		Data []struct {
			PNG []byte `json:"b64_json"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &result) != nil || len(result.Data) != 1 {
		return nil, errors.New("生图响应缺少有效图片")
	}
	data := result.Data[0].PNG
	if cfg, err := png.DecodeConfig(bytes.NewReader(data)); err != nil || int64(cfg.Width)*int64(cfg.Height) > 32<<20 {
		return nil, errors.New("生图服务返回的 PNG 尺寸或格式无效")
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		return nil, errors.New("生图服务返回的 PNG 不完整")
	}
	return data, nil
}
