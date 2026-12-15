package provider

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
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

	"golang.org/x/net/html"
)

type Model struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind,omitempty"`
	Name    string   `json:"name,omitempty"`
	Context int      `json:"context,omitempty"`
	Efforts []string `json:"efforts,omitempty"`
	Images  *bool    `json:"images,omitempty"`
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
		ID          string `json:"id"`
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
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
		m := Model{ID: id, Name: r.DisplayName, Efforts: levelsOf(r.Levels)}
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
	u.Path, u.RawPath = "", ""
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	client := &http.Client{Transport: direct, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return http.ErrUseLastResponse
		}
		t := *req.URL
		t.RawQuery, t.Fragment = "", ""
		return validateBaseURL(t.String())
	}}
	if data := siteIcon(ctx, client, u); data != "" {
		return data
	}
	if strings.HasPrefix(u.Hostname(), "api.") && ctx.Err() == nil {
		w := *u
		w.Host = strings.TrimPrefix(w.Host, "api.")
		return siteIcon(ctx, client, &w)
	}
	return ""
}

func siteIcon(ctx context.Context, client *http.Client, origin *url.URL) string {
	if data := iconData(ctx, client, origin.ResolveReference(&url.URL{Path: "/favicon.ico"})); data != "" {
		return data
	}
	res, err := iconResponse(ctx, client, origin)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ""
	}
	z := html.NewTokenizer(io.LimitReader(res.Body, 256<<10))
	var candidates []*url.URL
	for len(candidates) < 6 {
		t := z.Next()
		if t == html.ErrorToken {
			break
		}
		if t != html.StartTagToken && t != html.SelfClosingTagToken {
			continue
		}
		token := z.Token()
		if token.Data != "link" {
			continue
		}
		var rel, href string
		for _, a := range token.Attr {
			if a.Key == "rel" {
				rel = strings.ToLower(a.Val)
			} else if a.Key == "href" {
				href = a.Val
			}
		}
		if href != "" && slices.ContainsFunc(strings.Fields(rel), func(v string) bool { return v == "icon" || v == "apple-touch-icon" }) {
			if ref, err := url.Parse(href); err == nil {
				candidates = append(candidates, res.Request.URL.ResolveReference(ref))
			}
		}
	}
	for _, c := range candidates {
		if data := iconData(ctx, client, c); data != "" {
			return data
		}
	}
	return ""
}

func iconResponse(ctx context.Context, client *http.Client, target *url.URL) (*http.Response, error) {
	check := *target
	check.RawQuery, check.Fragment = "", ""
	if err := validateBaseURL(check.String()); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "aicat")
	return client.Do(req)
}

func iconData(ctx context.Context, client *http.Client, target *url.URL) string {
	res, err := iconResponse(ctx, client, target)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ""
	}
	const limit = 256 << 10
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) == 0 || len(data) > limit {
		return ""
	}
	switch mime := http.DetectContentType(data); mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/x-icon", "image/vnd.microsoft.icon":
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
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
