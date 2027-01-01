package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"skillhub/internal/model"
)

// ---------------------------------------------------------------- skill 查询

type SkillFilter struct {
	Query     string
	Category  string
	Tags      []string
	Sort      string // latest | downloads | updated
	Page      int
	Size      int
	OwnerID   int64  // >0 时只看该 owner（我的技能）
	OwnerName string // 按作者名过滤（可选）
}

// skillCols 技能行 18 列：基础列 + favorite_count/rating_count/rating_avg（AC2）。
const skillCols = `
SELECT sk.id, sk.owner_id, u.username, sk.name, COALESCE(sk.display_name,''),
       COALESCE(sk.description,''), COALESCE(c.name,''), COALESCE(c.slug,''), sk.visibility,
       COALESCE(lv.version,''), sk.download_count,
       (SELECT COUNT(*) FROM skill_versions v WHERE v.skill_id=sk.id),
       sk.created_at, sk.updated_at, COALESCE(sk.deleted_at,''),
       (SELECT COUNT(*) FROM favorites f WHERE f.skill_id=sk.id),
       (SELECT COUNT(*) FROM ratings r WHERE r.skill_id=sk.id),
       (SELECT AVG(r.score) FROM ratings r WHERE r.skill_id=sk.id)`

const skillSelect = skillCols + `
FROM skills sk
JOIN users u ON u.id = sk.owner_id
LEFT JOIN categories c ON c.id = sk.category_id
LEFT JOIN skill_versions lv ON lv.id = sk.latest_version_id
`

func scanSkill(row interface{ Scan(...any) error }) (*model.Skill, error) {
	s := &model.Skill{}
	var created, updated, deleted string
	var ratingAvg sql.NullFloat64
	err := row.Scan(&s.ID, &s.OwnerID, &s.Owner, &s.Name, &s.DisplayName,
		&s.Description, &s.Category, &s.CategorySlug, &s.Visibility,
		&s.LatestVersion, &s.DownloadCount, &s.VersionCount,
		&created, &updated, &deleted,
		&s.FavoriteCount, &s.RatingCount, &ratingAvg)
	if err != nil {
		return nil, err
	}
	if ratingAvg.Valid {
		v := ratingAvg.Float64
		s.RatingAvg = &v
	}
	s.CreatedAt = parseTime(created)
	s.UpdatedAt = parseTime(updated)
	if deleted != "" {
		t := parseTime(deleted)
		s.DeletedAt = &t
	}
	s.Tags = []string{}
	return s, nil
}

func (s *Store) listSkills(where []string, args []any, f SkillFilter) ([]*model.Skill, int64, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Size < 1 || f.Size > 100 {
		f.Size = 20
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = "WHERE " + strings.Join(where, " AND ")
	}
	var total int64
	if err := s.DB.QueryRow(
		`SELECT COUNT(*) FROM skills sk JOIN users u ON u.id=sk.owner_id
		 LEFT JOIN categories c ON c.id=sk.category_id `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := "sk.created_at DESC"
	switch f.Sort {
	case "downloads":
		order = "sk.download_count DESC, sk.created_at DESC"
	case "updated":
		order = "sk.updated_at DESC, sk.created_at DESC"
	}
	q := skillSelect + whereSQL + " ORDER BY " + order + " LIMIT ? OFFSET ?"
	rows, err := s.DB.Query(q, append(args, f.Size, (f.Page-1)*f.Size)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []*model.Skill{}
	for rows.Next() {
		sk, err := scanSkill(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, sk)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := s.attachTags(out); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func (s *Store) attachTags(skills []*model.Skill) error {
	if len(skills) == 0 {
		return nil
	}
	ids := make([]string, 0, len(skills))
	for _, sk := range skills {
		ids = append(ids, fmt.Sprint(sk.ID))
	}
	in := strings.Join(ids, ",")
	rows, err := s.DB.Query(`SELECT st.skill_id, t.name FROM skill_tags st JOIN tags t ON t.id=st.tag_id WHERE st.skill_id IN (` + in + `) ORDER BY t.name`)
	if err != nil {
		return err
	}
	defer rows.Close()
	m := map[int64][]string{}
	for rows.Next() {
		var sid int64
		var name string
		if err := rows.Scan(&sid, &name); err != nil {
			return err
		}
		m[sid] = append(m[sid], name)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, sk := range skills {
		if v, ok := m[sk.ID]; ok {
			sk.Tags = v
		}
	}
	return nil
}

// ListSkills 公开目录检索（可见性=public）。
func (s *Store) ListSkills(f SkillFilter) ([]*model.Skill, int64, error) {
	where := []string{"sk.deleted_at IS NULL", `sk.visibility='public'`}
	var args []any
	if f.Query != "" {
		w, a, err := s.searchWhere(f.Query)
		if err != nil {
			return nil, 0, err
		}
		where = append(where, w)
		args = append(args, a...)
	}
	if f.Category != "" {
		where = append(where, `c.slug = ?`)
		args = append(args, f.Category)
	}
	for _, t := range f.Tags {
		where = append(where, `sk.id IN (SELECT st.skill_id FROM skill_tags st JOIN tags tg ON tg.id=st.tag_id WHERE tg.name = ?)`)
		args = append(args, normalizeTag(t))
	}
	if f.OwnerName != "" {
		where = append(where, `u.username = ?`)
		args = append(args, f.OwnerName)
	}
	return s.listSkills(where, args, f)
}

// ListMySkills 个人管理列表（含私有；不含软删）。
func (s *Store) ListMySkills(ownerID int64, f SkillFilter) ([]*model.Skill, int64, error) {
	where := []string{"sk.deleted_at IS NULL", "sk.owner_id = ?"}
	args := []any{ownerID}
	if f.Query != "" {
		w, a, err := s.searchWhere(f.Query)
		if err != nil {
			return nil, 0, err
		}
		where = append(where, w)
		args = append(args, a...)
	}
	return s.listSkills(where, args, f)
}

// searchWhere 关键字检索：优先 FTS5 trigram；无结果降级 LIKE（02-原型设计 F3、03 §4.4）。
func (s *Store) searchWhere(query string) (string, []any, error) {
	match := ftsSanitize(query)
	if match != "" {
		var n int64
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM skills_fts WHERE skills_fts MATCH ?`, match).Scan(&n); err == nil && n > 0 {
			return `sk.id IN (SELECT rowid FROM skills_fts WHERE skills_fts MATCH ?)`, []any{match}, nil
		}
	}
	like := "%" + strings.ReplaceAll(query, "%", "") + "%"
	return `(sk.name LIKE ? OR sk.display_name LIKE ? OR sk.description LIKE ?)`,
		[]any{like, like, like}, nil
}

// ftsSanitize 把用户输入转成安全的 FTS5 MATCH 表达式（每词加引号，隐式 AND）。
func ftsSanitize(q string) string {
	fields := strings.Fields(q)
	var quoted []string
	for _, f := range fields {
		f = strings.ReplaceAll(f, `"`, "")
		if f == "" {
			continue
		}
		quoted = append(quoted, `"`+f+`"`)
	}
	return strings.Join(quoted, " ")
}

func (s *Store) GetSkillByID(id int64) (*model.Skill, error) {
	row := s.DB.QueryRow(skillSelect+`WHERE sk.id=?`, id)
	sk, err := scanSkill(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := s.attachTags([]*model.Skill{sk}); err != nil {
		return nil, err
	}
	return sk, nil
}

// GetSkillByOwnerName 作者名+技能名定位；includeDeleted=false 时排除软删。
func (s *Store) GetSkillByOwnerName(owner, name string, includeDeleted bool) (*model.Skill, error) {
	q := skillSelect + `WHERE u.username=? AND sk.name=?`
	if !includeDeleted {
		q += ` AND sk.deleted_at IS NULL`
	}
	row := s.DB.QueryRow(q, owner, name)
	sk, err := scanSkill(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := s.attachTags([]*model.Skill{sk}); err != nil {
		return nil, err
	}
	return sk, nil
}

func (s *Store) CreateSkill(ownerID int64, name, displayName, description, categorySlug, visibility string) (int64, error) {
	var catID any
	if categorySlug != "" {
		var id int64
		if err := s.DB.QueryRow(`SELECT id FROM categories WHERE slug=?`, categorySlug).Scan(&id); err == nil {
			catID = id
		}
	}
	now := nowStr()
	res, err := s.DB.Exec(`INSERT INTO skills(owner_id, name, display_name, description, category_id, visibility, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?)`, ownerID, name, displayName, description, catID, visibility, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) SkillExists(ownerID int64, name string) (bool, error) {
	var n int64
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM skills WHERE owner_id=? AND name=? AND deleted_at IS NULL`, ownerID, name).Scan(&n)
	return n > 0, err
}

func (s *Store) UpdateSkillMeta(skillID int64, displayName, description, categorySlug, visibility string) error {
	var catID any
	if categorySlug != "" {
		var id int64
		if err := s.DB.QueryRow(`SELECT id FROM categories WHERE slug=?`, categorySlug).Scan(&id); err == nil {
			catID = id
		}
	}
	_, err := s.DB.Exec(`UPDATE skills SET display_name=?, description=?, category_id=?, visibility=?, updated_at=? WHERE id=?`,
		displayName, description, catID, visibility, nowStr(), skillID)
	return err
}

func (s *Store) SoftDeleteSkill(skillID int64) error {
	_, err := s.DB.Exec(`UPDATE skills SET deleted_at=? WHERE id=?`, nowStr(), skillID)
	return err
}

func (s *Store) SetSkillTags(skillID int64, names []string) error {
	ids, err := s.EnsureTags(names)
	if err != nil {
		return err
	}
	if _, err := s.DB.Exec(`DELETE FROM skill_tags WHERE skill_id=?`, skillID); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := s.DB.Exec(`INSERT OR IGNORE INTO skill_tags(skill_id, tag_id) VALUES (?,?)`, skillID, id); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- 版本

func (s *Store) CreateVersion(v *model.SkillVersion, readme string, tagNames []string) (int64, error) {
	flagsJSON, _ := json.Marshal(v.Flags)
	fmJSON, _ := json.Marshal(v.Frontmatter)
	var rollbackOf any
	if v.IsRollbackOf != nil {
		rollbackOf = *v.IsRollbackOf
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`INSERT INTO skill_versions(skill_id, version, changelog, size_bytes, sha256, pkg_path, tree_path, flags, frontmatter, is_rollback_of, created_by, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		v.SkillID, v.Version, v.Changelog, v.SizeBytes, v.SHA256, v.PkgPath, v.TreePath,
		string(flagsJSON), string(fmJSON), rollbackOf, v.CreatedBy, nowStr())
	if err != nil {
		return 0, err
	}
	vid, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`UPDATE skills SET latest_version_id=?, updated_at=? WHERE id=?`, vid, nowStr(), v.SkillID); err != nil {
		return 0, err
	}
	// frontmatter 里的 description 变化同步到 skills（在线编辑场景）
	if v.Frontmatter != nil {
		if d, ok := v.Frontmatter["description"].(string); ok && d != "" {
			if _, err := tx.Exec(`UPDATE skills SET description=? WHERE id=?`, d, v.SkillID); err != nil {
				return 0, err
			}
		}
	}
	if err := s.setSkillTagsTx(tx, v.SkillID, tagNames); err != nil {
		return 0, err
	}
	if err := s.updateFTSTx(tx, v.SkillID, readme); err != nil {
		return 0, err
	}
	return vid, tx.Commit()
}

func (s *Store) setSkillTagsTx(tx *sql.Tx, skillID int64, names []string) error {
	if _, err := tx.Exec(`DELETE FROM skill_tags WHERE skill_id=?`, skillID); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, raw := range names {
		name := normalizeTag(raw)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if _, err := tx.Exec(`INSERT OR IGNORE INTO tags(name) VALUES (?)`, name); err != nil {
			return err
		}
		var id int64
		if err := tx.QueryRow(`SELECT id FROM tags WHERE name=?`, name).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO skill_tags(skill_id, tag_id) VALUES (?,?)`, skillID, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) updateFTSTx(tx *sql.Tx, skillID int64, readme string) error {
	var name, display, desc string
	var tagsCSV string
	err := tx.QueryRow(`SELECT sk.name, COALESCE(sk.display_name,''), COALESCE(sk.description,'') FROM skills sk WHERE sk.id=?`, skillID).
		Scan(&name, &display, &desc)
	if err != nil {
		return err
	}
	tagRows, err := tx.Query(`SELECT t.name FROM skill_tags st JOIN tags t ON t.id=st.tag_id WHERE st.skill_id=?`, skillID)
	if err != nil {
		return err
	}
	var tags []string
	for tagRows.Next() {
		var n string
		if err := tagRows.Scan(&n); err != nil {
			tagRows.Close()
			return err
		}
		tags = append(tags, n)
	}
	tagRows.Close()
	tagsCSV = strings.Join(tags, " ")
	if _, err := tx.Exec(`DELETE FROM skills_fts WHERE rowid=?`, skillID); err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO skills_fts(rowid, name, display_name, description, tags, readme) VALUES (?,?,?,?,?,?)`,
		skillID, name, display, desc, tagsCSV, truncate(readme, 8192))
	return err
}

func (s *Store) ListVersions(skillID int64) ([]*model.SkillVersion, error) {
	rows, err := s.DB.Query(`SELECT id, version, changelog, size_bytes, sha256, pkg_path, tree_path, flags, frontmatter, is_rollback_of, created_by, created_at
		FROM skill_versions WHERE skill_id=? ORDER BY id DESC`, skillID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	vs, err := scanVersions(rows)
	if err != nil {
		return nil, err
	}
	s.resolveRollbackOfVersions(skillID, vs)
	return vs, nil
}

func (s *Store) GetVersionByID(id int64) (*model.SkillVersion, error) {
	v := &model.SkillVersion{}
	var flagsJSON, fmJSON string
	var rollbackOf sql.NullInt64
	var created string
	err := s.DB.QueryRow(`SELECT id, version, changelog, size_bytes, sha256, pkg_path, tree_path, flags, frontmatter, is_rollback_of, created_by, created_at
		FROM skill_versions WHERE id=?`, id).
		Scan(&v.ID, &v.Version, &v.Changelog, &v.SizeBytes, &v.SHA256, &v.PkgPath, &v.TreePath,
			&flagsJSON, &fmJSON, &rollbackOf, &v.CreatedBy, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	finalizeVersion(v, flagsJSON, fmJSON, rollbackOf, created)
	if v.IsRollbackOf != nil {
		var ver string
		// 与 resolveRollbackOfVersions 保持一致：仅解析同技能内的回滚目标
		if err := s.DB.QueryRow(`SELECT version FROM skill_versions WHERE id=? AND skill_id=(SELECT skill_id FROM skill_versions WHERE id=?)`,
			*v.IsRollbackOf, v.ID).Scan(&ver); err == nil {
			v.RollbackOfVersion = ver
		}
	}
	return v, nil
}

func (s *Store) GetVersion(skillID int64, version string) (*model.SkillVersion, error) {
	rows, err := s.DB.Query(`SELECT id, version, changelog, size_bytes, sha256, pkg_path, tree_path, flags, frontmatter, is_rollback_of, created_by, created_at
		FROM skill_versions WHERE skill_id=? AND version=?`, skillID, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	vs, err := scanVersions(rows)
	if err != nil {
		return nil, err
	}
	if len(vs) == 0 {
		return nil, ErrNotFound
	}
	s.resolveRollbackOfVersions(skillID, vs)
	return vs[0], nil
}

func scanVersions(rows *sql.Rows) ([]*model.SkillVersion, error) {
	out := []*model.SkillVersion{}
	for rows.Next() {
		v := &model.SkillVersion{}
		var flagsJSON, fmJSON string
		var rollbackOf sql.NullInt64
		var created string
		if err := rows.Scan(&v.ID, &v.Version, &v.Changelog, &v.SizeBytes, &v.SHA256, &v.PkgPath, &v.TreePath,
			&flagsJSON, &fmJSON, &rollbackOf, &v.CreatedBy, &created); err != nil {
			return nil, err
		}
		finalizeVersion(v, flagsJSON, fmJSON, rollbackOf, created)
		out = append(out, v)
	}
	return out, rows.Err()
}

func finalizeVersion(v *model.SkillVersion, flagsJSON, fmJSON string, rollbackOf sql.NullInt64, created string) {
	_ = json.Unmarshal([]byte(flagsJSON), &v.Flags)
	_ = json.Unmarshal([]byte(fmJSON), &v.Frontmatter)
	if v.Flags == nil {
		v.Flags = []string{}
	}
	if rollbackOf.Valid {
		id := rollbackOf.Int64
		v.IsRollbackOf = &id
	}
	v.CreatedAt = parseTime(created)
}

// resolveRollbackOfVersions 把 is_rollback_of 指向的版本行 ID 批量解析成对应版本号，
// 供前端直接展示「回滚至 vX.Y.Z」。回滚目标与当前版本属于同一技能，故按 skill_id 过滤。
// 目标版本缺失（异常数据）时 RollbackOfVersion 留空，不影响接口返回。
func (s *Store) resolveRollbackOfVersions(skillID int64, vs []*model.SkillVersion) {
	seen := map[int64]bool{}
	var ids []any
	for _, v := range vs {
		if v.IsRollbackOf == nil || seen[*v.IsRollbackOf] {
			continue
		}
		seen[*v.IsRollbackOf] = true
		ids = append(ids, *v.IsRollbackOf)
	}
	if len(ids) == 0 {
		return
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := append([]any{skillID}, ids...)
	rows, err := s.DB.Query(`SELECT id, version FROM skill_versions WHERE skill_id=? AND id IN (`+placeholders+`)`, args...)
	if err != nil {
		return
	}
	defer rows.Close()
	idVer := map[int64]string{}
	for rows.Next() {
		var id int64
		var ver string
		if err := rows.Scan(&id, &ver); err != nil {
			return
		}
		idVer[id] = ver
	}
	for _, v := range vs {
		if v.IsRollbackOf == nil {
			continue
		}
		if ver, ok := idVer[*v.IsRollbackOf]; ok {
			v.RollbackOfVersion = ver
		}
	}
}

// ---------------------------------------------------------------- 下载统计

// RecordDownload 记录下载并计数；同 IP+技能 1 小时内去重（03-架构设计 §4.5）。返回是否实际计数。
func (s *Store) RecordDownload(skillID, versionID int64, userID *int64, ipHash, source string) (bool, error) {
	oneHourAgo := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	var dup int
	err := s.DB.QueryRow(`SELECT 1 FROM downloads WHERE skill_id=? AND ip_hash=? AND created_at > ? LIMIT 1`,
		skillID, ipHash, oneHourAgo).Scan(&dup)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if dup == 1 {
		return false, nil // 去重窗口内：不计数但仍服务文件
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO downloads(skill_id, version_id, user_id, ip_hash, source, created_at) VALUES (?,?,?,?,?,?)`,
		skillID, versionID, userID, ipHash, source, nowStr()); err != nil {
		return false, err
	}
	if _, err := tx.Exec(`UPDATE skills SET download_count=download_count+1 WHERE id=?`, skillID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

type DayCount struct {
	Date  string `json:"date"`
	Count int64  `json:"count"`
}

type VersionCount struct {
	Version string `json:"version"`
	Count   int64  `json:"count"`
}

func (s *Store) StatsFor(skillID int64) (total int64, last30 []DayCount, byVersion []VersionCount, err error) {
	err = s.DB.QueryRow(`SELECT download_count FROM skills WHERE id=?`, skillID).Scan(&total)
	if err != nil {
		return
	}
	since := time.Now().UTC().AddDate(0, 0, -29).Format("2006-01-02")
	rows, e := s.DB.Query(`SELECT substr(created_at,1,10) d, COUNT(*) c FROM downloads
		WHERE skill_id=? AND created_at >= ? GROUP BY d ORDER BY d`, skillID, since)
	if e != nil {
		err = e
		return
	}
	defer rows.Close()
	for rows.Next() {
		var dc DayCount
		if err = rows.Scan(&dc.Date, &dc.Count); err != nil {
			return
		}
		last30 = append(last30, dc)
	}
	err = rows.Err()
	if err != nil {
		return
	}
	rows2, e := s.DB.Query(`SELECT COALESCE(lv.version,'?'), COUNT(*) c FROM downloads d
		JOIN skill_versions lv ON lv.id=d.version_id WHERE d.skill_id=? GROUP BY lv.version ORDER BY c DESC`, skillID)
	if e != nil {
		err = e
		return
	}
	defer rows2.Close()
	for rows2.Next() {
		var vc VersionCount
		if err = rows2.Scan(&vc.Version, &vc.Count); err != nil {
			return
		}
		byVersion = append(byVersion, vc)
	}
	err = rows2.Err()
	return
}

// RefreshSkillFTS 元数据（display_name/description/tags）变更后同步刷新 skills_fts
// 索引（M7）：保留 FTS 行中已入库的 readme 正文，仅按当前元数据重写名称/简介/标签列。
func (s *Store) RefreshSkillFTS(skillID int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var readme string
	// 无 FTS 行（异常数据）时按空正文处理，仍以当前元数据建行
	_ = tx.QueryRow(`SELECT COALESCE((SELECT readme FROM skills_fts WHERE rowid=?),'')`, skillID).Scan(&readme)
	if err := s.updateFTSTx(tx, skillID, readme); err != nil {
		return err
	}
	return tx.Commit()
}

// ListPublicLatestTrees 全库打包/全库 git 汇总库数据源（仅公开技能）。
func (s *Store) ListPublicLatestTrees() ([]HubEntry, error) {
	rows, err := s.DB.Query(`SELECT u.username, sk.name, lv.version, lv.tree_path
		FROM skills sk
		JOIN users u ON u.id=sk.owner_id
		JOIN skill_versions lv ON lv.id=sk.latest_version_id
		WHERE sk.deleted_at IS NULL AND sk.visibility='public' ORDER BY u.username, sk.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HubEntry
	for rows.Next() {
		var e HubEntry
		if err := rows.Scan(&e.Owner, &e.Name, &e.Version, &e.TreePath); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

type HubEntry struct {
	Owner    string
	Name     string
	Version  string
	TreePath string
}

// ListAllLatestTrees 含私有（服务器内部用：单包 git 库不涉及可见性，网关层已鉴权）。
func (s *Store) CountDownloadsSince(skillID int64, since time.Time) (int64, error) {
	var n int64
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM downloads WHERE skill_id=? AND created_at > ?`,
		skillID, since.UTC().Format(time.RFC3339)).Scan(&n)
	return n, err
}
