package infrastructure

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"interestBar/pkg/conf"
	agentapp "interestBar/pkg/domains/aiagent/application"
)

func replyBochaConfig(endpoint string) conf.AiAgentSearch {
	return conf.AiAgentSearch{Provider: "bocha", APIKey: testSearchKey, Endpoint: endpoint, FreshnessHours: 24, DailyQuota: 1}
}

func TestReplyBochaCredentialsAndFreshness(t *testing.T) {
	t.Parallel()
	for _, cfg := range []conf.AiAgentSearch{
		{Provider: "bocha"}, {Provider: "unknown", APIKey: testSearchKey},
		{Provider: "bocha", APIKey: "abc\ndef"}, replyBochaConfig("http://127.0.0.1"), replyBochaConfig("https://user:pass@example.org"),
	} {
		if testReplyBocha(cfg, false) != nil {
			t.Fatal("unsafe configuration enabled")
		}
	}
	var calls atomic.Int32
	srv := fakeBocha(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+testSearchKey || len(req) != 4 || req["query"] != "摄影展" || req["count"] != float64(3) || req["summary"] != true || req["freshness"] != "noLimit" {
			t.Errorf("unexpected request: %#v", req)
		}
		jsonHandler(200, `{"data":{"webPages":{"value":[{"name":"展览","url":"https://example.com/news","snippet":"周六"}]}}}`)(w, r)
	})
	src := testReplyBocha(replyBochaConfig(srv.URL), true)
	for h, want := range map[int]string{0: "noLimit", 24: "oneDay", 168: "oneWeek", 720: "oneMonth", -1: "", 1: "", 8760: ""} {
		f, ok := replyFreshness(h)
		if f != want || ok != (want != "") {
			t.Fatalf("hours=%d got=%s ok=%v", h, f, ok)
		}
	}
	f, _ := replyFreshness(0)
	items, err := src.search(t.Context(), bochaRequest{Query: "摄影展", Freshness: f, Count: 3, Summary: true})
	if err != nil || len(items) != 1 || calls.Load() != 1 {
		t.Fatalf("items=%v err=%v calls=%d", items, err, calls.Load())
	}
}

func TestReplyBochaNoRedirectOrRawError(t *testing.T) {
	t.Parallel()
	var hit atomic.Int32
	target := fakeBocha(t, func(http.ResponseWriter, *http.Request) { hit.Add(1) })
	for _, tc := range []struct {
		code int
		body string
		want error
	}{
		{307, "", errBochaRejected},
		{502, "secret-response", errBochaRejected},
		{200, `{"code":400,"msg":"secret-response <bocha-test-key>"}`, errBochaRejected},
		{200, `{"data":{}} trailing`, errBochaInvalid},
		{200, `{"data":{}}` + strings.Repeat(" ", maxSearchBodyBytes), errBochaInvalid},
	} {
		srv := fakeBocha(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", target.URL)
			jsonHandler(tc.code, tc.body)(w, r)
		})
		src := testReplyBocha(replyBochaConfig(srv.URL), true)
		_, err := src.search(t.Context(), bochaRequest{Query: "query-sensitive", Count: 1})
		if !errors.Is(err, tc.want) || strings.Contains(err.Error(), "secret-response") || strings.Contains(err.Error(), "query-sensitive") {
			t.Fatalf("unexpected error %v", err)
		}
		assertNoKey(t, err)
	}
	if hit.Load() != 0 {
		t.Fatal("followed redirect")
	}
}

func testReplyBocha(cfg conf.AiAgentSearch, allow bool) *bochaSource {
	return newReplyBocha(agentapp.ResolveReplySearch(conf.AiAgent{Search: cfg, AllowPrivateBaseURL: allow}))
}
