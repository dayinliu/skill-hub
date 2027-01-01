// Package store 封装 SQLite 存储层（WAL；表结构见 docs/03-架构设计.md §3）。
package store

import (
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

type Store struct {
	DB      *sql.DB
	DataDir string
}

// Open 打开（必要时初始化）数据库，dataDir 下为 app.db 与 packages/repos 目录。
func Open(dataDir string) (*Store, error) {
	for _, d := range []string{dataDir, filepath.Join(dataDir, "packages"), filepath.Join(dataDir, "repos")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", d, err)
		}
	}
	dbPath := filepath.Join(dataDir, "app.db")
	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	// 单机低并发场景：单连接串行化，规避 SQLITE_BUSY；WAL 提升读并发下的快照一致性。
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA foreign_keys=ON",
		"PRAGMA synchronous=NORMAL",
	} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close() // 失败路径释放连接
			return nil, fmt.Errorf("pragma %q: %w", pragma, err)
		}
	}
	s := &Store{DB: db, DataDir: dataDir}
	if err := s.migrate(); err != nil {
		_ = db.Close() // 迁移失败路径补关连接（架构评审建议 #10）
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.DB.Close() }

func (s *Store) migrate() error {
	if _, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return err
	}
	var v int
	row := s.DB.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_version`)
	if err := row.Scan(&v); err != nil {
		return err
	}
	switch {
	case v < 1:
		if err := s.migrateV1(); err != nil {
			return err
		}
		fallthrough
	case v < 2:
		if err := s.migrateV2(); err != nil {
			return err
		}
		fallthrough
	case v < 3:
		if err := s.migrateV3(v >= 1); err != nil {
			return err
		}
	}
	return nil
}

// migrateV3：收藏与评分（AC2）。事务内建 favorites、ratings——用户和技能联合主键、
// 外键级联删除、技能索引、UTC 时间与 1–5 评分 CHECK 约束。升级前备份整库快照
// （backup=true 仅对 V1/V2 存量库生效）；重开幂等；旧版本应用回退时新表被忽略不受影响。
func (s *Store) migrateV3(backup bool) error {
	if backup {
		if err := s.backupDB("app.db.pre-v3.bak"); err != nil {
			return fmt.Errorf("backup before v3: %w", err)
		}
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	ddl := []string{
		`CREATE TABLE favorites (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			skill_id INTEGER NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			PRIMARY KEY (user_id, skill_id)
		)`,
		`CREATE INDEX idx_favorites_skill ON favorites(skill_id)`,
		`CREATE TABLE ratings (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			skill_id INTEGER NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
			score INTEGER NOT NULL CHECK (score BETWEEN 1 AND 5),
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY (user_id, skill_id)
		)`,
		`CREATE INDEX idx_ratings_skill ON ratings(skill_id)`,
		`CREATE INDEX idx_ratings_skill_updated ON ratings(skill_id, updated_at)`,
	}
	for _, stmt := range ddl {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("exec %q: %w", truncate(stmt, 60), err)
		}
	}
	if _, err := tx.Exec(`INSERT INTO schema_version(version) VALUES (3)`); err != nil {
		return err
	}
	return tx.Commit()
}

// backupDB 用 VACUUM INTO 生成一致性整库快照到 dataDir；备份已存在则跳过（重开幂等）。
func (s *Store) backupDB(name string) error {
	dst := filepath.Join(s.DataDir, name)
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	if _, err := s.DB.Exec(`VACUUM INTO ?`, dst); err != nil {
		// VACUUM INTO 不可用（老 SQLite/驱动差异）→ 退回 checkpoint 后文件拷贝
		if _, cerr := s.DB.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); cerr != nil {
			return fmt.Errorf("checkpoint: %w (vacuum-into: %v)", cerr, err)
		}
		return copyFile(filepath.Join(s.DataDir, "app.db"), dst)
	}
	return nil
}

// copyFile 原子落盘拷贝（m8）：先写 dst+".tmp" 再 Rename——中途失败不残留半截
// 目标文件（否则下次 backupDB 的 os.Stat 会误判备份已存在而跳过）。
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// migrateV2：users 增加 disabled（管理后台禁用账号，登录时拒绝）。
func (s *Store) migrateV2() error {
	ddl := []string{
		`ALTER TABLE users ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0`,
		`CREATE INDEX IF NOT EXISTS idx_skills_owner ON skills(owner_id)`,
	}
	for _, stmt := range ddl {
		if _, err := s.DB.Exec(stmt); err != nil {
			return fmt.Errorf("exec %q: %w", truncate(stmt, 60), err)
		}
	}
	_, err := s.DB.Exec(`INSERT INTO schema_version(version) VALUES (2)`)
	return err
}

func (s *Store) migrateV1() error {
	ddl := []string{
		`CREATE TABLE users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL,
			role TEXT NOT NULL DEFAULT 'user',
			created_at TEXT NOT NULL
		)`,
		`CREATE TABLE sessions (
			token_hash TEXT PRIMARY KEY,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			expires_at TEXT NOT NULL,
			last_seen_at TEXT NOT NULL
		)`,
		`CREATE TABLE tokens (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			token_hash TEXT NOT NULL UNIQUE,
			created_at TEXT NOT NULL,
			last_used_at TEXT,
			revoked_at TEXT
		)`,
		`CREATE TABLE categories (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			slug TEXT NOT NULL UNIQUE,
			name TEXT NOT NULL
		)`,
		`CREATE TABLE tags (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE
		)`,
		`CREATE TABLE skills (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			owner_id INTEGER NOT NULL REFERENCES users(id),
			name TEXT NOT NULL,
			display_name TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			category_id INTEGER REFERENCES categories(id),
			visibility TEXT NOT NULL DEFAULT 'public',
			latest_version_id INTEGER,
			download_count INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			deleted_at TEXT,
			UNIQUE(owner_id, name)
		)`,
		`CREATE TABLE skill_versions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			skill_id INTEGER NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
			version TEXT NOT NULL,
			changelog TEXT NOT NULL DEFAULT '',
			size_bytes INTEGER NOT NULL DEFAULT 0,
			sha256 TEXT NOT NULL DEFAULT '',
			pkg_path TEXT NOT NULL,
			tree_path TEXT NOT NULL,
			flags TEXT NOT NULL DEFAULT '[]',
			frontmatter TEXT NOT NULL DEFAULT '{}',
			is_rollback_of INTEGER,
			created_by INTEGER NOT NULL,
			created_at TEXT NOT NULL,
			UNIQUE(skill_id, version)
		)`,
		`CREATE TABLE skill_tags (
			skill_id INTEGER NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
			tag_id INTEGER NOT NULL REFERENCES tags(id),
			PRIMARY KEY (skill_id, tag_id)
		)`,
		`CREATE TABLE downloads (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			skill_id INTEGER NOT NULL,
			version_id INTEGER,
			user_id INTEGER,
			ip_hash TEXT NOT NULL,
			source TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX idx_downloads_skill_time ON downloads(skill_id, created_at)`,
		// 标准内容型 FTS5 表（trigram 分词：3 字符滑窗，天然支持中文子串；rowid=skills.id）
		`CREATE VIRTUAL TABLE skills_fts USING fts5(name, display_name, description, tags, readme)`,
	}
	for _, stmt := range ddl {
		if _, err := s.DB.Exec(stmt); err != nil {
			return fmt.Errorf("exec %q: %w", truncate(stmt, 60), err)
		}
	}
	if _, err := s.DB.Exec(`INSERT INTO schema_version(version) VALUES (1)`); err != nil {
		return err
	}
	// 预置分类（02-原型设计 P1）
	cats := [][2]string{{"dev", "开发"}, {"ops", "运维"}, {"docs", "文档"}, {"test", "测试"}, {"data", "数据"}, {"misc", "其他"}}
	for _, c := range cats {
		if _, err := s.DB.Exec(`INSERT OR IGNORE INTO categories(slug, name) VALUES (?, ?)`, c[0], c[1]); err != nil {
			return err
		}
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
