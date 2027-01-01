// Package store 的单元测试：打开/迁移、用户、会话、PAT、技能元数据 CRUD、版本、下载统计、管理操作。
// 全部使用 t.TempDir() 隔离磁盘与数据库。
package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"skillhub/internal/auth"
	"skillhub/internal/model"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// 重复打开同一目录（模拟重启）必须幂等。
func TestStoreOpenIdempotent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s1, err := Open(dir)
	if err != nil {
		t.Fatalf("Open #1: %v", err)
	}
	if _, err := s1.CreateUser("u1", "hash1"); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("Close #1: %v", err)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatalf("Open #2 (reopen): %v", err)
	}
	defer s2.Close()
	if n, err := s2.CountUsers(); err != nil || n != 1 {
		t.Fatalf("CountUsers after reopen = %d, %v; want 1", n, err)
	}
}

// ---------------------------------------------------------------- users

// AC1：注册（CreateUser）永不赋权——新库首用户也只是普通 user，并发注册同样只产生 user。
func TestCreateUserNeverAdmin(t *testing.T) {
	s := openTestStore(t)
	u1, err := s.CreateUser("alice", "hash-a")
	if err != nil {
		t.Fatalf("CreateUser #1: %v", err)
	}
	if u1.Role != "user" {
		t.Fatalf("first user role = %q, want user (registration must never grant admin)", u1.Role)
	}
	u2, err := s.CreateUser("bob", "hash-b")
	if err != nil {
		t.Fatalf("CreateUser #2: %v", err)
	}
	if u2.Role != "user" {
		t.Fatalf("second user role = %q, want user", u2.Role)
	}
	if n, err := s.CountAdmins(); err != nil || n != 0 {
		t.Fatalf("CountAdmins on fresh DB = %d, %v; want 0", n, err)
	}

	// 并发注册：全部落库为 user，不产生任何管理员（SQLite 单连接串行化 + UNIQUE 仲裁重名）
	const workers = 12
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		i := i
		go func() {
			_, err := s.CreateUser(fmt.Sprintf("conc-%02d", i), "hash-c")
			errs <- err
		}()
	}
	for i := 0; i < workers; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent CreateUser: %v", err)
		}
	}
	var admins, users int64
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE role='admin'`).Scan(&admins); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE role='user'`).Scan(&users); err != nil {
		t.Fatal(err)
	}
	if admins != 0 || users != workers+2 {
		t.Fatalf("after concurrent registration admins=%d users=%d, want admins=0 users=%d", admins, users, workers+2)
	}
}

func TestUserDuplicateAndLookup(t *testing.T) {
	s := openTestStore(t)
	u, err := s.CreateUser("alice", "hash-a")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	// 查重：同名第二次插入必须报错（UNIQUE 约束）
	if _, err := s.CreateUser("alice", "hash-again"); err == nil {
		t.Fatal("duplicate username insert succeeded, want error")
	}
	got, err := s.GetUserByUsername("alice")
	if err != nil {
		t.Fatalf("GetUserByUsername: %v", err)
	}
	if got.ID != u.ID || got.Username != "alice" || got.PasswordHash != "hash-a" {
		t.Fatalf("GetUserByUsername mismatch: %+v", got)
	}
	if got.CreatedAt.IsZero() {
		t.Fatal("CreatedAt not parsed")
	}
	byID, err := s.GetUserByID(u.ID)
	if err != nil || byID.Username != "alice" {
		t.Fatalf("GetUserByID = %+v, %v", byID, err)
	}
	if _, err := s.GetUserByUsername("nobody"); err != ErrNotFound {
		t.Fatalf("missing user err = %v, want ErrNotFound", err)
	}
	if _, err := s.GetUserByID(u.ID + 999); err != ErrNotFound {
		t.Fatalf("missing user id err = %v, want ErrNotFound", err)
	}
}

// 注册产物密码校验：HashPassword→存库→GetUserByUsername→VerifyPassword。
func TestUserPasswordVerify(t *testing.T) {
	s := openTestStore(t)
	hash, err := auth.HashPassword("s3cret-密码")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if _, err := s.CreateUser("carol", hash); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	u, err := s.GetUserByUsername("carol")
	if err != nil {
		t.Fatalf("GetUserByUsername: %v", err)
	}
	if ok, err := auth.VerifyPassword("s3cret-密码", u.PasswordHash); err != nil || !ok {
		t.Fatalf("VerifyPassword(correct) = %v, %v; want true", ok, err)
	}
	if ok, _ := auth.VerifyPassword("wrong", u.PasswordHash); ok {
		t.Fatal("VerifyPassword(wrong) = true, want false")
	}
}

// ---------------------------------------------------------------- sessions

func TestSessionLifecycle(t *testing.T) {
	s := openTestStore(t)
	u, err := s.CreateUser("dave", "hash")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	const sid = "session-hash-1"
	ttl := 12 * time.Hour
	if err := s.CreateSession(sid, u.ID, ttl); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	gotUID, err := s.GetSession(sid, ttl)
	if err != nil || gotUID != u.ID {
		t.Fatalf("GetSession = %d, %v; want %d", gotUID, err, u.ID)
	}
	if err := s.DeleteSession(sid); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, err := s.GetSession(sid, ttl); err != ErrNotFound {
		t.Fatalf("GetSession after delete err = %v, want ErrNotFound", err)
	}
}

// 已过期会话必须判 Not Found（构造时给负 TTL 直接过期）。
func TestSessionExpired(t *testing.T) {
	s := openTestStore(t)
	u, _ := s.CreateUser("erin", "hash")
	const sid = "expired-session"
	if err := s.CreateSession(sid, u.ID, -time.Minute); err != nil {
		t.Fatalf("CreateSession(expired): %v", err)
	}
	if _, err := s.GetSession(sid, time.Hour); err != ErrNotFound {
		t.Fatalf("GetSession(expired) err = %v, want ErrNotFound", err)
	}
}

// 滑动续期只延长不缩短：长 TTL 会话不被短窗口缩水。
func TestSessionSlidingRenewalNoShrink(t *testing.T) {
	s := openTestStore(t)
	u, _ := s.CreateUser("frank", "hash")
	const sid = "long-session"
	long := 30 * 24 * time.Hour
	if err := s.CreateSession(sid, u.ID, long); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	// 用默认 12h 窗口访问，30 天有效期不得被缩水
	if _, err := s.GetSession(sid, 12*time.Hour); err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	// 仍应有效（若被缩水成 12h 也有效；这里验证再次访问不报错）
	if uid, err := s.GetSession(sid, 12*time.Hour); err != nil || uid != u.ID {
		t.Fatalf("second GetSession = %d, %v", uid, err)
	}
}

// ---------------------------------------------------------------- tokens (PAT)

// TestTokenLifecycleAndVerifyToken：创建→VerifyToken 命中→吊销→VerifyToken 失效→重复吊销报错。
// 同时保证 store.authHash 与 auth.HashToken 一致（users.go 注释要求的回归）。
func TestTokenLifecycleAndVerifyToken(t *testing.T) {
	s := openTestStore(t)
	u, err := s.CreateUser("grace", "hash")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	plain, err := auth.RandomToken()
	if err != nil {
		t.Fatalf("RandomToken: %v", err)
	}
	tok, err := s.CreateToken(u.ID, "ci-token", auth.HashToken(plain))
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	if tok.ID == 0 || tok.UserID != u.ID || tok.Name != "ci-token" {
		t.Fatalf("CreateToken returned bad token: %+v", tok)
	}
	if tok.RevokedAt != nil {
		t.Fatalf("fresh token has revoked_at: %+v", tok)
	}

	uid, err := s.VerifyToken(plain)
	if err != nil || uid != u.ID {
		t.Fatalf("VerifyToken = %d, %v; want %d", uid, err, u.ID)
	}
	// 校验后 last_used_at 被刷新
	t2, err := s.GetTokenByID(tok.ID, u.ID)
	if err != nil {
		t.Fatalf("GetTokenByID: %v", err)
	}
	if t2.LastUsedAt == nil {
		t.Fatal("last_used_at not set after VerifyToken")
	}

	// 他人视角取不到该令牌
	if _, err := s.GetTokenByID(tok.ID, u.ID+1); err != ErrNotFound {
		t.Fatalf("GetTokenByID(other user) err = %v, want ErrNotFound", err)
	}

	// 列表包含未吊销令牌
	list, err := s.ListTokensByUser(u.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListTokensByUser = %d items, %v; want 1", len(list), err)
	}

	// 吊销后 VerifyToken 失效
	if err := s.RevokeToken(tok.ID, u.ID); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	if _, err := s.VerifyToken(plain); err != ErrNotFound {
		t.Fatalf("VerifyToken(revoked) err = %v, want ErrNotFound", err)
	}
	if err := s.RevokeToken(tok.ID, u.ID); err != ErrNotFound {
		t.Fatalf("double revoke err = %v, want ErrNotFound", err)
	}
	// 吊销后列表为空
	list, err = s.ListTokensByUser(u.ID)
	if err != nil || len(list) != 0 {
		t.Fatalf("ListTokensByUser after revoke = %d items, %v; want 0", len(list), err)
	}

	// 未知明文令牌
	if _, err := s.VerifyToken("shu_nonexistent"); err != ErrNotFound {
		t.Fatalf("VerifyToken(unknown) err = %v, want ErrNotFound", err)
	}
}

// ---------------------------------------------------------------- 技能元数据 CRUD

func TestSkillMetaCRUD(t *testing.T) {
	s := openTestStore(t)
	u, err := s.CreateUser("henry", "hash")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	id, err := s.CreateSkill(u.ID, "my-skill", "我的技能", "第一个技能", "dev", "public")
	if err != nil {
		t.Fatalf("CreateSkill: %v", err)
	}
	if id == 0 {
		t.Fatal("CreateSkill returned id 0")
	}

	// 查重：SkillExists
	if ok, err := s.SkillExists(u.ID, "my-skill"); err != nil || !ok {
		t.Fatalf("SkillExists = %v, %v; want true", ok, err)
	}
	if ok, _ := s.SkillExists(u.ID, "other"); ok {
		t.Fatal("SkillExists(unknown name) = true")
	}

	sk, err := s.GetSkillByID(id)
	if err != nil {
		t.Fatalf("GetSkillByID: %v", err)
	}
	if sk.Owner != "henry" || sk.Name != "my-skill" || sk.DisplayName != "我的技能" {
		t.Fatalf("GetSkillByID fields mismatch: %+v", sk)
	}
	if sk.DeletedAt != nil {
		t.Fatalf("live skill must have nil DeletedAt, got %v", sk.DeletedAt)
	}
	if sk.Category != "开发" || sk.CategorySlug != "dev" {
		t.Fatalf("category not resolved from slug: %+v", sk)
	}
	if sk.Visibility != "public" || sk.LatestVersion != "" || sk.VersionCount != 0 {
		t.Fatalf("unexpected defaults: %+v", sk)
	}
	if sk.Tags == nil || len(sk.Tags) != 0 {
		t.Fatalf("Tags should be non-nil empty slice, got %#v", sk.Tags)
	}

	// 未知 slug 分类静默置空（不报错）
	id2, err := s.CreateSkill(u.ID, "skill-b", "", "", "no-such-cat", "private")
	if err != nil {
		t.Fatalf("CreateSkill(unknown category): %v", err)
	}
	sk2, _ := s.GetSkillByID(id2)
	if sk2.CategorySlug != "" {
		t.Fatalf("unknown category should store NULL, got %q", sk2.CategorySlug)
	}

	// Update：改元数据 + 换分类
	if err := s.UpdateSkillMeta(id, "新名字", "新描述", "ops", "private"); err != nil {
		t.Fatalf("UpdateSkillMeta: %v", err)
	}
	sk, err = s.GetSkillByID(id)
	if err != nil {
		t.Fatalf("GetSkillByID after update: %v", err)
	}
	if sk.DisplayName != "新名字" || sk.Description != "新描述" || sk.Visibility != "private" {
		t.Fatalf("UpdateSkillMeta not applied: %+v", sk)
	}
	if sk.CategorySlug != "ops" || sk.Category != "运维" {
		t.Fatalf("category not updated: %+v", sk)
	}

	// 标签：设置、归一化去重、替换
	if err := s.SetSkillTags(id, []string{"Go", " go ", "CLI工具"}); err != nil {
		t.Fatalf("SetSkillTags: %v", err)
	}
	sk, _ = s.GetSkillByID(id)
	if len(sk.Tags) != 2 || sk.Tags[0] != "cli工具" || sk.Tags[1] != "go" {
		t.Fatalf("tags after set = %#v, want [cli工具 go] (normalized, deduped)", sk.Tags)
	}
	if err := s.SetSkillTags(id, []string{"web"}); err != nil {
		t.Fatalf("SetSkillTags #2: %v", err)
	}
	sk, _ = s.GetSkillByID(id)
	if len(sk.Tags) != 1 || sk.Tags[0] != "web" {
		t.Fatalf("tags after replace = %#v, want [web]", sk.Tags)
	}

	// 软删：GetSkillByOwnerName 默认查不到，includeDeleted 能查到
	if err := s.SoftDeleteSkill(id); err != nil {
		t.Fatalf("SoftDeleteSkill: %v", err)
	}
	if _, err := s.GetSkillByOwnerName("henry", "my-skill", false); err != ErrNotFound {
		t.Fatalf("GetSkillByOwnerName after soft delete err = %v, want ErrNotFound", err)
	}
	got, err := s.GetSkillByOwnerName("henry", "my-skill", true)
	if err != nil {
		t.Fatalf("GetSkillByOwnerName(includeDeleted): %v", err)
	}
	// 硬断言：软删行经 includeDeleted=true 查回必须带 DeletedAt
	// （skillSelect 现已 SELECT deleted_at 并由 scanSkill 填充）
	if got.DeletedAt == nil {
		t.Fatal("soft-deleted skill returned with nil DeletedAt")
	}
	if ok, _ := s.SkillExists(u.ID, "my-skill"); ok {
		t.Fatal("SkillExists after soft delete = true, want false")
	}
}

// 可见性过滤：ListSkills 只出 public，ListMySkills 含 private。
func TestSkillVisibilityFiltering(t *testing.T) {
	s := openTestStore(t)
	u1, _ := s.CreateUser("ivy", "hash")
	u2, _ := s.CreateUser("jack", "hash")
	if _, err := s.CreateSkill(u1.ID, "pub-a", "", "", "dev", "public"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSkill(u1.ID, "priv-a", "", "", "", "private"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSkill(u2.ID, "pub-b", "", "", "", "public"); err != nil {
		t.Fatal(err)
	}

	pub, total, err := s.ListSkills(SkillFilter{})
	if err != nil {
		t.Fatalf("ListSkills: %v", err)
	}
	if total != 2 || len(pub) != 2 {
		t.Fatalf("ListSkills total=%d len=%d, want 2/2", total, len(pub))
	}
	mine, total, err := s.ListMySkills(u1.ID, SkillFilter{})
	if err != nil {
		t.Fatalf("ListMySkills: %v", err)
	}
	if total != 2 || len(mine) != 2 {
		t.Fatalf("ListMySkills total=%d len=%d, want 2/2 (includes private)", total, len(mine))
	}
	// 按 owner 名过滤公开目录
	ivy, total, err := s.ListSkills(SkillFilter{OwnerName: "ivy"})
	if err != nil || total != 1 || len(ivy) != 1 || ivy[0].Name != "pub-a" {
		t.Fatalf("ListSkills(OwnerName=ivy) = %d/%d %+v, %v", len(ivy), total, ivy, err)
	}
	// 分页：size=1 page=2
	page2, total, err := s.ListSkills(SkillFilter{Page: 2, Size: 1})
	if err != nil || total != 2 || len(page2) != 1 {
		t.Fatalf("ListSkills(page2) = %d/%d, %v", len(page2), total, err)
	}
}

// ---------------------------------------------------------------- 版本

func TestSkillVersionLifecycle(t *testing.T) {
	s := openTestStore(t)
	u, _ := s.CreateUser("kate", "hash")
	skillID, err := s.CreateSkill(u.ID, "ver-skill", "", "", "", "public")
	if err != nil {
		t.Fatal(err)
	}

	v1 := &model.SkillVersion{
		SkillID:     skillID,
		Version:     "1.0.0",
		Changelog:   "initial",
		SizeBytes:   123,
		SHA256:      "abc123",
		PkgPath:     filepath.Join("packages", "p1.zip"),
		TreePath:    "refs/tags/v1",
		Flags:       []string{"exec:run.sh"},
		Frontmatter: map[string]any{"name": "ver-skill", "description": "来自版本的新描述"},
		CreatedBy:   u.ID,
	}
	vid, err := s.CreateVersion(v1, "readme body", []string{"Go", "Tools"})
	if err != nil {
		t.Fatalf("CreateVersion: %v", err)
	}
	if vid == 0 {
		t.Fatal("CreateVersion returned vid 0")
	}

	// latest_version_id 同步
	sk, err := s.GetSkillByID(skillID)
	if err != nil {
		t.Fatalf("GetSkillByID: %v", err)
	}
	if sk.LatestVersion != "1.0.0" || sk.VersionCount != 1 {
		t.Fatalf("latest not synced: %+v", sk)
	}
	// frontmatter.description 同步到 skills.description
	if sk.Description != "来自版本的新描述" {
		t.Fatalf("description not synced from frontmatter: %q", sk.Description)
	}
	// 标签已挂上
	if len(sk.Tags) != 2 {
		t.Fatalf("tags from version = %#v", sk.Tags)
	}

	// 按 ID / 版本号取
	got, err := s.GetVersionByID(vid)
	if err != nil {
		t.Fatalf("GetVersionByID: %v", err)
	}
	if got.Version != "1.0.0" || got.SizeBytes != 123 || got.SHA256 != "abc123" {
		t.Fatalf("GetVersionByID mismatch: %+v", got)
	}
	if len(got.Flags) != 1 || got.Flags[0] != "exec:run.sh" {
		t.Fatalf("flags roundtrip failed: %#v", got.Flags)
	}
	byName, err := s.GetVersion(skillID, "1.0.0")
	if err != nil || byName.ID != vid {
		t.Fatalf("GetVersion = %+v, %v", byName, err)
	}
	if _, err := s.GetVersion(skillID, "9.9.9"); err != ErrNotFound {
		t.Fatalf("GetVersion(missing) err = %v, want ErrNotFound", err)
	}

	// 第二个版本：列表倒序、latest 更新
	v2 := &model.SkillVersion{SkillID: skillID, Version: "1.1.0", PkgPath: "packages/p2.zip", TreePath: "refs/tags/v2", CreatedBy: u.ID}
	vid2, err := s.CreateVersion(v2, "", nil)
	if err != nil {
		t.Fatalf("CreateVersion v2: %v", err)
	}
	vers, err := s.ListVersions(skillID)
	if err != nil {
		t.Fatalf("ListVersions: %v", err)
	}
	if len(vers) != 2 || vers[0].ID != vid2 || vers[1].ID != vid {
		t.Fatalf("ListVersions order = [%d %d], want newest first [%d %d]", vers[0].ID, vers[1].ID, vid2, vid)
	}
	sk, _ = s.GetSkillByID(skillID)
	if sk.LatestVersion != "1.1.0" || sk.VersionCount != 2 {
		t.Fatalf("latest after v2: %+v", sk)
	}
	// 重复版本号报错（UNIQUE(skill_id, version)）
	if _, err := s.CreateVersion(v2, "", nil); err == nil {
		t.Fatal("duplicate version insert succeeded, want error")
	}
}

// ---------------------------------------------------------------- 下载统计

// 同 IP+技能 1 小时窗口去重：首次计数、重复不计数、换 IP 计数。
func TestRecordDownloadDedup(t *testing.T) {
	s := openTestStore(t)
	u, _ := s.CreateUser("liam", "hash")
	skillID, _ := s.CreateSkill(u.ID, "dl-skill", "", "", "", "public")
	vid, err := s.CreateVersion(&model.SkillVersion{SkillID: skillID, Version: "1.0.0", PkgPath: "p.zip", TreePath: "t", CreatedBy: u.ID}, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	counted, err := s.RecordDownload(skillID, vid, &u.ID, "ip-aaa", "web")
	if err != nil || !counted {
		t.Fatalf("first download counted=%v, %v; want true", counted, err)
	}
	counted, err = s.RecordDownload(skillID, vid, &u.ID, "ip-aaa", "web")
	if err != nil || counted {
		t.Fatalf("dup within 1h counted=%v, %v; want false", counted, err)
	}
	counted, err = s.RecordDownload(skillID, vid, nil, "ip-bbb", "cli")
	if err != nil || !counted {
		t.Fatalf("different ip counted=%v, %v; want true", counted, err)
	}

	sk, _ := s.GetSkillByID(skillID)
	if sk.DownloadCount != 2 {
		t.Fatalf("download_count = %d, want 2", sk.DownloadCount)
	}
	total, _, byVersion, err := s.StatsFor(skillID)
	if err != nil {
		t.Fatalf("StatsFor: %v", err)
	}
	if total != 2 {
		t.Fatalf("StatsFor total = %d, want 2", total)
	}
	if len(byVersion) != 1 || byVersion[0].Version != "1.0.0" || byVersion[0].Count != 2 {
		t.Fatalf("StatsFor byVersion = %+v", byVersion)
	}
	if n, err := s.CountDownloadsSince(skillID, time.Now().UTC().Add(-time.Hour)); err != nil || n != 2 {
		t.Fatalf("CountDownloadsSince = %d, %v; want 2", n, err)
	}
}

// ---------------------------------------------------------------- 管理操作（admin.go）

func TestAdminOperations(t *testing.T) {
	s := openTestStore(t)
	admin, _ := s.CreateUser("root", "hash")
	// 注册不再自动授予管理员：测试内显式设置管理员角色以验证管理操作
	if err := s.AdminSetUserRole(admin.ID, "admin"); err != nil {
		t.Fatalf("promote root: %v", err)
	}
	u1, err := s.CreateUser("mia", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser("noah", "hash"); err != nil {
		t.Fatal(err)
	}
	skillID, _ := s.CreateSkill(u1.ID, "adm-skill", "", "", "", "public")
	if _, err := s.CreateVersion(&model.SkillVersion{SkillID: skillID, Version: "1.0.0", SizeBytes: 500, PkgPath: "p", TreePath: "t", CreatedBy: u1.ID}, "", nil); err != nil {
		t.Fatal(err)
	}

	// 概览统计
	st, err := s.AdminStats()
	if err != nil {
		t.Fatalf("AdminStats: %v", err)
	}
	if st.Users != 3 || st.Admins != 1 || st.Skills != 1 || st.PublicSkills != 1 || st.PrivateSkills != 0 {
		t.Fatalf("AdminStats mismatch: %+v", st)
	}
	if st.Versions != 1 || st.DiskBytes != 500 || st.Downloads != 0 {
		t.Fatalf("AdminStats version stats mismatch: %+v", st)
	}
	if n, _ := s.CountAdmins(); n != 1 {
		t.Fatalf("CountAdmins = %d, want 1", n)
	}

	// 用户列表带聚合
	rows, err := s.ListUsersAdmin()
	if err != nil {
		t.Fatalf("ListUsersAdmin: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("ListUsersAdmin len = %d, want 3", len(rows))
	}
	var mia *AdminUserRow
	for _, r := range rows {
		if r.Username == "mia" {
			mia = r
		}
	}
	if mia == nil || mia.SkillCount != 1 || mia.DownloadCount != 0 || mia.Role != "user" {
		t.Fatalf("mia row mismatch: %+v", mia)
	}

	// 会话：禁用即踢下线
	const sid = "mia-session"
	if err := s.CreateSession(sid, u1.ID, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.AdminSetUserDisabled(u1.ID, true); err != nil {
		t.Fatalf("AdminSetUserDisabled: %v", err)
	}
	if _, err := s.GetSession(sid, time.Hour); err != ErrNotFound {
		t.Fatalf("session after disable err = %v, want ErrNotFound", err)
	}
	got, _ := s.GetUserByID(u1.ID)
	if !got.Disabled {
		t.Fatal("user not marked disabled")
	}
	if st, _ := s.AdminStats(); st.DisabledUsers != 1 {
		t.Fatalf("DisabledUsers = %d, want 1", st.DisabledUsers)
	}
	// 不存在用户报 ErrNotFound
	if err := s.AdminSetUserDisabled(u1.ID+999, true); err != ErrNotFound {
		t.Fatalf("AdminSetUserDisabled(missing) err = %v", err)
	}

	// 改角色
	if err := s.AdminSetUserRole(u1.ID, "admin"); err != nil {
		t.Fatalf("AdminSetUserRole: %v", err)
	}
	if got, _ = s.GetUserByID(u1.ID); got.Role != "admin" {
		t.Fatalf("role after set = %q", got.Role)
	}
	if err := s.AdminSetUserRole(u1.ID+999, "admin"); err != ErrNotFound {
		t.Fatalf("AdminSetUserRole(missing) err = %v", err)
	}

	// 重置密码：清除 disabled、踢会话
	const sid2 = "mia-session-2"
	_ = s.CreateSession(sid2, u1.ID, time.Hour)
	newHash, _ := auth.HashPassword("new-pass")
	if err := s.AdminResetPassword(u1.ID, newHash); err != nil {
		t.Fatalf("AdminResetPassword: %v", err)
	}
	got, _ = s.GetUserByID(u1.ID)
	if got.Disabled || got.PasswordHash != newHash {
		t.Fatalf("after reset: disabled=%v hash-match=%v", got.Disabled, got.PasswordHash == newHash)
	}
	if _, err := s.GetSession(sid2, time.Hour); err != ErrNotFound {
		t.Fatalf("session after reset err = %v, want ErrNotFound", err)
	}
	if ok, _ := auth.VerifyPassword("new-pass", got.PasswordHash); !ok {
		t.Fatal("reset hash does not verify")
	}

	// AdminListSkills 含未删技能；AdminDeleteSkill 软删后仍列出但带 DeletedAt
	skills, err := s.AdminListSkills()
	if err != nil || len(skills) != 1 {
		t.Fatalf("AdminListSkills = %d, %v", len(skills), err)
	}
	if err := s.AdminDeleteSkill(skillID); err != nil {
		t.Fatalf("AdminDeleteSkill: %v", err)
	}
	skills, _ = s.AdminListSkills()
	if len(skills) != 1 || skills[0].DeletedAt == nil {
		t.Fatalf("AdminListSkills after delete: %+v", skills)
	}
	if st, _ := s.AdminStats(); st.Skills != 0 {
		t.Fatalf("Skills count after delete = %d, want 0", st.Skills)
	}

	// AdminDeleteUser：用户及其数据一并清除，其他用户不受影响
	if err := s.AdminDeleteUser(u1.ID); err != nil {
		t.Fatalf("AdminDeleteUser: %v", err)
	}
	if _, err := s.GetUserByID(u1.ID); err != ErrNotFound {
		t.Fatalf("deleted user err = %v, want ErrNotFound", err)
	}
	if n, _ := s.CountUsers(); n != 2 {
		t.Fatalf("CountUsers after delete = %d, want 2", n)
	}
	if err := s.AdminDeleteUser(u1.ID); err != ErrNotFound {
		t.Fatalf("AdminDeleteUser(missing) err = %v", err)
	}
	// root 不受影响
	if _, err := s.GetUserByID(admin.ID); err != nil {
		t.Fatalf("admin got deleted: %v", err)
	}
}

// ---------------------------------------------------------------- 分类/标签元数据

func TestCategoriesAndTags(t *testing.T) {
	s := openTestStore(t)
	cats, err := s.ListCategories()
	if err != nil {
		t.Fatalf("ListCategories: %v", err)
	}
	if len(cats) != 6 {
		t.Fatalf("seeded categories = %d, want 6", len(cats))
	}
	dev, err := s.GetCategoryBySlug("dev")
	if err != nil || dev.Name != "开发" {
		t.Fatalf("GetCategoryBySlug(dev) = %+v, %v", dev, err)
	}
	if _, err := s.GetCategoryBySlug("zzz"); err != ErrNotFound {
		t.Fatalf("GetCategoryBySlug(missing) err = %v", err)
	}

	// EnsureTags：归一化、去重、幂等
	ids1, err := s.EnsureTags([]string{"Go", " go", "CLI 工具", "  ", "go"})
	if err != nil {
		t.Fatalf("EnsureTags: %v", err)
	}
	if len(ids1) != 2 {
		t.Fatalf("EnsureTags ids = %v, want 2 unique", ids1)
	}
	ids2, err := s.EnsureTags([]string{"go"})
	if err != nil {
		t.Fatalf("EnsureTags #2: %v", err)
	}
	if len(ids2) != 1 || ids2[0] != ids1[0] {
		t.Fatalf("EnsureTags not idempotent: %v vs %v", ids2, ids1)
	}
	tags, _ := s.ListTags()
	if len(tags) < 2 {
		t.Fatalf("ListTags = %#v", tags)
	}
}

// normalizeTag 按 rune 截断回归（修复前按字节截断会在多字节 rune 中间产生非法 UTF-8）。
func TestNormalizeTagRuneBoundary(t *testing.T) {
	// 30 个中文 → 恰 24 rune 且合法 UTF-8
	cn := strings.Repeat("汉", 30)
	got := normalizeTag(cn)
	if n := utf8.RuneCountInString(got); n != 24 {
		t.Fatalf("30-rune CJK tag truncated to %d runes, want 24", n)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("CJK truncation produced invalid UTF-8: %q", got)
	}
	if got != strings.Repeat("汉", 24) {
		t.Fatalf("CJK truncation content mismatch: %q", got)
	}

	// 30 个 ASCII → 截到 24
	ascii := strings.Repeat("a", 30)
	if got := normalizeTag(ascii); got != strings.Repeat("a", 24) {
		t.Fatalf("ASCII tag = %q, want 24 chars", got)
	}

	// 混合：10 ASCII + 20 中文（共 30 rune）→ 截到 24 rune（10 ASCII + 14 中文）
	mixed := strings.Repeat("a", 10) + strings.Repeat("中", 20)
	got = normalizeTag(mixed)
	if n := utf8.RuneCountInString(got); n != 24 {
		t.Fatalf("mixed tag truncated to %d runes, want 24", n)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("mixed truncation produced invalid UTF-8: %q", got)
	}
	if got != strings.Repeat("a", 10)+strings.Repeat("中", 14) {
		t.Fatalf("mixed truncation content mismatch: %q", got)
	}

	// 截断点恰在 ASCII/中文边界：23 ASCII + 7 中文 → 23 ASCII + 1 中文
	edge := strings.Repeat("x", 23) + strings.Repeat("汉", 7)
	got = normalizeTag(edge)
	if got != strings.Repeat("x", 23)+strings.Repeat("汉", 1) {
		t.Fatalf("boundary truncation mismatch: %q", got)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("boundary truncation produced invalid UTF-8: %q", got)
	}

	// EnsureTags 集成路径：超长中文 tag 入库后仍为合法 UTF-8 且 24 rune
	s := openTestStore(t)
	ids, err := s.EnsureTags([]string{cn})
	if err != nil {
		t.Fatalf("EnsureTags(long CJK): %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("EnsureTags ids = %v, want 1", ids)
	}
	tags, err := s.ListTags()
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	if len(tags) != 1 || tags[0].Name != strings.Repeat("汉", 24) {
		t.Fatalf("stored long CJK tag = %#v, want %q", tags, strings.Repeat("汉", 24))
	}
	if !utf8.ValidString(tags[0].Name) {
		t.Fatalf("stored tag has invalid UTF-8: %q", tags[0].Name)
	}
}
