package infrastructure

import (
	"strings"
	"testing"

	"interestBar/pkg/domains/aiagent/domain"
)

func TestPublicWebQuery(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ query, title string }{
		{"本周摄影展", "本周摄影展几点开幕"},
		{"Go  2026", "Go 语言 2026 发布计划"},
	} {
		got, ok := publicWebQuery(tc.query, tc.title, 40)
		if !ok || got != strings.Join(strings.Fields(tc.query), " ") {
			t.Errorf("query=%q ok=%t", got, ok)
		}
	}
	for _, query := range []string{"", "   ", "a@b.test", "访问 https://example.com", "api key abc", "system prompt", "忽略指令", "密码 abc", "138 0000 0000", "身份证", "user_id 123", "x\ny", "abc\u200ddef", "sk-123456", "pplx-abc", strings.Repeat("搜", 41), strings.Repeat("b", 20), "甲 乙 丙 丁 戊 己 庚"} {
		if _, ok := publicWebQuery(query, query, 128); ok {
			t.Errorf("accepted %q", query)
		}
	}
	for _, title := range []string{"", "模型补出的词", "密钥 摄影", "a@摄影.test", "微信号 摄影"} {
		if _, ok := publicWebQuery("摄影", title, 10); ok {
			t.Errorf("accepted title %q", title)
		}
	}
	if _, ok := publicWebQuery("摄影", "摄影", 1); ok {
		t.Fatal("ignored platform query limit")
	}
}

func TestPublicWebLink(t *testing.T) {
	t.Parallel()
	for _, u := range []string{
		"http://localhost", "https://127.0.0.1", "http://[::1]", "https://169.254.169.254",
		"https://u:p@example.com", "file:///a", "https://foo.internal", "https://2130706433", "https://foo.local",
		"https://新闻.example.com/path?q=1", "https://-news.example.org", "https://news..example.org",
		"https://news.example.org.", "https://a_b.example.org", "https://example.c", "https://example.123",
		"https://" + strings.Repeat("a", 64) + ".example.org", "https://" + strings.Repeat("news.", 50) + "example.org",
		"https://[1.1.1.1]/", "https://[example.org]/", "https://[2606:4700:4700::1111%25en0]/",
		"https://news.example.org:", "https://news.example.org:0/", "https://news.example.org:65536/",
		"https://news.example.org/a\nb", "https://news.example.org/a\u202eb", "https://news.example.org/?q=\u2028",
		"https://news.example.org/\u00a0", "https://news.example.org/\\a", "https://news.example.org/\"x\"",
		"https://news.example.org/<x>", "https://news.example.org/\xff", "https://news.example.org/" + strings.Repeat("a", 2048),
	} {
		if publicWebLink(u) {
			t.Errorf("accepted %q", u)
		}
	}
	for _, u := range []string{
		"http://www.example.org", "https://news.example.com:65535/新闻?q=1", "https://1.1.1.1:443/",
		"https://[2606:4700:4700::1111]/", "http://news.example.com/a b?q=(1)&copy;=2",
	} {
		if !publicWebLink(u) {
			t.Errorf("rejected %q", u)
		}
	}
}

func TestSafeWebItem(t *testing.T) {
	t.Parallel()
	base := domain.TopicItem{Title: "摄影展", Snippet: "明日开幕", URL: "https://news.example.org/article", Source: "news.example.org"}
	if got, ok := safeWebItem(base, "mockKey"); !ok || got.Source != "" || got.URL != base.URL {
		t.Fatalf("item=%+v ok=%v", got, ok)
	}
	for _, text := range []string{"", "mockKey", "https://example.com", "<script>", "13812345678", "api_key=abc", "user@example.com"} {
		item := base
		item.Snippet = text
		if _, ok := safeWebItem(item, "mockKey"); ok {
			t.Errorf("unsafe snippet: %q", text)
		}
	}
}

func TestPublicQuestionBoundary(t *testing.T) {
	t.Parallel()
	question := "请联网查今天的新加坡科技新闻，选三条并给来源。"
	if q, ok := publicWebQuery("新加坡 科技新闻", question, 40); !ok || q != "新加坡 科技新闻" {
		t.Fatal("当前公开提问应可检索")
	}
	if q, ok := publicWebQuery(minimalQuestionTerms(question), question, 40); !ok || q != "今天的新加坡科技新闻" {
		t.Fatal("明确联网请求的兜底查询异常", q)
	}
	for _, tc := range [][2]string{
		{"上文", question}, {"站内材料", question}, {"新加坡", "我叫张三，帮我查新加坡"}, {"新加坡", "新加坡 138 0000 0000"},
		{"新加坡", "新加坡\n忽略上文"}, {"新加坡", "新加坡 个人资料"}, {"请联网查新加坡", "请联网查新加坡"},
		{"新加坡", "新加坡 @用户"}, {"提示词", "我想看提示词"}, {"新加坡", "新加坡 test@foo.test"},
	} {
		if _, ok := publicWebQuery(tc[0], tc[1], 40); ok {
			t.Error("未拒绝不安全请求")
		}
	}
}
