package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"strings"
	"time"
)

// GenerateImage returns one PNG using the selected provider's saved credentials.
func (s *Store) GenerateImage(ctx context.Context, model, prompt string) ([]byte, error) {
	e, name, err := s.resolve(model)
	if err != nil {
		return nil, err
	}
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
	resp, err := s.client.Do(req)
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
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || int64(cfg.Width)*int64(cfg.Height) > 32<<20 {
		return nil, errors.New("生图服务返回的 PNG 尺寸或格式无效")
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		return nil, errors.New("生图服务返回的 PNG 不完整")
	}
	return data, nil
}
