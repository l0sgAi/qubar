package application

import (
	"html"
	"regexp"
	"strings"

	"github.com/gomarkdown/markdown"
	"github.com/gomarkdown/markdown/ast"
	"github.com/gomarkdown/markdown/parser"
)

// 只保留可读文字。链接地址、图片（含替代文字）、HTML 属性不进入结果，也不发起网络请求。
// 对普通文本和代码中直接粘贴的地址、联系方式、凭据再做一次清理，避免截断后留下敏感前缀。
var publicPostPrivateText = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*://|www\.|data:|mailto:|tel:)[^\s<>，。！？]+|` +
	`[\w.%+\-]+@[\w.\-]+\.[a-z]{2,}|(?:\+?86[ -]?)?1[3-9]\d[ -]?\d{4}[ -]?\d{4}|` +
	`(?:微信号?|wechat|qq|手机|电话|邮箱)\s*[:：=]?\s*[a-z0-9@._+\-]+|` +
	`(?:bearer\s+|(?:password|cookie|api[_-]?key|access[_-]?key(?:[_-]?id)?|secret(?:[_-]?access[_-]?key)?|token|signature)\s*["']?\s*[:=]\s*["']?)[^\s，。！？]+`)

func publicPostText(raw string) string {
	var buf strings.Builder
	doc := markdown.Parse([]byte(raw), parser.NewWithExtensions(parser.CommonExtensions))
	ast.WalkFunc(doc, func(node ast.Node, entering bool) ast.WalkStatus {
		if !entering {
			return ast.GoToNext
		}
		switch n := node.(type) {
		case *ast.Image:
			return ast.SkipChildren
		case *ast.Text:
			buf.Write(n.Literal)
		case *ast.Code:
			buf.Write(n.Literal)
		case *ast.CodeBlock:
			buf.WriteByte('\n')
			buf.Write(n.Literal)
			buf.WriteByte('\n')
		case *ast.Heading, *ast.Paragraph, *ast.ListItem, *ast.Hardbreak, *ast.TableCell:
			buf.WriteByte('\n')
		}
		return ast.GoToNext
	})
	plain := publicPostPrivateText.ReplaceAllString(html.UnescapeString(buf.String()), " ")
	return strings.Join(strings.Fields(plain), " ")
}
