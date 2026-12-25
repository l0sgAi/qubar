package elasticsearch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/google/uuid"
)

// PostCandidateIndex 使用服务端指定的帖子索引。显式传客户端和索引，便于并行测试隔离。
type PostCandidateIndex struct {
	Client *elasticsearch.Client
	Index  string
}

// SearchPostIDs 只取 ID，禁止将可能滞后的标题、摘要或正文当作可发布材料。
func (s PostCandidateIndex) SearchPostIDs(ctx context.Context, keyword string, circleID uuid.UUID, hidden []uuid.UUID, size int) ([]uuid.UUID, error) {
	if s.Client == nil || s.Index == "" {
		return nil, errors.New("帖子索引未配置")
	}
	query := postSearchQuery(keyword, circleID, hidden, size, nil)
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
		return nil, responseError("帖子候选检索失败", res)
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
		return nil, errors.New("帖子候选检索结果不完整")
	}
	ids := make([]uuid.UUID, 0, len(result.Hits.Hits))
	for _, hit := range result.Hits.Hits {
		if id, err := uuid.Parse(hit.Source.ID); err == nil && id != uuid.Nil {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
