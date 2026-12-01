package memory

import (
	"database/sql"
	"sort"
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

	data := GraphData{Nodes: make([]GraphNode, 0, limit), Truncated: total > limit}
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

	edgeRows, err := db.Query(`SELECT src, dst, relation, weight FROM edge`)
	if err != nil {
		return GraphData{}, err
	}
	defer edgeRows.Close()
	degree := map[int64]int{}
	for edgeRows.Next() {
		var e GraphEdge
		if err := edgeRows.Scan(&e.Src, &e.Dst, &e.Relation, &e.Weight); err != nil {
			return GraphData{}, err
		}
		_, okSrc := index[e.Src]
		_, okDst := index[e.Dst]
		if !okSrc || !okDst {
			continue
		}
		data.Edges = append(data.Edges, e)
		degree[e.Src]++
		degree[e.Dst]++
		if len(data.Edges) >= 4000 {
			break
		}
	}
	if err := edgeRows.Err(); err != nil {
		return GraphData{}, err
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
	return data, nil
}
