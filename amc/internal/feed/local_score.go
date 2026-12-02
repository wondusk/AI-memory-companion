package feed

import (
	"strings"
	"time"

	"amc/internal/textutil"
)

// LocalScorer 在没有云端模型时给条目打分。
// 依据：与记忆库兴趣画像的词重叠（主）+ 源权重（次）+ 新鲜度（微调）。
// 目标是让「没 API Key 也能按相关性排序」，而不是全部一个分数。
type LocalScorer struct {
	// Interest 是记忆库里的高重要度内容拼成的文本。
	Interest string
	// interestTokens 预先分词，避免每条重复计算。
	interestTokens map[string]struct{}
	// Keywords 是用户为该源设置的关键词；命中时额外加分。
	Keywords []string
}

// NewLocalScorer 构造本地打分器。
func NewLocalScorer(profile InterestProfile, keywords []string) *LocalScorer {
	var parts []string
	parts = append(parts, profile.Titles...)
	parts = append(parts, profile.Topics...)
	interest := strings.Join(parts, "\n")
	return &LocalScorer{
		Interest:       interest,
		interestTokens: textutil.Tokens(interest),
		Keywords:       keywords,
	}
}

// Score 返回 0–1 的分数与一句可读理由。
func (s *LocalScorer) Score(it Item, weight float64, now time.Time) (float64, string) {
	// B站/推特这类源经常只给标题，正文为空；这时仍应基于标题判断，
	// 否则所有条目会退化成一个固定分数，排序失去意义。
	body := strings.TrimSpace(it.Title + "\n" + it.Body)
	tokens := textutil.Tokens(body)
	if len(tokens) < 2 {
		return 0.3, "内容过短，无法判断"
	}

	// 1. 与兴趣画像的词重叠度（按条目词数归一，避免长文占便宜）
	hit := 0
	for t := range tokens {
		if _, ok := s.interestTokens[t]; ok {
			hit++
		}
	}
	overlap := float64(hit) / float64(len(tokens))
	if overlap > 1 {
		overlap = 1
	}
	// 重叠率通常很小，放大后更接近人眼感受
	overlapScore := overlap * 4
	if overlapScore > 1 {
		overlapScore = 1
	}

	// 2. 关键词命中：这是用户明确说过的兴趣，优先级最高
	keywordHit := ""
	for _, k := range s.Keywords {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if strings.Contains(body, k) {
			keywordHit = k
			break
		}
	}

	// 3. 新鲜度：24 小时内满分，7 天后降到 0.5。
	// 但对「关注某个人」的订阅源，旧内容同样有意义（UP 主的存量投稿往往是几年前的），
	// 因此发布时间过旧只轻微影响，不把分数压到基线。
	fresh := 0.5
	if published, err := time.Parse("2006-01-02T15:04:05", strings.TrimSpace(it.PublishedAt)); err == nil {
		age := now.Sub(published)
		switch {
		case age <= 0:
			fresh = 1
		case age < 24*time.Hour:
			fresh = 1 - 0.3*(float64(age)/float64(24*time.Hour))
		case age < 7*24*time.Hour:
			fresh = 0.7 - 0.2*(float64(age)/float64(7*24*time.Hour))
		default:
			fresh = 0.5
		}
	}

	if weight <= 0 {
		weight = 1
	}

	// 订阅源（关注某个人）的权重通常更高，这里让权重能实质抬升分数；
	// 同时对「只给标题、没有正文」的源，标题本身就是全部内容，额外给一点分。
	base := 0.35
	score := base + 0.40*overlapScore + 0.10*fresh + 0.25*clamp(weight/1.5, 0, 1)
	if strings.TrimSpace(it.Body) == "" && strings.TrimSpace(it.Title) != "" {
		score += 0.06
	}
	if keywordHit != "" {
		score += 0.20
	}
	if score > 1 {
		score = 1
	}
	if score < 0 {
		score = 0
	}

	reason := "与你的记忆库主题相关"
	switch {
	case keywordHit != "":
		reason = "命中关注词「" + textutil.Truncate(keywordHit, 12, "…") + "」"
	case overlapScore >= 0.5:
		reason = "与记忆库近期主题重合较多"
	case weight >= 1.2:
		reason = "来自你反馈较多的源"
	case overlapScore < 0.08:
		reason = "与记忆库关联较少"
	}
	return score, reason
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
