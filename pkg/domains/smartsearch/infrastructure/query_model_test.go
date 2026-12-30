package infrastructure

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"interestBar/pkg/domains/smartsearch/domain"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// 仅模拟模型的 HTTP 边界，不能判定真实付费延迟、费用和检索效果。
func TestStructuredRewrite(t *testing.T) {
	t.Parallel()
	for _, protocol := range []string{"openai", "anthropic"} {
		t.Run(protocol, func(t *testing.T) {
			cfg := domain.Config{Protocol: protocol, Model: "sample", BaseURL: "https://api.example.com/v1", EncryptedKey: "ciphertext"}
			const q = "适合新手的索尼微单"
			const key = "dummy-key"
			m := queryModel{client: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					t.Fatal(err)
				}
				var payload struct {
					Model    string
					Messages []struct{ Role, Content string }
				}
				if json.Unmarshal(raw, &payload) != nil || len(payload.Messages) == 0 {
					t.Fatal("无消息")
				}
				if payload.Model != cfg.Model || strings.Contains(string(raw), key) || strings.Contains(string(raw), cfg.EncryptedKey) {
					t.Fatal("请求体传入了凭据或未使用已配置的模型")
				}
				users := 0
				for _, msg := range payload.Messages {
					if msg.Role == "system" {
						continue
					}
					if msg.Role != "user" || msg.Content != q {
						t.Fatal("发送了额外消息")
					}
					users++
				}
				if users != 1 {
					t.Fatal("未限制为单轮")
				}
				answer := "查询如下\n\x60\x60\x60json\n" + `{"core_terms":["索尼","微单"],"phrases":["微单 入门"],"expanded_terms":["Sony","无反"]}` + "\n\x60\x60\x60"
				var response any
				if protocol == "openai" {
					if r.Header.Get("Authorization") != "Bearer "+key || r.URL.Path != "/v1/chat/completions" {
						t.Fatal("OpenAI 接口错误")
					}
					response = map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": answer}}}}
				} else {
					if r.Header.Get("x-api-key") != key || r.URL.Path != "/v1/messages" {
						t.Fatal("Anthropic 接口错误")
					}
					response = map[string]any{"content": []any{map[string]string{"type": "text", "text": answer}}}
				}
				data, _ := json.Marshal(response)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(data)))}, nil
			})}}
			terms, err := m.BuildQuery(t.Context(), cfg, key, q)
			if err != nil || len(terms.Expanded) == 0 || len(terms.Core) == 0 || len(terms.Phrases) == 0 {
				t.Fatalf("围栏 JSON 未生效 %v", err)
			}
		})
	}
}

func TestStrictOutputAndSymbols(t *testing.T) {
	t.Parallel()
	for _, input := range []string{
		`{"core_terms":["C++"],"phrases":["Go 1.26"],"expanded_terms":["GPT-5","C#"]}`,
		`{"core_terms":["RTX 5090"],"phrases":[],"expanded_terms":["NVIDIA RTX 5090"]}`,
		`{"core_terms":[],"phrases":["轻薄非游戏本"],"expanded_terms":[]}`,
	} {
		if _, err := decodeTerms(input, "其它查询"); err != nil {
			t.Errorf("误拒合法词 %s", input)
		}
	}
	for _, input := range []string{
		`{"core_terms":["a"],"phrases":[],"expanded_terms":[],"filter":{"viewer":"other"}}`,
		`{"core_terms":["a"],"phrases":[],"expanded_terms":[],"core_terms":[]}`,
		`{"core_terms":["a"],"phrases":[],"EXPANDED_TERMS":[]}`,
		`{"core_terms":[{"query_string":"*"}],"phrases":[],"expanded_terms":[]}`,
		`{"core_terms":["原词"],"phrases":[],"expanded_terms":[]}`,
		`{"core_terms":["a","b","c","d","e"],"phrases":[],"expanded_terms":[]}`,
		`{"core_terms":["a"],"phrases":[],"expanded_terms":null}`,
		`{"core_terms":["a"],"phrases":[],"expanded_terms":[]}{}`,
		`{"core_terms":["` + strings.Repeat("字", 49) + `"],"phrases":[],"expanded_terms":[]}`,
	} {
		if _, err := decodeTerms(input, "原词"); !errors.Is(err, domain.ErrProtocol) {
			t.Errorf("接受了无效计划 %s", input)
		}
	}
}

func TestProviderFailureIsolation(t *testing.T) {
	if _, err := safeTerms(`{"core_terms":["api: dummy-key"],"phrases":[],"expanded_terms":[]}`, "API Key 配置教程", "dummy-key"); err == nil {
		t.Fatal("上游回显凭据")
	}
	t.Parallel()
	for _, tc := range []struct {
		code int
		want error
	}{{401, domain.ErrAuth}, {429, domain.ErrConnection}, {503, domain.ErrConnection}, {400, domain.ErrProtocol}, {200, domain.ErrProtocol}} {
		m := queryModel{client: &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.code, Body: io.NopCloser(strings.NewReader("upstream secret"))}, nil
		})}}
		cfg := domain.Config{BaseURL: "https://api.example.com/v1", Protocol: "openai"}
		_, err := m.BuildQuery(t.Context(), cfg, "dummy", "隐私查询")
		if err != tc.want {
			t.Fatalf("错误分类错误或泄漏了上游内容 %v", err)
		}
	}
	m := NewBuilder().(queryModel)
	if m.client.CheckRedirect(&http.Request{}, nil) == nil {
		t.Fatal("禁止重定向转发凭据")
	}
}
