package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	agentapp "interestBar/pkg/domains/aiagent/application"
	"interestBar/pkg/domains/aiagent/domain"
	"interestBar/pkg/util/netguard"
)

const perplexityEndpoint = "https://api.perplexity.ai/search"

type perplexitySource struct {
	client          *http.Client
	apiKey, country string
	languages       []string
}

func newReplyPerplexity(cfg agentapp.ReplySearchConfig) *perplexitySource {
	// 固定公网端点，不继承模型网关的内网例外或博查的自定义地址。
	client := netguard.NewHTTPClient(time.Duration(cfg.TimeoutSec)*time.Second, false)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	src := &perplexitySource{client: client, apiKey: cfg.APIKey, country: cfg.Country}
	if cfg.Languages != "" {
		src.languages = strings.Split(cfg.Languages, ",")
	}
	return src
}

type perplexityRequest struct {
	Query      string   `json:"query"`
	SearchType string   `json:"search_type"`
	MaxResults int      `json:"max_results"`
	Recency    string   `json:"search_recency_filter,omitempty"`
	Country    string   `json:"country,omitempty"`
	Languages  []string `json:"search_language_filter,omitempty"`
}

type perplexityResponse struct {
	Results []struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Snippet string `json:"snippet"`
		Date    string `json:"date"`
		Source  string `json:"source"`
	} `json:"results"`
}

func (p *perplexitySource) SearchReply(ctx context.Context, q domain.ReplyWebQuery) ([]domain.TopicItem, error) {
	recency, ok := map[int]string{0: "", 24: "day", 168: "week", 720: "month"}[q.FreshnessHours]
	if !ok || q.MaxResults < 1 || q.MaxResults > 5 {
		return nil, domain.ErrWebUnavailable
	}
	body, err := json.Marshal(perplexityRequest{Query: q.Query, SearchType: "fast", MaxResults: q.MaxResults, Recency: recency, Country: p.country, Languages: p.languages})
	if err != nil {
		return nil, domain.ErrWebUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, perplexityEndpoint, bytes.NewReader(body))
	if err != nil {
		return nil, domain.ErrWebUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, replySearchError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, domain.ErrWebRateLimited
	}
	if resp.StatusCode != http.StatusOK {
		return nil, domain.ErrWebUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxSearchBodyBytes+1))
	if err != nil {
		return nil, replySearchError(err)
	}
	var out perplexityResponse
	if len(raw) > maxSearchBodyBytes || !utf8.Valid(raw) || json.Unmarshal(raw, &out) != nil || out.Results == nil {
		return nil, domain.ErrWebResponse
	}
	items := make([]domain.TopicItem, 0, q.MaxResults)
	for _, r := range out.Results {
		if !publicWebLink(r.URL) {
			continue
		}
		item, ok := normalizeTopicItem(r.Title, r.URL, r.Snippet, "", r.Source, r.Date)
		if !ok || item.Snippet == "" {
			continue
		}
		// 只解析发布日期。缺失或不可解析时保留零值，绝不以 last_updated 替代。
		if item.PublishedAt.IsZero() {
			item.PublishedAt, _ = time.Parse(time.DateOnly, strings.TrimSpace(r.Date))
		}
		items = append(items, item)
		if len(items) == q.MaxResults {
			break
		}
	}
	return items, nil
}
