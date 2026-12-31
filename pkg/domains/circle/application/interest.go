package application

import (
	"slices"

	"interestBar/pkg/domains/circle/domain"

	"github.com/google/uuid"
)

type Choice struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
}

type ClassificationInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Rule        string   `json:"rule"`
	Categories  []Choice `json:"categories"`
}

func classificationInput(name, description, rule string, options []CategoryOption) ClassificationInput {
	clip := func(value string, n int) string {
		for i := range value {
			if n == 0 {
				return value[:i]
			}
			n--
		}
		return value
	}
	in := ClassificationInput{Name: clip(name, 50), Description: clip(description, 2000), Rule: clip(rule, 2000)}
	for i, option := range options {
		in.Categories = append(in.Categories, Choice{Number: i + 1, Name: option.Name})
	}
	return in
}

// ClassificationResult 仅由模型适配器校验后返回，目录序号从 1 开始。
type ClassificationResult struct {
	Primary   int
	Secondary []int
	Tags      []string
}

func (r ClassificationResult) interests(options []CategoryOption, manual *uuid.UUID) domain.Interests {
	v := domain.Interests{Primary: options[r.Primary-1].ID, Secondary: []uuid.UUID{}, Tags: r.Tags}
	if manual != nil {
		v.Primary = *manual
	}
	for _, i := range append([]int{r.Primary}, r.Secondary...) {
		id := options[i-1].ID
		if id != v.Primary && !slices.Contains(v.Secondary, id) {
			v.Secondary = append(v.Secondary, id)
		}
		if len(v.Secondary) == 3 {
			break
		}
	}
	return v
}
