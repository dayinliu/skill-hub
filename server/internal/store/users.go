package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"skillhub/internal/model"
)

var ErrNotFound = errors.New("not found")

func nowStr() string { return time.Now().UTC().Format(time.RFC3339) }

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func parseTimePtr(s *string) *time.Time {
	if s == nil || *s == "" {
		return nil
	}
	t := parseTime(*s)
	return &t
}

// ---------------------------------------------------------------- users

func (s *Store) CountUsers() (int64, error) {
	var n int64
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) CreateUser(username, passwordHash string) (*model.User, error) {
	// 注册一律普通 user：管理员仅由启动时环境同步（EnsureBootstrapAdmin）收敛，
	// 注册路径永不提权（docs/03-架构设计.md §8；AC1「新库和并发注册只产生 user，
	// 未配置不赋权」）。并发同名注册由 username UNIQUE 约束仲裁，败者得错误。
	res, err := s.DB.Exec(`INSERT INTO users(username, password_hash, role, created_at) VALUES (?,?, 'user', ?)`,
		username, passwordHash, nowStr())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetUserByID(id)
}

func (s *Store) GetUserByUsername(username string) (*model.User, error) {
	u := &model.User{}
	var created string
	err := s.DB.QueryRow(`SELECT id, username, password_hash, role, disabled, created_at FROM users WHERE username=?`, username).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.Disabled, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.CreatedAt = parseTime(created)
	return u, nil
}

func (s *Store) GetUserByID(id int64) (*model.User, error) {
	u := &model.User{}
	var created string
	err := s.DB.QueryRow(`SELECT id, username, password_hash, role, disabled, created_at FROM users WHERE id=?`, id).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.Disabled, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.CreatedAt = parseTime(created)
	return u, nil
}

// ---------------------------------------------------------------- sessions

func (s *Store) CreateSession(tokenHash string, userID int64, ttl time.Duration) error {
	now := time.Now().UTC()
	_, err := s.DB.Exec(`INSERT INTO sessions(token_hash, user_id, created_at, expires_at, last_seen_at) VALUES (?,?,?,?,?)`,
		tokenHash, userID, now.Format(time.RFC3339), now.Add(ttl).Format(time.RFC3339), now.Format(time.RFC3339))
	return err
}

// GetSession 命中未过期会话则滑动续期并返回 user_id。
func (s *Store) GetSession(tokenHash string, ttl time.Duration) (int64, error) {
	var userID int64
	var expires, lastSeen string
	err := s.DB.QueryRow(`SELECT user_id, expires_at, last_seen_at FROM sessions WHERE token_hash=?`, tokenHash).
		Scan(&userID, &expires, &lastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if parseTime(expires).Before(time.Now().UTC()) {
		_, _ = s.DB.Exec(`DELETE FROM sessions WHERE token_hash=?`, tokenHash)
		return 0, ErrNotFound
	}
	now := time.Now().UTC()
	// 滑动续期只延长不缩短：默认 12h 会话照常滑动；30 天「记住我」会话
	// 不会被 authAny/optionalSession 传入的默认窗口缩水（两者的 ttl 不同）。
	newExp := now.Add(ttl)
	if cur := parseTime(expires); cur.After(newExp) {
		newExp = cur
	}
	_, _ = s.DB.Exec(`UPDATE sessions SET last_seen_at=?, expires_at=? WHERE token_hash=?`,
		now.Format(time.RFC3339), newExp.Format(time.RFC3339), tokenHash)
	return userID, nil
}

func (s *Store) DeleteSession(tokenHash string) error {
	_, err := s.DB.Exec(`DELETE FROM sessions WHERE token_hash=?`, tokenHash)
	return err
}

// ---------------------------------------------------------------- tokens (PAT)

func (s *Store) CreateToken(userID int64, name, tokenHash string) (*model.Token, error) {
	res, err := s.DB.Exec(`INSERT INTO tokens(user_id, name, token_hash, created_at) VALUES (?,?,?,?)`,
		userID, name, tokenHash, nowStr())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetTokenByID(id, userID)
}

func (s *Store) GetTokenByID(id, userID int64) (*model.Token, error) {
	t := &model.Token{}
	var created, lastUsed, revoked sql.NullString
	err := s.DB.QueryRow(`SELECT id, user_id, name, created_at, last_used_at, revoked_at FROM tokens WHERE id=? AND user_id=?`, id, userID).
		Scan(&t.ID, &t.UserID, &t.Name, &created, &lastUsed, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.CreatedAt = parseTime(created.String)
	t.LastUsedAt = parseTimePtr(nullStrPtr(lastUsed))
	t.RevokedAt = parseTimePtr(nullStrPtr(revoked))
	return t, nil
}

func nullStrPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	return &v.String
}

func (s *Store) ListTokensByUser(userID int64) ([]*model.Token, error) {
	rows, err := s.DB.Query(`SELECT id, user_id, name, created_at, last_used_at, revoked_at FROM tokens WHERE user_id=? AND revoked_at IS NULL ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Token
	for rows.Next() {
		t := &model.Token{}
		var created, lastUsed, revoked sql.NullString
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &created, &lastUsed, &revoked); err != nil {
			return nil, err
		}
		t.CreatedAt = parseTime(created.String)
		t.LastUsedAt = parseTimePtr(nullStrPtr(lastUsed))
		t.RevokedAt = parseTimePtr(nullStrPtr(revoked))
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) RevokeToken(id, userID int64) error {
	res, err := s.DB.Exec(`UPDATE tokens SET revoked_at=? WHERE id=? AND user_id=? AND revoked_at IS NULL`, nowStr(), id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// VerifyToken 按明文令牌查哈希；命中未吊销令牌且属主未被禁用时返回 userID 并刷新
// last_used_at。禁用账号的 PAT 一律视为无效凭据（AC2「禁用用户拒绝」/D3），
// 与 AdminSetUserDisabled 只清会话不同，这里在读路径上兜底拦截。
func (s *Store) VerifyToken(token string) (int64, error) {
	h := authHash(token)
	var userID int64
	var disabled int
	err := s.DB.QueryRow(`SELECT t.user_id, u.disabled FROM tokens t JOIN users u ON u.id=t.user_id
		WHERE t.token_hash=? AND t.revoked_at IS NULL`, h).Scan(&userID, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if disabled != 0 {
		return 0, ErrNotFound
	}
	_, _ = s.DB.Exec(`UPDATE tokens SET last_used_at=? WHERE token_hash=?`, nowStr(), h)
	return userID, nil
}

// authHash 避免循环依赖：与 internal/auth.HashToken 算法一致（sha256 hex）。
// 测试 TestHashTokenConsistency 保证两处实现一致。
func authHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ---------------------------------------------------------------- categories/tags

func (s *Store) ListCategories() ([]*model.Category, error) {
	rows, err := s.DB.Query(`SELECT id, slug, name FROM categories ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.Category{} // 空结果序列化为 [] 而非 null
	for rows.Next() {
		c := &model.Category{}
		if err := rows.Scan(&c.ID, &c.Slug, &c.Name); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetCategoryBySlug(slug string) (*model.Category, error) {
	c := &model.Category{}
	err := s.DB.QueryRow(`SELECT id, slug, name FROM categories WHERE slug=?`, slug).Scan(&c.ID, &c.Slug, &c.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

func (s *Store) ListTags() ([]*model.Tag, error) {
	rows, err := s.DB.Query(`SELECT id, name FROM tags ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.Tag{} // 空结果序列化为 [] 而非 null
	for rows.Next() {
		t := &model.Tag{}
		if err := rows.Scan(&t.ID, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListPublicTags 公共标签字典：仅统计公开未删除技能使用的标签（AC2/D4/D5）。
// 只挂在私有或已删除技能上的标签不得暴露——按当前数据实时计算，转私/软删立即消失。
func (s *Store) ListPublicTags() ([]*model.Tag, error) {
	rows, err := s.DB.Query(`
		SELECT DISTINCT t.id, t.name FROM tags t
		JOIN skill_tags st ON st.tag_id = t.id
		JOIN skills sk ON sk.id = st.skill_id
		WHERE sk.deleted_at IS NULL AND sk.visibility='public'
		ORDER BY t.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.Tag{} // 空结果序列化为 [] 而非 null
	for rows.Next() {
		t := &model.Tag{}
		if err := rows.Scan(&t.ID, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpdatePasswordHash 自助改密专用（M-1）：仅更新 password_hash 并清空全部会话，
// 不触碰 disabled——与管理员重置的「复位禁用」语义解耦，
// 避免「管理员禁用」与「用户自助改密」并发竞态时意外自解禁。
func (s *Store) UpdatePasswordHash(id int64, passwordHash string) error {
	res, err := s.DB.Exec(`UPDATE users SET password_hash=? WHERE id=?`, passwordHash, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, _ = s.DB.Exec(`DELETE FROM sessions WHERE user_id=?`, id)
	return nil
}

// EnsureTags 归一化（小写、去空白）并确保存在，返回 id 列表（按输入顺序去重）。
func (s *Store) EnsureTags(names []string) ([]int64, error) {
	seen := map[string]bool{}
	var ids []int64
	for _, raw := range names {
		name := normalizeTag(raw)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if _, err := s.DB.Exec(`INSERT OR IGNORE INTO tags(name) VALUES (?)`, name); err != nil {
			return nil, err
		}
		var id int64
		if err := s.DB.QueryRow(`SELECT id FROM tags WHERE name=?`, name).Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func normalizeTag(s string) string {
	// 归一：去空白、转小写（ASCII）、限长 24 rune（按字符数而非字节截断，
	// 避免在多字节 rune 中间截断产生非法 UTF-8）
	out := []rune{}
	for _, r := range s {
		switch {
		case r == ' ' || r == '\t':
			continue
		case r >= 'A' && r <= 'Z':
			r = r + ('a' - 'A')
		}
		out = append(out, r)
	}
	if len(out) > 24 {
		out = out[:24]
	}
	return string(out)
}
