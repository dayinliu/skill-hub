package store

import (
	"database/sql"
	"strings"
	"time"

	"skillhub/internal/model"
)

// ---------------------------------------------------------------- 管理后台（admin）
// 仅由 /api/v1/admin/* 调用；权限判定在 API 层（requireAdmin），此处不做鉴权。

// AdminUserRow 管理后台用户列表行（含聚合统计）。
type AdminUserRow struct {
	ID            int64     `json:"id"`
	Username      string    `json:"username"`
	Role          string    `json:"role"`
	Disabled      bool      `json:"disabled"`
	CreatedAt     time.Time `json:"created_at"`
	SkillCount    int64     `json:"skill_count"`
	DownloadCount int64     `json:"download_count"`
}

// AdminStats 概览统计。
type AdminStats struct {
	Users         int64 `json:"users"`
	Admins        int64 `json:"admins"`
	DisabledUsers int64 `json:"disabled_users"`
	Skills        int64 `json:"skills"`
	PublicSkills  int64 `json:"public_skills"`
	PrivateSkills int64 `json:"private_skills"`
	Versions      int64 `json:"versions"`
	Downloads     int64 `json:"downloads"`
	DiskBytes     int64 `json:"disk_bytes"`
}

func (s *Store) ListUsersAdmin() ([]*AdminUserRow, error) {
	rows, err := s.DB.Query(`
		SELECT u.id, u.username, u.role, u.disabled, u.created_at,
		       (SELECT COUNT(*) FROM skills s WHERE s.owner_id=u.id AND s.deleted_at IS NULL),
		       (SELECT COALESCE(SUM(s.download_count),0) FROM skills s WHERE s.owner_id=u.id AND s.deleted_at IS NULL)
		FROM users u ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AdminUserRow{}
	for rows.Next() {
		r := &AdminUserRow{}
		var created string
		var disabled int
		if err := rows.Scan(&r.ID, &r.Username, &r.Role, &disabled, &created, &r.SkillCount, &r.DownloadCount); err != nil {
			return nil, err
		}
		r.Disabled = disabled != 0
		r.CreatedAt = parseTime(created)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListUsersAdminFiltered 后台用户分页+筛选（AC1：分页筛选相互独立）。q 按用户名模糊匹配。
func (s *Store) ListUsersAdminFiltered(q string, page, size int) ([]*AdminUserRow, int64, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	where := ""
	args := []any{}
	if q != "" {
		where = ` WHERE u.username LIKE ?`
		args = append(args, "%"+strings.ReplaceAll(q, "%", "")+"%")
	}
	var total int64
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM users u`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.Query(`
		SELECT u.id, u.username, u.role, u.disabled, u.created_at,
		       (SELECT COUNT(*) FROM skills s WHERE s.owner_id=u.id AND s.deleted_at IS NULL),
		       (SELECT COALESCE(SUM(s.download_count),0) FROM skills s WHERE s.owner_id=u.id AND s.deleted_at IS NULL)
		FROM users u`+where+` ORDER BY u.id LIMIT ? OFFSET ?`,
		append(args, size, (page-1)*size)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []*AdminUserRow{}
	for rows.Next() {
		r := &AdminUserRow{}
		var created string
		var disabled int
		if err := rows.Scan(&r.ID, &r.Username, &r.Role, &disabled, &created, &r.SkillCount, &r.DownloadCount); err != nil {
			return nil, 0, err
		}
		r.Disabled = disabled != 0
		r.CreatedAt = parseTime(created)
		out = append(out, r)
	}
	return out, total, rows.Err()
}

func (s *Store) AdminStats() (*AdminStats, error) {
	st := &AdminStats{}
	q := []struct {
		dst *int64
		sql string
	}{
		{&st.Users, `SELECT COUNT(*) FROM users`},
		{&st.Admins, `SELECT COUNT(*) FROM users WHERE role='admin'`},
		{&st.DisabledUsers, `SELECT COUNT(*) FROM users WHERE disabled=1`},
		{&st.Skills, `SELECT COUNT(*) FROM skills WHERE deleted_at IS NULL`},
		{&st.PublicSkills, `SELECT COUNT(*) FROM skills WHERE deleted_at IS NULL AND visibility='public'`},
		{&st.PrivateSkills, `SELECT COUNT(*) FROM skills WHERE deleted_at IS NULL AND visibility='private'`},
		{&st.Versions, `SELECT COUNT(*) FROM skill_versions`},
		{&st.Downloads, `SELECT COUNT(*) FROM downloads`},
		{&st.DiskBytes, `SELECT COALESCE(SUM(size_bytes),0) FROM skill_versions`},
	}
	for _, item := range q {
		if err := s.DB.QueryRow(item.sql).Scan(item.dst); err != nil {
			return nil, err
		}
	}
	return st, nil
}

// CountAdmins 用于「不能移除最后一个管理员」保护。
func (s *Store) CountAdmins() (int64, error) {
	var n int64
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE role='admin' AND disabled=0`).Scan(&n)
	return n, err
}

func (s *Store) AdminSetUserRole(id int64, role string) error {
	res, err := s.DB.Exec(`UPDATE users SET role=? WHERE id=?`, role, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) AdminSetUserDisabled(id int64, disabled bool) error {
	v := 0
	if disabled {
		v = 1
	}
	res, err := s.DB.Exec(`UPDATE users SET disabled=? WHERE id=?`, v, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if disabled {
		// 禁用即踢下线：清空会话，已登录端立刻失效
		_, _ = s.DB.Exec(`DELETE FROM sessions WHERE user_id=?`, id)
	}
	return nil
}

func (s *Store) AdminResetPassword(id int64, passwordHash string) error {
	res, err := s.DB.Exec(`UPDATE users SET password_hash=?, disabled=0 WHERE id=?`, passwordHash, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, _ = s.DB.Exec(`DELETE FROM sessions WHERE user_id=?`, id)
	return nil
}

// AdminListSkills 列出全部技能（含私有与已删除），供后台管理。
func (s *Store) AdminListSkills() ([]*model.Skill, error) {
	rows, err := s.DB.Query(`
		SELECT s.id, u.username, s.name, s.display_name, s.description, s.visibility,
		       s.download_count, s.created_at, s.updated_at, s.deleted_at,
		       (SELECT COUNT(*) FROM skill_versions v WHERE v.skill_id=s.id)
		FROM skills s JOIN users u ON s.owner_id=u.id
		ORDER BY s.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.Skill{}
	for rows.Next() {
		sk := &model.Skill{}
		var created, updated string
		var deleted sql.NullString
		if err := rows.Scan(&sk.ID, &sk.Owner, &sk.Name, &sk.DisplayName, &sk.Description, &sk.Visibility,
			&sk.DownloadCount, &created, &updated, &deleted, &sk.VersionCount); err != nil {
			return nil, err
		}
		sk.CreatedAt = parseTime(created)
		sk.UpdatedAt = parseTime(updated)
		sk.DeletedAt = parseTimePtr(nullStrPtr(deleted))
		out = append(out, sk)
	}
	return out, rows.Err()
}

// AdminDeleteSkill 管理员强制删除（软删，保留历史与磁盘资源便于追溯）。
func (s *Store) AdminDeleteSkill(id int64) error {
	return s.SoftDeleteSkill(id)
}

// AdminListSkillsFiltered 后台技能分页+筛选（AC1）。q 匹配技能名/展示名/作者名；
// visibility 空串表示不过滤。
func (s *Store) AdminListSkillsFiltered(q, visibility string, page, size int) ([]*model.Skill, int64, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	where := []string{"1=1"}
	args := []any{}
	if q != "" {
		where = append(where, `(s.name LIKE ? OR s.display_name LIKE ? OR u.username LIKE ?)`)
		like := "%" + strings.ReplaceAll(q, "%", "") + "%"
		args = append(args, like, like, like)
	}
	if visibility != "" {
		where = append(where, `s.visibility=?`)
		args = append(args, visibility)
	}
	whereSQL := " WHERE " + strings.Join(where, " AND ")
	var total int64
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM skills s JOIN users u ON s.owner_id=u.id`+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.Query(`
		SELECT s.id, u.username, s.name, s.display_name, s.description, s.visibility,
		       s.download_count, s.created_at, s.updated_at, s.deleted_at,
		       (SELECT COUNT(*) FROM skill_versions v WHERE v.skill_id=s.id)
		FROM skills s JOIN users u ON s.owner_id=u.id`+whereSQL+` ORDER BY s.id DESC LIMIT ? OFFSET ?`,
		append(args, size, (page-1)*size)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []*model.Skill{}
	for rows.Next() {
		sk := &model.Skill{}
		var created, updated string
		var deleted sql.NullString
		if err := rows.Scan(&sk.ID, &sk.Owner, &sk.Name, &sk.DisplayName, &sk.Description, &sk.Visibility,
			&sk.DownloadCount, &created, &updated, &deleted, &sk.VersionCount); err != nil {
			return nil, 0, err
		}
		sk.CreatedAt = parseTime(created)
		sk.UpdatedAt = parseTime(updated)
		sk.DeletedAt = parseTimePtr(nullStrPtr(deleted))
		out = append(out, sk)
	}
	return out, total, rows.Err()
}

// AdminDeleteUser 硬删用户：先删其技能（版本/标签级联、FTS 同步清理），再删用户。
// 下载记录保留为历史统计（无外键约束）。
func (s *Store) AdminDeleteUser(id int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM skills_fts WHERE rowid IN (SELECT id FROM skills WHERE owner_id=?)`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM skills WHERE owner_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM tokens WHERE user_id=?`, id); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM users WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}
