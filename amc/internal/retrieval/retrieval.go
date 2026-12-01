// Package retrieval 提供基于 BM25 的记忆检索排序。
//
// 中文没有空格：把连续的同类字符切成 2-gram 与 3-gram 作为词项，
// 英文/数字按词切分。相比裸 bigram Jaccard，BM25 会用词频饱和、
// 逆文档频率和长度归一化，罕见词命中时排序更可靠。
package retrieval

import (
	"math"
	"regexp"
	"sort"
	"strings"
)

// Doc 是可参与排序的记忆文档。
type Doc struct {
	ID         int64
	Title      string
	Summary    string
	Content    string
	Importance float64
	UpdatedAt  string
}

const (
	k1            = 1.2
	b             = 0.75
	titleWeight   = 3.0
	summaryWeight = 2.0
	titleBonus    = 3.0
	contentBonus  = 1.0
)

var wordRe = regexp.MustCompile(`[a-z0-9]{2,}`)

// Rank 返回按相关度排序的文档；query 为空时按更新时间倒序。
// 有查询时只返回至少命中一个词项的文档。
func Rank(query string, docs []Doc, limit int) []Doc {
	if len(docs) == 0 {
		return nil
	}
	if strings.TrimSpace(query) == "" {
		out := append([]Doc(nil), docs...)
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].UpdatedAt != out[j].UpdatedAt {
				return out[i].UpdatedAt > out[j].UpdatedAt
			}
			return out[i].ID > out[j].ID
		})
		return trim(out, limit)
	}

	queryTerms := analyze(query)
	if len(queryTerms) == 0 {
		return nil
	}

	freqs := make([]map[string]float64, len(docs))
	lengths := make([]float64, len(docs))
	df := make(map[string]int, len(queryTerms))
	totalLen := 0.0
	for i, d := range docs {
		tf := make(map[string]float64)
		addField(tf, d.Title, titleWeight)
		addField(tf, d.Summary, summaryWeight)
		addField(tf, d.Content, 1)
		freqs[i] = tf
		for term, count := range tf {
			lengths[i] += count
			if _, wanted := queryTerms[term]; wanted {
				df[term]++
			}
		}
		totalLen += lengths[i]
	}
	avgLen := totalLen / float64(len(docs))
	if avgLen == 0 {
		return nil
	}

	lowerQuery := strings.ToLower(strings.TrimSpace(query))
	type scored struct {
		doc   Doc
		score float64
	}
	var hits []scored
	for i, d := range docs {
		score := 0.0
		for term := range queryTerms {
			tf := freqs[i][term]
			if tf == 0 {
				continue
			}
			idf := math.Log(1 + (float64(len(docs))-float64(df[term])+0.5)/(float64(df[term])+0.5))
			score += idf * tf * (k1 + 1) / (tf + k1*(1-b+b*lengths[i]/avgLen))
		}
		if score == 0 {
			continue
		}
		if strings.Contains(strings.ToLower(d.Title), lowerQuery) {
			score += titleBonus
		}
		if strings.Contains(strings.ToLower(d.Summary+" "+d.Content), lowerQuery) {
			score += contentBonus
		}
		score += 0.2 * d.Importance
		hits = append(hits, scored{doc: d, score: score})
	}

	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		if hits[i].doc.UpdatedAt != hits[j].doc.UpdatedAt {
			return hits[i].doc.UpdatedAt > hits[j].doc.UpdatedAt
		}
		return hits[i].doc.ID > hits[j].doc.ID
	})
	out := make([]Doc, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.doc)
	}
	return trim(out, limit)
}

func trim(docs []Doc, limit int) []Doc {
	if limit > 0 && len(docs) > limit {
		return docs[:limit]
	}
	return docs
}

// addField 把一段文本按字段权重累加到词频表。
func addField(tf map[string]float64, text string, weight float64) {
	if text == "" {
		return
	}
	compact := []rune(strings.ToLower(strings.Join(strings.Fields(text), "")))
	for n := 2; n <= 3; n++ {
		for i := 0; i+n <= len(compact); i++ {
			tf[string(compact[i:i+n])] += weight
		}
	}
	for _, word := range wordRe.FindAllString(strings.ToLower(text), -1) {
		tf[word] += weight
	}
}

// analyze 返回查询词项集合。
func analyze(text string) map[string]struct{} {
	counts := make(map[string]float64)
	addField(counts, text, 1)
	out := make(map[string]struct{}, len(counts))
	for term := range counts {
		out[term] = struct{}{}
	}
	return out
}
