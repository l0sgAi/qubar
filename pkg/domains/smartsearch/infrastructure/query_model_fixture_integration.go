//go:build integration

package infrastructure

import "interestBar/pkg/domains/smartsearch/domain"

// DecodeFixtureTerms 仅在跨包集成测试中用固定的模型输出串联真实解析和 ES 召回。
func DecodeFixtureTerms(raw, keyword string) (domain.Terms, error) {
	return decodeTerms(raw, keyword)
}
