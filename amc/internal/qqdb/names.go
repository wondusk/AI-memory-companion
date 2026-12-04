package qqdb

import (
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// nameBook 保存 QQ 号 / NT UID 到显示名的映射。
// 好友：备注优先于昵称；群：群备注优先于群名。
type nameBook struct {
	byUID   map[string]string
	byUIN   map[string]string
	groups  map[string]string
	cards   map[string]string // "群号|uid" -> 群昵称
}

func (n *nameBook) friend(id string) string {
	if n == nil {
		return ""
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	if v := n.byUID[id]; v != "" {
		return v
	}
	return n.byUIN[id]
}

func (n *nameBook) group(id string) string {
	if n == nil {
		return ""
	}
	return n.groups[strings.TrimSpace(id)]
}

// card 返回某群内成员的群昵称。
func (n *nameBook) card(groupID, uid string) string {
	if n == nil {
		return ""
	}
	return n.cards[strings.TrimSpace(groupID)+"|"+strings.TrimSpace(uid)]
}

// loadNameBook 尽力从 profile_info.db / group_info.db 读取好友昵称与群名。
// 每个库用各自从内存提取的密钥解密到 tmpRoot；失败时返回空映射，不影响消息读取。
func loadNameBook(dbDir string, keys map[string]string, tmpRoot string) *nameBook {
	nb := &nameBook{byUID: map[string]string{}, byUIN: map[string]string{}, groups: map[string]string{}, cards: map[string]string{}}
	for _, spec := range []struct {
		file string
		load func(*sql.DB, *nameBook)
	}{
		{"profile_info.db", loadFriends},
		{"group_info.db", loadGroups},
	} {
		keyHex := keys[spec.file]
		if keyHex == "" {
			continue
		}
		src := filepath.Join(dbDir, spec.file)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		out := filepath.Join(tmpRoot, spec.file)
		if ok, err := decryptDatabase(src, out, keyHex); err != nil || !ok {
			continue
		}
		db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(out)+"?_pragma=busy_timeout(3000)")
		if err != nil {
			continue
		}
		spec.load(db, nb)
		_ = db.Close()
	}
	return nb
}

// loadFriends 从 profile_info_v6 读取好友昵称（20002）与备注（20009）。
func loadFriends(db *sql.DB, nb *nameBook) {
	if !tableExists(db, "profile_info_v6") {
		return
	}
	cols, err := tableColumns(db, "profile_info_v6")
	if err != nil {
		return
	}
	has := func(n string) bool { _, ok := cols[n]; return ok }
	if !has("1000") || !has("20002") {
		return
	}
	sel := []string{"[1000]"}
	if has("1002") {
		sel = append(sel, "[1002]")
	} else {
		sel = append(sel, "0")
	}
	sel = append(sel, "[20002]")
	if has("20009") {
		sel = append(sel, "[20009]")
	} else {
		sel = append(sel, "''")
	}
	rows, err := db.Query("SELECT " + strings.Join(sel, ", ") + " FROM [profile_info_v6]")
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var uid, nick, remark sql.NullString
		var uin sql.NullInt64
		if err := rows.Scan(&uid, &uin, &nick, &remark); err != nil {
			continue
		}
		disp := pickDisplay(remark.String, nick.String)
		if disp == "" {
			continue
		}
		if u := strings.TrimSpace(uid.String); u != "" {
			nb.byUID[u] = disp
		}
		if uin.Valid && uin.Int64 != 0 {
			nb.byUIN[strconv.FormatInt(uin.Int64, 10)] = disp
		}
	}
}

// loadGroups 从 group_detail_info_ver1（或 group_list）读取群名（60007）与群备注（60026）。
func loadGroups(db *sql.DB, nb *nameBook) {
	for _, table := range []string{"group_detail_info_ver1", "group_list"} {
		if !tableExists(db, table) {
			continue
		}
		cols, err := tableColumns(db, table)
		if err != nil {
			continue
		}
		has := func(n string) bool { _, ok := cols[n]; return ok }
		if !has("60001") || !has("60007") {
			continue
		}
		sel := []string{"[60001]", "[60007]"}
		if has("60026") {
			sel = append(sel, "[60026]")
		} else {
			sel = append(sel, "''")
		}
		rows, err := db.Query("SELECT " + strings.Join(sel, ", ") + " FROM " + quoteIdent(table))
		if err != nil {
			continue
		}
		for rows.Next() {
			var code sql.NullInt64
			var name, remark sql.NullString
			if err := rows.Scan(&code, &name, &remark); err != nil {
				continue
			}
			if !code.Valid || code.Int64 == 0 {
				continue
			}
			key := strconv.FormatInt(code.Int64, 10)
			if _, exists := nb.groups[key]; exists {
				continue
			}
			if disp := pickDisplay(remark.String, name.String); disp != "" {
				nb.groups[key] = disp
			}
		}
		rows.Close()
	}
	loadGroupMembers(db, nb)
}

func pickDisplay(preferred, fallback string) string {
	if v := strings.TrimSpace(preferred); v != "" {
		return v
	}
	return strings.TrimSpace(fallback)
}

// loadGroupMembers 从 group_member3 读取群成员昵称与群名片（64003 优先，20002 兜底）。
func loadGroupMembers(db *sql.DB, nb *nameBook) {
	if !tableExists(db, "group_member3") {
		return
	}
	cols, err := tableColumns(db, "group_member3")
	if err != nil {
		return
	}
	has := func(n string) bool { _, ok := cols[n]; return ok }
	if !has("60001") || !has("1000") {
		return
	}
	sel := []string{"[60001]", "[1000]"}
	col := func(name string) string {
		if has(name) {
			return "[" + name + "]"
		}
		return "''"
	}
	sel = append(sel, col("1002"), col("64003"), col("20002"), col("64016"))
	rows, err := db.Query("SELECT " + strings.Join(sel, ", ") + " FROM [group_member3]")
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var code sql.NullInt64
		var uid, card, nick, leftRaw sql.NullString
		var uin sql.NullInt64
		if err := rows.Scan(&code, &uid, &uin, &card, &nick, &leftRaw); err != nil {
			continue
		}
		if !code.Valid || code.Int64 == 0 {
			continue
		}
		gid := strconv.FormatInt(code.Int64, 10)
		disp := pickDisplay(card.String, nick.String)
		if disp == "" {
			continue
		}
		if u := strings.TrimSpace(uid.String); u != "" {
			nb.cards[gid+"|"+u] = disp
			if _, ok := nb.byUID[u]; !ok {
				nb.byUID[u] = disp
			}
		}
		if uin.Valid && uin.Int64 != 0 {
			nb.cards[gid+"|"+strconv.FormatInt(uin.Int64, 10)] = disp
			if _, ok := nb.byUIN[strconv.FormatInt(uin.Int64, 10)]; !ok {
				nb.byUIN[strconv.FormatInt(uin.Int64, 10)] = disp
			}
		}
	}
}