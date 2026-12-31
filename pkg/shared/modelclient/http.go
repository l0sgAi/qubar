// Package modelclient 提供不携带工具、历史或用户标识的单轮结构化请求。
package modelclient

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"interestBar/pkg/shared/modelconfig"
	"interestBar/pkg/util/netguard"
)

func New(timeout time.Duration) *http.Client {
	client := netguard.NewHTTPClient(timeout, false)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

func Call(ctx context.Context, client *http.Client, cfg modelconfig.Config, key, instruction, input string) (string, error) {
	if _, err := netguard.CheckURL(cfg.BaseURL, false); err != nil {
		return "", modelconfig.ErrConnection
	}
	messages := []map[string]string{{"role": "user", "content": input}}
	payload := map[string]any{"model": cfg.Model, "max_tokens": 512}
	path := "/chat/completions"
	switch cfg.Protocol {
	case "openai":
		payload["response_format"] = map[string]string{"type": "json_object"}
		payload["messages"] = append([]map[string]string{{"role": "system", "content": instruction}}, messages...)
	case "anthropic":
		path = "/messages"
		payload["system"] = instruction
		payload["messages"] = messages
	default:
		return "", modelconfig.ErrProtocol
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", modelconfig.ErrProtocol
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.BaseURL+path, bytes.NewReader(data))
	if err != nil {
		return "", modelconfig.ErrConnection
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.Protocol == "openai" {
		req.Header.Set("Authorization", "Bearer "+key)
	} else {
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", modelconfig.ErrConnection
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case 401, 403:
		return "", modelconfig.ErrAuth
	case 400, 404, 422:
		return "", modelconfig.ErrProtocol
	}
	if resp.StatusCode/100 != 2 {
		return "", modelconfig.ErrConnection
	}
	const limit = 64 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if len(body) > limit {
		return "", modelconfig.ErrProtocol
	}
	if err != nil {
		return "", modelconfig.ErrConnection
	}
	var envelope struct {
		Choices []struct{ Message struct{ Content string } }
		Content []struct{ Type, Text string }
	}
	if json.Unmarshal(body, &envelope) != nil {
		return "", modelconfig.ErrProtocol
	}
	if cfg.Protocol == "openai" && len(envelope.Choices) == 1 {
		return envelope.Choices[0].Message.Content, nil
	}
	if cfg.Protocol == "anthropic" {
		for _, block := range envelope.Content {
			if block.Type == "text" {
				return block.Text, nil
			}
		}
	}
	return "", modelconfig.ErrProtocol
}
