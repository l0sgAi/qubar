package application

import "testing"

func TestPublicPostText(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"# 问题\n\n**混合**中文🌱 [文档](https://example.org/a \"密钥\") ![私有内容](data:image/png;base64,AABB)", "问题 混合中文🌱 文档"},
		{"<img src=\"s3://bucket/raw\">正常内容 <b>标记</b>", "正常内容 标记"},
		{"正文 a+1@example.org 138-1234-5678 微信号：user_123 QQ:54321 结尾", "正文 结尾"},
		{"说明 https://host/path?token=secret www.example.org data:image/png;base64,AABB 结束", "说明 结束"},
		{"接口 Bearer sensitive api_key=private access_key_id=abcdef secret_access_key=xyz 说明", "接口 说明"},
		{"步骤\n\n```go\nfmt.Println(1)\n```", "步骤 fmt.Println(1)"},
		{"![附件](https://host/path)", ""},
	} {
		if got := publicPostText(tc.raw); got != tc.want {
			t.Errorf("%q 清洗后 = %q，期望 %q", tc.raw, got, tc.want)
		}
	}
}
