package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
)

var (
	errReplyModel       = errors.New("reply model unavailable")
	errToolsUnsupported = errors.New("model does not support tools")
	unsupportedTools    = regexp.MustCompile("(?i)\\b(?:(?:tools?|tool calling|tool use|function calling) (?:is |are )?(?:not supported|unsupported)|(?:does not support|doesn't support|unsupported (?:parameter|field):?) ['`\"]?(?:tools|tool calling|tool use|function calling)\\b)")
)

// 每轮只允许一次模型请求。Anthropic SDK 遇到网络错误、限流和 5xx 默认重试，
// 在受限客户端内取消本轮，阻止隐式重发。错误正文只在本地判别，不交给模型或日志。
type replyTransport struct {
	http.RoundTripper
	cancel context.CancelCauseFunc
}

func (t replyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.RoundTripper.RoundTrip(r)
	if err != nil {
		t.cancel(errReplyModel)
		return nil, errReplyModel
	}
	// 在协议库解析之前限制解压后的响应，避免恶意巨型调用数组耗尽内存。
	const limit = 256 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	_ = resp.Body.Close()
	if err != nil || len(body) > limit || resp.StatusCode/100 != 2 {
		cause := errReplyModel
		if err == nil && len(body) <= limit && (resp.StatusCode == 400 || resp.StatusCode == 422) && rejectsTools(body) {
			cause = errToolsUnsupported
		}
		t.cancel(cause)
		return nil, cause
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.Header.Set("X-Should-Retry", "false")
	return resp, nil
}

func rejectsTools(body []byte) bool {
	var envelope struct {
		Error struct{ Code, Param, Message string }
	}
	if json.Unmarshal(body, &envelope) != nil {
		return false
	}
	e := envelope.Error
	return e.Code == "tools_not_supported" || e.Code == "unsupported_tools" ||
		(e.Param == "tools" && e.Code == "unsupported_parameter") || unsupportedTools.MatchString(e.Message)
}
