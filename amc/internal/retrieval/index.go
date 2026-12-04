package retrieval

import (
	"math"
	"sort"
	"strings"
)

type posting struct {
	doc int32
	tf  float32
}

// Index 是预先分词好的 BM25 倒排索引，避免每次查询重新扫描全部文档。
type Index struct {
	docs     []Doc
	postings map[string][]posting
	lengths  []float32
	avgLen   float64
}

// BuildIndex 为一批文档构建倒排索引。
func BuildIndex(docs []Doc) *Index {
	idx := &Index{
		docs:     docs,
		postings: make(map[string][]posting, len(docs)*8),
		lengths:  make([]float32, len(docs)),
	}
	totalLen := 0.0
	tf := make(map[string]float32, 256)
	for i, d := range docs {
		clear(tf)
		addField32(tf, d.Title, titleWeight)
		addField32(tf, d.Summary, summaryWeight)
		addField32(tf, d.Content, 1)
		length := 0.0
		for term, count := range tf {
			idx.postings[term] = append(idx.postings[term], posting{doc: int32(i), tf: count})
			length += float64(count)
		}
		idx.lengths[i] = float32(length)
		totalLen += length
	}
	if len(docs) > 0 {
		idx.avgLen = totalLen / float64(len(docs))
	}
	return idx
}

// Docs 返回索引内的文档副本。
func (idx *Index) Docs() []Doc { return append([]Doc(nil), idx.docs...) }

// Rank 仅按 BM25 排序；query 为空时按更新时间倒序。
func (idx *Index) Rank(query string, limit int) []Doc {
	if idx == nil || len(idx.docs) == 0 {
		return nil
	}
	if strings.TrimSpace(query) == "" {
		return recent(idx.docs, limit)
	}
	scores := idx.lexicalScores(query)
	type scored struct {
		doc   Doc
		score float64
	}
	hits := make([]scored, 0, len(idx.docs)/4)
	for i, score := range scores {
		if score > 0 {
			hits = append(hits, scored{doc: idx.docs[i], score: score})
		}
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

// RankHybrid 在 BM25 之上加入语义向量混合排序。
func (idx *Index) RankHybrid(query string, queryVector []float32, vectors map[int64][]float32, limit int) []Doc {
	if idx == nil || len(idx.docs) == 0 {
		return nil
	}
	if len(queryVector) == 0 || len(vectors) == 0 || strings.TrimSpace(query) == "" {
		return idx.Rank(query, limit)
	}
	raw := idx.lexicalScores(query)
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
	hits := make([]scored, 0, len(idx.docs))
	for i, d := range idx.docs {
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

func (idx *Index) lexicalScores(query string) []float64 {
	scores := make([]float64, len(idx.docs))
	queryTerms := analyze(query)
	if len(queryTerms) == 0 || idx.avgLen == 0 {
		return scores
	}
	total := float64(len(idx.docs))
	for term := range queryTerms {
		list := idx.postings[term]
		if len(list) == 0 {
			continue
		}
		df := float64(len(list))
		idf := math.Log(1 + (total-df+0.5)/(df+0.5))
		for _, p := range list {
			tf := float64(p.tf)
			dl := float64(idx.lengths[p.doc])
			scores[p.doc] += idf * tf * (k1 + 1) / (tf + k1*(1-b+b*dl/idx.avgLen))
		}
	}
	return scores
}

func addField32(tf map[string]float32, text string, weight float32) {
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
