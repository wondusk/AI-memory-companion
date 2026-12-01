package memory

import (
	"database/sql"
	"sort"

	"amc/internal/retrieval"
)

// GraphNode 是关系图里的节点。
type GraphNode struct {
	ID         int64   `json:"id"`
	Title      string  `json:"title"`
	Type       string  `json:"type"`
	Importance float64 `json:"importance"`
	Status     string  `json:"status"`
	Degree     int     `json:"degree"`
}

// GraphEdge 是关系图里的边。
type GraphEdge struct {
	Src      int64   `json:"src"`
	Dst      int64   `json:"dst"`
	Relation string  `json:"relation"`
	Weight   float64 `json:"weight"`
}

// GraphData 是前端画图所需的节点与边。
type GraphData struct {
	Nodes     []GraphNode `json:"nodes"`
	Edges     []GraphEdge `json:"edges"`
	Truncated bool        `json:"truncated"`
}

// Graph 返回最多 limit 个活跃节点及其之间的边（按重要度取前 N 个）。
func Graph(db *sql.DB, limit int) (GraphData, error) {
	return GraphWithVectors(db, limit, nil)
}

// GraphWithVectors 在关系图里额外生成语义相似边（仅展示，不写库）。
func GraphWithVectors(db *sql.DB, limit int, vectors map[int64][]float32) (GraphData, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 600 {
		limit = 600
	}
	var total int
	if err := db.QueryRow("SELECT COUNT(*) FROM node WHERE status='active' AND type!='day'").Scan(&total); err != nil {
		return GraphData{}, err
	}

	rows, err := db.Query(`SELECT id, title, type, importance, status FROM node
		WHERE status='active' AND type!='day' ORDER BY importance DESC, updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return GraphData{}, err
	}
	defer rows.Close()

	data := GraphData{Nodes: make([]GraphNode, 0, limit), Edges: make([]GraphEdge, 0), Truncated: total > limit}
	index := map[int64]int{}
	for rows.Next() {
		var n GraphNode
		if err := rows.Scan(&n.ID, &n.Title, &n.Type, &n.Importance, &n.Status); err != nil {
			return GraphData{}, err
		}
		index[n.ID] = len(data.Nodes)
		data.Nodes = append(data.Nodes, n)
	}
	if err := rows.Err(); err != nil {
		return GraphData{}, err
	}

	if len(data.Nodes) == 0 {
		finalizeGraph(&data)
		return data, nil
	}
	edgeRows, err := db.Query(`SELECT src, dst, relation, weight FROM edge
		WHERE src IN (SELECT id FROM node WHERE status='active' AND type!='day'
		              ORDER BY importance DESC, updated_at DESC LIMIT ?)
		  AND dst IN (SELECT id FROM node WHERE status='active' AND type!='day'
		              ORDER BY importance DESC, updated_at DESC LIMIT ?)
		LIMIT 4000`, limit, limit)
	if err != nil {
		return GraphData{}, err
	}
	defer edgeRows.Close()
	for edgeRows.Next() {
		var e GraphEdge
		if err := edgeRows.Scan(&e.Src, &e.Dst, &e.Relation, &e.Weight); err != nil {
			return GraphData{}, err
		}
		if _, okSrc := index[e.Src]; !okSrc {
			continue
		}
		if _, okDst := index[e.Dst]; !okDst {
			continue
		}
		data.Edges = append(data.Edges, e)
		if len(data.Edges) >= 4000 {
			break
		}
	}
	if err := edgeRows.Err(); err != nil {
		return GraphData{}, err
	}
	if len(vectors) > 0 {
		data.Edges = append(data.Edges, SimilarEdges(data.Nodes, data.Edges, vectors)...)
	}
	finalizeGraph(&data)
	return data, nil
}

// AddSimilarEdges 在已构建的图上追加语义相似边并重新计算度数排序。
func AddSimilarEdges(data *GraphData, vectors map[int64][]float32) {
	if data == nil || len(vectors) == 0 {
		return
	}
	data.Edges = append(data.Edges, SimilarEdges(data.Nodes, data.Edges, vectors)...)
	finalizeGraph(data)
}

func finalizeGraph(data *GraphData) {
	degree := map[int64]int{}
	for _, e := range data.Edges {
		degree[e.Src]++
		degree[e.Dst]++
	}
	for i := range data.Nodes {
		data.Nodes[i].Degree = degree[data.Nodes[i].ID]
	}
	sort.SliceStable(data.Nodes, func(i, j int) bool {
		if data.Nodes[i].Degree != data.Nodes[j].Degree {
			return data.Nodes[i].Degree > data.Nodes[j].Degree
		}
		return data.Nodes[i].Importance > data.Nodes[j].Importance
	})
}

// SimilarEdges 按余弦相似度为每个节点取前 3 个近邻，跳过已有关系的节点对。
func SimilarEdges(nodes []GraphNode, existing []GraphEdge, vectors map[int64][]float32) []GraphEdge {
	if len(vectors) == 0 || len(nodes) < 2 {
		return nil
	}
	pairs := make(map[[2]int64]struct{}, len(existing))
	for _, e := range existing {
		a, b := e.Src, e.Dst
		if a > b {
			a, b = b, a
		}
		pairs[[2]int64{a, b}] = struct{}{}
	}
	const (
		minSimilarity = 0.62
		perNode       = 3
		maxEdges      = 600
	)
	type neighbor struct {
		id  int64
		sim float64
	}
	var out []GraphEdge
	for i, node := range nodes {
		vi, ok := vectors[node.ID]
		if !ok {
			continue
		}
		candidates := make([]neighbor, 0, 8)
		for j, other := range nodes {
			if i == j {
				continue
			}
			vj, ok := vectors[other.ID]
			if !ok {
				continue
			}
			sim := retrieval.Cosine(vi, vj)
			if sim < minSimilarity {
				continue
			}
			candidates = append(candidates, neighbor{id: other.ID, sim: sim})
		}
		sort.SliceStable(candidates, func(x, y int) bool { return candidates[x].sim > candidates[y].sim })
		if len(candidates) > perNode {
			candidates = candidates[:perNode]
		}
		for _, cand := range candidates {
			a, b := node.ID, cand.id
			if a > b {
				a, b = b, a
			}
			key := [2]int64{a, b}
			if _, seen := pairs[key]; seen {
				continue
			}
			pairs[key] = struct{}{}
			out = append(out, GraphEdge{Src: node.ID, Dst: cand.id, Relation: "similar", Weight: cand.sim})
			if len(out) >= maxEdges {
				return out
			}
		}
	}
	return out
}
