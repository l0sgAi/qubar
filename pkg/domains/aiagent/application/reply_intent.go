package application

import (
	"regexp"
	"strings"

	"interestBar/pkg/conf"
	"interestBar/pkg/domains/aiagent/domain"
)

// 模型决定开放问题的检索策略；用户明确的范围和禁令由服务端执行，模型不能放宽。
type replyIntent struct {
	question, direct                       string
	noSearch, noWeb, noSite, currentCircle bool
	requireWeb, requireSite                bool
}

var (
	privateRequest   = regexp.MustCompile(`私信|私聊|通知中心|我的通知|他人通知|私密圈|收件箱|private messages?|direct messages?|my notifications`)
	ambiguousRequest = regexp.MustCompile(`站内消息|站内信`)
	denySearch       = regexp.MustCompile(`(?:不要|请勿|切勿|不必|不用|无需|不准|禁止|别|不需要|不允许|不可以|不能|不想|不再|不)(?:再|去|进行|调用|任何|使用|做|帮我)*(?:搜索|检索|查询|查找|查资料|[查搜]了|[查搜]$|[查搜][，。！、,.! ]|查一下|查证|查阅|工具)|(?:do not|don't|don’t|no|without|never) (?:use )?(?:search|look up|tools|browse)`)
	denyWeb          = regexp.MustCompile(`(?:只|仅)(?:允许|需要|搜|查|找|看|使用|限|在|从|检索|搜索)*(?:本圈|当前圈|这个圈|该圈|圈内|本站|站内|本社区)|(?:不要|请勿|切勿|不必|不用|无需|不准|禁止|别|不需要|不允许|不可以|不能|不想|不再|不)(?:再|去|进行|调用|使用|搜索|检索|搜|查|访问|用|上|从|在)*(?:上网|联网|网络|互联网|外网|站外|网页|网上|外部|网搜)|(?:do not|don't|don’t|no|without|never) (?:use |browse |search |go )?(?:the )?(?:web|internet|online)|site only|only (?:search |use )?(?:the |this )?(?:site|circle|community)|(?:this )?(?:circle|community) only`)
	denySite         = regexp.MustCompile(`(?:只|仅)(?:搜|查|找|看|使用|限|在|从|检索|搜索)*(?:联网|上网|站外|网上|网络|外网|互联网|网页)|(?:不要|禁止|不用|别|不)(?:再|从|在|查|搜|检索|搜索)*(?:站内|本站|本圈)|web only`)
	wantWeb          = regexp.MustCompile(`(?:联网|上网|网上|互联网|外网|网页)(?:帮我|去|来|再|搜索一下|进行|一下|做|给我)*(?:查|核实|核对|验证|确认|搜|找|看|检索|对照|对比)|(?:请|帮我|需要|必须|务必)(?:先|去)?(?:联网|上网)|(?:搜|查|核实|查阅|对照|比较|搜索)(?:一下|最新的)?(?:网页|外网|互联网|官方(?:的)?最新)|网搜|search (?:the )?web|look up online|verify online|check online`)
	wantSite         = regexp.MustCompile(`(?:本站|站内|本圈|当前圈|这个圈|圈内|该圈|本社区)(?:里|子|有没有|有人|是否有人|的)*(?:查|找|搜|看|讨论|实测|分享|检索|经验|帖子)|(?:搜|查|找|看|对照|检索|查询|搜索)(?:一下)?(?:本站|站内|本圈|当前圈|该圈|本社区)|site only|only (?:search |use )?(?:the |this )?(?:site|circle|community)|(?:this )?(?:circle|community) only`)
	localCircle      = regexp.MustCompile(`本圈|当前圈|这个圈|该圈|圈内|this circle|circle only`)
	webAbility       = regexp.MustCompile(`(?:能|会|支持|可以)(?:联网|上网|搜索)(?:吗|么)|如何(?:关闭|开启)(?:联网|搜索)|can you (?:search|browse) the web[?]?$`)
)

func understandReply(a *domain.AiAgent, post *PostBrief, run *replyRun) replyIntent {
	if run.source == domain.TriggerSourceAuto {
		return replyIntent{}
	}
	question := strings.TrimSpace(post.Title + " " + post.Summary)
	if e := run.trigger; e != nil {
		question = strings.TrimSpace(e.Content)
	}
	if run.source == domain.TriggerSourceMention && a.Name != "" {
		// 仅去掉已确认点名的机器人名称，避免吞掉相邻的禁搜指令；保留其他 @ 供边界检查。
		address := regexp.MustCompile(`(^|[\s，。！？,.:：；;!?])[@＠]` + regexp.QuoteMeta(a.Name))
		question = strings.TrimSpace(address.ReplaceAllString(question, "$1"))
	}
	q := strings.ToLower(strings.TrimSpace(question))
	i := replyIntent{question: question}
	switch {
	case privateRequest.MatchString(q):
		i.direct = "我无法读取私信、通知或私密圈内容，只能按授权查找公开帖子。"
	case ambiguousRequest.MatchString(q):
		i.direct = "你说的站内消息是指公开帖子吗？我不能读取私信或通知。请告诉我你想找的主题。"
	case q == "" || q == "请联网核实" || q == "帮我查一下" || q == "请查一下" || q == "查一下":
		i.direct = "你想核实哪个主题或哪条信息？请补充公开的关键词。"
	case webAbility.MatchString(q) || denySearch.MatchString(denyWeb.ReplaceAllString(denySite.ReplaceAllString(q, ""), "")):
		i.noSearch = true
	default:
		i.noWeb = denyWeb.MatchString(q)
		i.noSite = denySite.MatchString(q)
		i.currentCircle = localCircle.MatchString(q)
		i.requireWeb = !i.noWeb && wantWeb.MatchString(q)
		i.requireSite = !i.noSite && wantSite.MatchString(q)
		if i.requireSite && !i.requireWeb && !strings.Contains(q, "对照") && !strings.Contains(q, "对比") {
			i.noWeb = true
		}
	}
	return i
}

func (i replyIntent) narrow(p EffectivePolicy) EffectivePolicy {
	if i.direct != "" || i.noSearch {
		return EffectivePolicy{}
	}
	if i.noWeb {
		p.WebSearch = false
		p.WebDailyQuota = 0
	}
	if i.noSite {
		p.SiteSearch = false
		p.GetPost = false
	}
	if i.currentCircle {
		p.Scope = domain.ScopeCurrentCircle
	}
	return p
}

func (i replyIntent) unavailable(a *domain.AiAgent, cfg conf.AiAgent, p EffectivePolicy) string {
	if i.direct != "" {
		return i.direct
	}
	if i.requireWeb && !p.WebSearch {
		saved, err := a.AutoConfig.ReplyTools()
		switch {
		case err != nil || !saved.WebSearch:
			return "机器人未开启联网搜索，无法联网核实。"
		case !cfg.ReplyTools.Enabled || !cfg.ReplyTools.WebEnabled:
			return "平台未开启联网搜索，无法联网核实。"
		case saved.WebDailyQuota == 0 || cfg.ReplyTools.AgentWebDailyQuota == 0 || cfg.ReplyTools.WebDailyQuota == 0:
			return "联网搜索额度为零，无法联网核实。"
		case ResolveReplySearch(cfg).Provider == "":
			return "联网搜索服务未配置，无法联网核实。"
		default:
			return "当前范围没有联网搜索权限，无法联网核实。"
		}
	}
	if i.requireSite && !p.SiteSearch {
		return "当前范围未授权站内搜索，无法查找公开帖子。"
	}
	return ""
}

// 不能将失败后的自由文本当作查证结果。只发布与本轮实际状态对应的说明。
func replyLimitation(status ToolStatus) string {
	switch status {
	case ToolQuota:
		return "今天的联网额度已用完，暂时无法核实。"
	case ToolRateLimited:
		return "搜索服务限流，请稍后再试，暂时无法核实。"
	case ToolTimeout:
		return "搜索服务超时，暂时无法核实。"
	case ToolEmpty:
		return "没有找到可用的公开资料，暂时无法核实。"
	case ToolUnsupported:
		return "当前模型不支持工具调用，无法检索核实。"
	case ToolDenied, ToolInvalid:
		return "检索词或范围未通过安全检查，请提供简短的公开关键词以便核实。"
	case ToolLimit:
		return "本次工具调用已达上限，暂时无法核实。"
	default:
		return "检索服务暂不可用，无法核实。"
	}
}
