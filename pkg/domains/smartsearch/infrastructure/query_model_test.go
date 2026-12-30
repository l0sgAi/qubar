package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"interestBar/pkg/domains/smartsearch/domain"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func modelEnvelope(protocol, answer string) string {
	content, _ := json.Marshal(answer)
	if protocol == "openai" {
		return `{"choices":[{"message":{"role":"assistant","content":` + string(content) + `}}]}`
	}
	return `{"content":[{"type":"text","text":` + string(content) + `}]}`
}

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
				if protocol == "openai" {
					if r.Header.Get("Authorization") != "Bearer "+key || r.URL.Path != "/v1/chat/completions" {
						t.Fatal("OpenAI 接口错误")
					}
				} else {
					if r.Header.Get("x-api-key") != key || r.URL.Path != "/v1/messages" {
						t.Fatal("Anthropic 接口错误")
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(modelEnvelope(protocol, answer)))}, nil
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
		`{"core_terms":["原词"," 原词 "],"phrases":["原词"],"expanded_terms":["原词"]}`,
		`{"core_terms":[],"phrases":[],"expanded_terms":[]}`,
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

// 模拟供应商在返回 200 后发送的响应体，走完整的请求与响应处理，不调用真实模型。
func buildFromBody(t *testing.T, protocol, keyword, key string, body io.Reader) (domain.Terms, error) {
	t.Helper()
	m := queryModel{client: &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(body)}, nil
	})}}
	cfg := domain.Config{Protocol: protocol, BaseURL: "https://api.example.com/v1", Model: "sample"}
	return m.BuildQuery(t.Context(), cfg, key, keyword)
}

func TestCoreTermsKeepJointConstraints(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"core_terms":["RTX 5090","显卡","rtx 5090"],"phrases":["显卡","GeForce 5090"],"expanded_terms":["geforce 5090","RTX 5090"]}`,
		`{"expanded_terms":["geforce 5090","RTX 5090"],"phrases":["显卡","GeForce 5090"],"core_terms":["RTX 5090","显卡","rtx 5090"]}`,
	} {
		body := strings.NewReader(modelEnvelope("openai", raw))
		terms, err := buildFromBody(t, "openai", "RTX 5090", "dummy", body)
		if err != nil || !slices.Equal(terms.Core, []string{"RTX 5090", "显卡"}) || !slices.Equal(terms.Phrases, []string{"GeForce 5090"}) || len(terms.Expanded) != 0 {
			t.Errorf("型号和品类应共同命中，别名应保留且不重复：%+v %v", terms, err)
		}
	}
	for _, keyword := range []string{"Go 1.26", "C++", "不要游戏本的轻薄电脑"} {
		raw, _ := json.Marshal(domain.Terms{Core: []string{keyword, "评测"}, Phrases: []string{}, Expanded: []string{}})
		terms, err := decodeTerms(string(raw), keyword)
		if err != nil || !slices.Equal(terms.Core, []string{keyword, "评测"}) {
			t.Errorf("丢失联合条件 %q：%+v %v", keyword, terms, err)
		}
	}
	if _, err := decodeTerms(`{"core_terms":[" Go 1.26 ","go 1.26"],"phrases":["GO 1.26"],"expanded_terms":[]}`, "Go 1.26"); err != domain.ErrProtocol {
		t.Fatal("原词只有大小写和空格差异，不应视为有效改写")
	}
}

func TestQueryModelCredentialEcho(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"e", "dummy07", "dummy008", strings.Repeat("x", 48), strings.Repeat("x", 4096)} {
		for _, field := range []string{"core_terms", "phrases", "expanded_terms"} {
			values := map[string][]string{"core_terms": {"Go 1.26"}, "phrases": {"Go 1.26 教程"}, "expanded_terms": {"Golang 1.26"}}
			echo := "前缀-" + key + "-后缀"
			if len(key) >= 48 {
				echo = key
			}
			values[field] = append(values[field], echo)
			raw, _ := json.Marshal(values)
			body := strings.NewReader(modelEnvelope("anthropic", string(raw)))
			terms, err := buildFromBody(t, "anthropic", "Go 1.26 新特性", key, body)
			if err != domain.ErrProtocol || len(terms.Core)+len(terms.Phrases)+len(terms.Expanded) != 0 {
				t.Errorf("未隔离 %s 中的凭据，长度 %d", field, len(key))
			}
		}
		// 短密钥可能碰巧出现在协议的字段名中，不能因此拦截正常的技术词。
		body := strings.NewReader(modelEnvelope("anthropic", `{"core_terms":["Go 1.26","C++"],"phrases":[],"expanded_terms":["Golang 1.26"]}`))
		terms, err := buildFromBody(t, "anthropic", "如何在 Go 1.26 调用 C++", key, body)
		if err != nil || !slices.Equal(terms.Core, []string{"Go 1.26", "C++"}) || !slices.Contains(terms.Expanded, "Golang 1.26") {
			t.Errorf("无凭据的正常术语被拦截，凭据长度 %d", len(key))
		}
	}
}

func TestQueryModelBodyFailure(t *testing.T) {
	t.Parallel()
	const prefix = `{"choices":[{"message":`
	valid := modelEnvelope("openai", `{"core_terms":["微单"],"phrases":[],"expanded_terms":[]}`)
	atLimit := strings.Repeat(" ", (64<<10)-len(valid)) + valid
	for _, tc := range []struct {
		name string
		body io.Reader
		want error
	}{
		{"timeout", io.MultiReader(strings.NewReader(prefix), iotest.ErrReader(context.DeadlineExceeded)), domain.ErrConnection},
		{"disconnect", io.MultiReader(strings.NewReader(prefix), iotest.ErrReader(io.ErrUnexpectedEOF)), domain.ErrConnection},
		{"malformed", strings.NewReader(prefix), domain.ErrProtocol},
		{"too_large", strings.NewReader(atLimit + " "), domain.ErrProtocol},
		{"at_limit", strings.NewReader(atLimit), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := buildFromBody(t, "openai", "适合新手的索尼微单", "dummy", tc.body)
			if err != tc.want {
				t.Errorf("响应体读取错误分类 %v，预期 %v", err, tc.want)
			}
		})
	}
}
