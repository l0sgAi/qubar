package elasticsearch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/google/uuid"
)

// CandidateIndex 使用服务端指定的索引。显式传客户端和索引，便于并行测试隔离。
type CandidateIndex struct {
	Client *elasticsearch.Client
	Index  string
}

// PostCandidateIndex 保留回复工具的帖子索引契约。
type PostCandidateIndex = CandidateIndex

// SearchPostIDs 只取 ID，禁止将可能滞后的标题、摘要或正文当作可发布材料。
func (s CandidateIndex) SearchPostIDs(ctx context.Context, keyword string, circleID uuid.UUID, hidden []uuid.UUID, size int) ([]uuid.UUID, error) {
	return s.searchIDs(ctx, postSearchQuery(keyword, circleID, hidden, size, nil))
}

func (s CandidateIndex) SearchCircleIDs(ctx context.Context, keyword string, size int) ([]uuid.UUID, error) {
	return s.searchIDs(ctx, circleSearchQuery(keyword, size, nil))
}

func (s CandidateIndex) SearchUserIDs(ctx context.Context, keyword string, size int) ([]uuid.UUID, error) {
	// 综合用户卡只检索公开用户名，不通过邮箱反推身份。
	return s.searchIDs(ctx, map[string]any{
		"query": map[string]any{"bool": map[string]any{
			"filter": append(userBaseFilterConditions(), agentCircleScopeCondition(uuid.Nil)),
			"should": fuzzyShouldClauses(keyword, "username"), "minimum_should_match": 1,
		}},
		"size": size, "sort": []any{"_score", map[string]any{"id": "desc"}},
	})
}

func (s CandidateIndex) searchIDs(ctx context.Context, query map[string]any) ([]uuid.UUID, error) {
	if s.Client == nil || s.Index == "" {
		return nil, errors.New("索引未配置")
	}
	query["_source"] = []string{"id"}
	body, err := json.Marshal(query)
	if err != nil {
		return nil, err
	}
	search := s.Client.Search
	res, err := search(search.WithContext(ctx), search.WithIndex(s.Index), search.WithBody(bytes.NewReader(body)), search.WithTrackTotalHits(false))
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.IsError() {
		return nil, responseError("候选检索失败", res)
	}
	var result struct {
		TimedOut bool `json:"timed_out"`
		Shards   struct {
			Failed int `json:"failed"`
		} `json:"_shards"`
		Hits struct {
			Hits []struct {
				Source struct {
					ID string `json:"id"`
				} `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return nil, err
	}
	if result.TimedOut || result.Shards.Failed != 0 || result.Hits.Hits == nil {
		return nil, errors.New("候选检索结果不完整")
	}
	ids := make([]uuid.UUID, 0, len(result.Hits.Hits))
	for _, hit := range result.Hits.Hits {
		if id, err := uuid.Parse(hit.Source.ID); err == nil && id != uuid.Nil {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
