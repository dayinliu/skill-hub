// Package model 定义 skill-hub 的核心数据结构（与 03-架构设计.md §3 数据模型一一对应）。
package model

import "time"

type User struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"` // user | admin
	Disabled     bool      `json:"disabled"`
	CreatedAt    time.Time `json:"created_at"`
}

type Session struct {
	TokenHash  string
	UserID     int64
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastSeenAt time.Time
}

type Token struct {
	ID         int64      `json:"id"`
	UserID     int64      `json:"user_id"`
	Name       string     `json:"name"`
	TokenHash  string     `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

type Category struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type Tag struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type Skill struct {
	ID            int64      `json:"id"`
	OwnerID       int64      `json:"-"`
	Owner         string     `json:"owner"`
	Name          string     `json:"name"`
	DisplayName   string     `json:"display_name"`
	Description   string     `json:"description"`
	Category      string     `json:"category"`
	CategorySlug  string     `json:"category_slug"`
	Tags          []string   `json:"tags"`
	Visibility    string     `json:"visibility"` // public | private
	LatestVersion string     `json:"latest_version"`
	DownloadCount int64      `json:"download_count"`
	VersionCount  int64      `json:"version_count"`
	FavoriteCount int64      `json:"favorite_count"` // 收藏数（AC2）
	RatingCount   int64      `json:"rating_count"`   // 评分票数（AC2）
	RatingAvg     *float64   `json:"rating_avg"`     // 未舍入均分；零票为 null（AC2）
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	DeletedAt     *time.Time `json:"deleted_at,omitempty"`
}

type SkillVersion struct {
	ID                int64          `json:"id"`
	SkillID           int64          `json:"-"`
	Version           string         `json:"version"`
	Changelog         string         `json:"changelog"`
	SizeBytes         int64          `json:"size_bytes"`
	SHA256            string         `json:"sha256"`
	PkgPath           string         `json:"-"`
	TreePath          string         `json:"-"`
	Flags             []string       `json:"flags"` // 可执行/二进制类文件告警列表
	Frontmatter       map[string]any `json:"frontmatter,omitempty"`
	IsRollbackOf      *int64         `json:"is_rollback_of,omitempty"`      // 回滚目标版本的数据库行 ID
	RollbackOfVersion string         `json:"rollback_of_version,omitempty"` // 回滚目标版本的版本号（展示用）
	CreatedBy         int64          `json:"-"`
	CreatedAt         time.Time      `json:"created_at"`
}

type Download struct {
	ID        int64     `json:"id"`
	SkillID   int64     `json:"skill_id"`
	VersionID int64     `json:"version_id"`
	UserID    *int64    `json:"user_id"`
	IPHash    string    `json:"-"`
	Source    string    `json:"source"` // web | cli | api | hub
	CreatedAt time.Time `json:"created_at"`
}
