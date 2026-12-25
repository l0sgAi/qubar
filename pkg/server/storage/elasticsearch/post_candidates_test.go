package elasticsearch

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	sharedomain "interestBar/pkg/shared/domain"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/google/uuid"
)

func TestPostCandidateIndex(t *testing.T) {
	t.Parallel()
	id, circle, hidden := sharedomain.NewID(), sharedomain.NewID(), sharedomain.NewID()
	for _, tc := range []struct {
		name, response string
		ok             bool
	}{
		{"ranked", fmt.Sprintf(`{"hits":{"hits":[{"_source":{"id":"wrong"}},{"_source":{"id":"%s"}}]}}`, id), true},
		{"partial", `{"_shards":{"failed":1},"hits":{"hits":[]}}`, false},
		{"timeout", `{"timed_out":true,"hits":{"hits":[]}}`, false},
		{"missing", `{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				if r.URL.Path != "/posts/_search" || r.URL.Query().Get("track_total_hits") != "false" {
					t.Errorf("请求路径或统计参数不符：%v", r.URL)
				}
				for _, part := range []string{`"_source":["id"]`, `"title^3"`, `"summary^1"`, `"size":7`, `"status":1`, `"deleted":0`, `"must_not"`, circle.String(), hidden.String(), `"_score"`} {
					if !strings.Contains(string(body), part) {
						t.Errorf("缺少 %s：%s", part, body)
					}
				}
				w.Header().Set("X-Elastic-Product", "Elasticsearch")
				_, _ = io.WriteString(w, tc.response)
			}))
			defer server.Close()
			client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{server.URL}})
			if err != nil {
				t.Fatal(err)
			}
			index := PostCandidateIndex{Client: client, Index: "posts"}
			got, err := index.SearchPostIDs(t.Context(), "夜景", circle, []uuid.UUID{hidden}, 7)
			if tc.ok && (err != nil || !slices.Equal(got, []uuid.UUID{id})) || !tc.ok && (err == nil || len(got) > 0) {
				t.Fatalf("候选错误：%v %v", got, err)
			}
		})
	}
}

func TestUserPostSearchKeepsPaginationAndSource(t *testing.T) {
	t.Parallel()
	for _, q := range []string{"", "夜景"} {
		query := postSearchQuery(q, uuid.Nil, nil, 20, []interface{}{123})
		body, err := json.Marshal(query)
		if err != nil || query["_source"] != nil || !strings.Contains(string(body), `"search_after":[123]`) || strings.Contains(string(body), `"_score"`) != (q != "") {
			t.Fatalf("用户检索语义变化：%s %v", body, err)
		}
	}
}
