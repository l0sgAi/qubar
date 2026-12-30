package infrastructure

import (
	"strings"
	"testing"

	"interestBar/pkg/domains/aiagent/domain"
)

func TestPublicWebQuery(t *testing.T) {
	t.Parallel()
	for _, query := range []string{"", "   ", "a@b.test", "访问 https://example.com", "api key = abc", "密码：abc", "138 0000 0000", "x\ny", "sk-123456", "pplx-abcdefg", "Bearer fixture123", strings.Repeat("搜", 129)} {
		if _, ok := publicWebQuery(query, 128); ok {
			t.Errorf("未拒绝越界查询 %q", query)
		}
	}
	if _, ok := publicWebQuery("摄影", 1); ok {
		t.Fatal("未遵守平台查询长度")
	}
	for _, q := range []string{"近期重大新闻", "Go 1.26", "C++ 内存模型", "C# 教程", "GPT-5", "API Key 配置教程", "如何找回邮箱", "小米 15 12800 毫安", "RTX 5090", "如何防范密码泄露", "微信昨晚崩了吗", "如何关闭私信通知", "私密圈功能怎么用", "系统提示词工程", "OpenAI 2026 report on new compiler optimizations in the US", "2026年12月 重大新闻", "検索 エンジン"} {
		if got, ok := publicWebQuery(q, 128); !ok || got != q {
			t.Errorf("公开主题被改动或拒绝 %q", q)
		}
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
	for _, topic := range []string{"微信昨晚崩了吗", "如何关闭私信通知", "如何防范密码泄露", "Go 1.26 新特性", "小米 15 12800 毫安"} {
		item := domain.TopicItem{Title: topic, Snippet: topic, URL: "https://news.example.org/article"}
		if _, ok := safeWebItem(item, "mockKey"); !ok {
			t.Errorf("公开材料被误判：%q", topic)
		}
	}
}
