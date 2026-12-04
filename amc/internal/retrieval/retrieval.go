// Package retrieval 提供基于 BM25 与可选语义向量的记忆检索排序。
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

	semanticWeight   = 0.6
	lexicalWeight    = 0.4
	semanticMinScore = 0.40
)

var wordRe = regexp.MustCompile(`[a-z0-9]{2,}`)

// Rank 返回按 BM25 相关度排序的文档；query 为空时按更新时间倒序。
// 有查询时只返回至少命中一个词项的文档。
func Rank(query string, docs []Doc, limit int) []Doc {
	if len(docs) == 0 {
		return nil
	}
	if strings.TrimSpace(query) == "" {
		return recent(docs, limit)
	}
	raw := bm25Scores(query, docs)
	lowerQuery := strings.ToLower(strings.TrimSpace(query))
	type scored struct {
		doc   Doc
		score float64
	}
	var hits []scored
	for i, d := range docs {
		score := raw[i]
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
		return newer(hits[i].doc, hits[j].doc)
	})
	out := make([]Doc, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.doc)
	}
	return trim(out, limit)
}

// RankHybrid 把 BM25 与余弦相似度混合排序；缺少向量或查询向量时退回 BM25。
func RankHybrid(query string, docs []Doc, queryVector []float32, vectors map[int64][]float32, limit int) []Doc {
	if len(queryVector) == 0 || len(vectors) == 0 || strings.TrimSpace(query) == "" {
		return Rank(query, docs, limit)
	}
	raw := bm25Scores(query, docs)
	maxLexical := 0.0
	for _, score := range raw {
		if score > maxLexical {
			maxLexical = score
		}
	}
	lowerQuery := strings.ToLower(strings.TrimSpace(query))
	type scored struct {
		doc   Doc
		score float64
	}
	var hits []scored
	for i, d := range docs {
		semantic := 0.0
		if vector, ok := vectors[d.ID]; ok {
			semantic = Cosine(queryVector, vector)
		}
		lexical := 0.0
		if maxLexical > 0 {
			lexical = raw[i] / maxLexical
		}
		if semantic < semanticMinScore && raw[i] == 0 {
			continue
		}
		score := semanticWeight*semantic + lexicalWeight*lexical
		if strings.Contains(strings.ToLower(d.Title), lowerQuery) {
			score += 0.1
		}
		score += 0.03 * d.Importance
		hits = append(hits, scored{doc: d, score: score})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return newer(hits[i].doc, hits[j].doc)
	})
	out := make([]Doc, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.doc)
	}
	return trim(out, limit)
}

// Cosine 计算两个向量的余弦相似度；维度不一致或零向量返回 0。
func Cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		x := float64(a[i])
		y := float64(b[i])
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

func recent(docs []Doc, limit int) []Doc {
	out := append([]Doc(nil), docs...)
	sort.SliceStable(out, func(i, j int) bool { return newer(out[i], out[j]) })
	return trim(out, limit)
}

func newer(a, b Doc) bool {
	if a.UpdatedAt != b.UpdatedAt {
		return a.UpdatedAt > b.UpdatedAt
	}
	return a.ID > b.ID
}

func trim(docs []Doc, limit int) []Doc {
	if limit > 0 && len(docs) > limit {
		return docs[:limit]
	}
	return docs
}

// bm25Scores 返回每个文档的 BM25 原始分。
func bm25Scores(query string, docs []Doc) []float64 {
	queryTerms := analyze(query)
	scores := make([]float64, len(docs))
	if len(queryTerms) == 0 {
		return scores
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
		return scores
	}
	for i := range docs {
		score := 0.0
		for term := range queryTerms {
			tf := freqs[i][term]
			if tf == 0 {
				continue
			}
			idf := math.Log(1 + (float64(len(docs))-float64(df[term])+0.5)/(float64(df[term])+0.5))
			score += idf * tf * (k1 + 1) / (tf + k1*(1-b+b*lengths[i]/avgLen))
		}
		scores[i] = score
	}
	return scores
}

// addField 把一段文本按字段权重累加到词频表。
func addField(tf map[string]float64, text string, weight float64) {
	if text == "" {
		return
	}
	// 只做一次小写转换：n-gram 与英文/数字分词复用同一份结果。
	lower := strings.ToLower(text)
	compact := []rune(strings.Join(strings.Fields(lower), ""))
	for n := 2; n <= 3; n++ {
		for i := 0; i+n <= len(compact); i++ {
			tf[string(compact[i:i+n])] += weight
		}
	}
	for _, word := range wordRe.FindAllString(lower, -1) {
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
