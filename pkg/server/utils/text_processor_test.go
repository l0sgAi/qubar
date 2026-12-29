package utils

import (
	"strings"
	"testing"
)

func TestMarkdownArticleRendering(t *testing.T) {
	t.Parallel()

	const article = "# 游记\n\n清晨  拍到日出，用 `RAW` 保存。\n\n[**查看相册**](https://example.org/album)"
	const plain = "游记\n\n清晨 拍到日出，用 [代码]RAW[/代码] 保存。\n\n查看相册"
	if got := GenerateSummary(article); got != plain {
		t.Errorf("摘要 = %q，期望 %q", got, plain)
	}
	if got := ExtractPlainText(article); got != plain {
		t.Errorf("纯文本正文 = %q，期望 %q", got, plain)
	}
	const formatted = "# 游记\n\n清晨  拍到日出，用 [代码]RAW[/代码] 保存。\n\n查看相册"
	if got := RenderMarkdownToTextWithFormat(article); got != formatted {
		t.Errorf("格式化正文 = %q，期望 %q", got, formatted)
	}
	const html = `<h1 id="游记">游记</h1>

<p>清晨  拍到日出，用 <code>RAW</code> 保存。</p>

<p><a href="https://example.org/album"><strong>查看相册</strong></a></p>
`
	if got := RenderMarkdownToHTML(article); got != html {
		t.Errorf("HTML 正文 = %q，期望 %q", got, html)
	}
}

func TestGenerateSummaryTruncation(t *testing.T) {
	t.Parallel()

	// 以字符计数，超过摘要上限时回退到最近的句末，正文仍保留全文。
	first := strings.Repeat("山", SummaryMaxLength-3) + "。"
	const last = "远处还有海。"
	article := "**" + first + "**" + last
	if got := GenerateSummary(article); got != first {
		t.Error("摘要应截断到上限内最近的句末")
	}
	if got := ExtractPlainText(article); got != first+last {
		t.Error("纯文本正文应保留最后一句")
	}
}
