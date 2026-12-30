package elasticsearch

import (
	"context"
	"strings"

	"github.com/google/uuid"
)

type PostTerms struct {
	Core, Phrases, Expanded []string
}

// SearchExpandedPostIDs 在同一次帖子召回中并入改写，仍由原始查询控制圈子、发布状态与窗口。
func (s CandidateIndex) SearchExpandedPostIDs(ctx context.Context, keyword string, circleID uuid.UUID, size int, terms PostTerms) ([]uuid.UUID, error) {
	return s.searchIDs(ctx, postQuery(keyword, circleID, nil, size, nil, &terms))
}

// 原词整体短语优先，保留型号与语序。核心词要求共同命中，扩展只作低权重短语。
// 所有字符串作为值传递，不解释为查询语法，也不为扩展词做通配扫描。
func (terms PostTerms) clauses(keyword string) []map[string]any {
	var clauses []map[string]any
	add := func(value, kind string, boost float64) {
		clause := map[string]any{"query": value, "fields": []string{"title^3", "summary"}, "type": kind, "boost": boost}
		if kind == "cross_fields" {
			clause["operator"] = "and"
		}
		clauses = append(clauses, map[string]any{"multi_match": clause})
	}
	add(keyword, "phrase", 3)
	if len(terms.Core) > 0 {
		add(strings.Join(terms.Core, " "), "cross_fields", 0.8)
	}
	for _, term := range terms.Phrases {
		add(term, "phrase", 0.7)
	}
	for _, term := range terms.Expanded {
		add(term, "phrase", 0.35)
	}
	return clauses
}
