// Package store：回滚版本号解析（RollbackOfVersion）的单元测试。
// 覆盖 resolveRollbackOfVersions 批量路径（ListVersions / GetVersion）、
// GetVersionByID 单条路径，以及悬空引用容错与跨技能隔离（skill_id 过滤）。
package store

import (
	"path/filepath"
	"testing"

	"skillhub/internal/model"
)

// newRollbackFixture 建一个技能并发布 v1.0.0、v1.1.0 两个版本，
// 返回 skillID 与两个版本的数据库行 ID。
func newRollbackFixture(t *testing.T, s *Store, owner, skill string) (skillID, v1ID, v2ID int64) {
	t.Helper()
	u, err := s.CreateUser(owner, "hash")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	skillID, err = s.CreateSkill(u.ID, skill, "", "", "", "public")
	if err != nil {
		t.Fatalf("CreateSkill: %v", err)
	}
	v1ID, err = s.CreateVersion(&model.SkillVersion{
		SkillID: skillID, Version: "1.0.0", Changelog: "initial",
		PkgPath:  filepath.Join("packages", owner, skill, "1.0.0", "pkg.zip"),
		TreePath: "tree-1.0.0", CreatedBy: u.ID,
	}, "readme", nil)
	if err != nil {
		t.Fatalf("CreateVersion 1.0.0: %v", err)
	}
	v2ID, err = s.CreateVersion(&model.SkillVersion{
		SkillID: skillID, Version: "1.1.0", Changelog: "feature",
		PkgPath:  filepath.Join("packages", owner, skill, "1.1.0", "pkg.zip"),
		TreePath: "tree-1.1.0", CreatedBy: u.ID,
	}, "readme", nil)
	if err != nil {
		t.Fatalf("CreateVersion 1.1.0: %v", err)
	}
	return skillID, v1ID, v2ID
}

// createRollbackVersion 在指定技能上插入一条带 is_rollback_of 的回滚版本行，返回其行 ID。
func createRollbackVersion(t *testing.T, s *Store, skillID, rollbackOf int64, version string) int64 {
	t.Helper()
	vid, err := s.CreateVersion(&model.SkillVersion{
		SkillID: skillID, Version: version, Changelog: "rollback → v1.0.0",
		PkgPath:  filepath.Join("packages", "rb", version, "pkg.zip"),
		TreePath: "tree-" + version, IsRollbackOf: &rollbackOf, CreatedBy: 1,
	}, "", nil)
	if err != nil {
		t.Fatalf("CreateVersion(rollback %s): %v", version, err)
	}
	return vid
}

// A.1 ListVersions：回滚版本的 RollbackOfVersion 解析为目标版本号，其余版本留空。
func TestListVersionsResolvesRollbackOf(t *testing.T) {
	s := openTestStore(t)
	skillID, v1ID, _ := newRollbackFixture(t, s, "rb-owner", "rb-skill")
	rbID := createRollbackVersion(t, s, skillID, v1ID, "1.1.1")

	vs, err := s.ListVersions(skillID)
	if err != nil {
		t.Fatalf("ListVersions: %v", err)
	}
	if len(vs) != 3 {
		t.Fatalf("ListVersions len = %d, want 3", len(vs))
	}
	var rollback, v1, v2 *model.SkillVersion
	for _, v := range vs {
		switch v.Version {
		case "1.1.1":
			rollback = v
		case "1.0.0":
			v1 = v
		case "1.1.0":
			v2 = v
		}
	}
	if rollback == nil || v1 == nil || v2 == nil {
		t.Fatalf("versions missing: %+v", vs)
	}
	if rollback.ID != rbID {
		t.Fatalf("rollback row id = %d, want %d", rollback.ID, rbID)
	}
	if rollback.IsRollbackOf == nil || *rollback.IsRollbackOf != v1ID {
		t.Fatalf("rollback IsRollbackOf = %v, want %d", rollback.IsRollbackOf, v1ID)
	}
	if rollback.RollbackOfVersion != "1.0.0" {
		t.Fatalf("rollback RollbackOfVersion = %q, want %q", rollback.RollbackOfVersion, "1.0.0")
	}
	// 非回滚版本不得被填充
	if v1.RollbackOfVersion != "" || v1.IsRollbackOf != nil {
		t.Fatalf("v1.0.0 rollback fields = %q, %v; want empty", v1.RollbackOfVersion, v1.IsRollbackOf)
	}
	if v2.RollbackOfVersion != "" || v2.IsRollbackOf != nil {
		t.Fatalf("v1.1.0 rollback fields = %q, %v; want empty", v2.RollbackOfVersion, v2.IsRollbackOf)
	}
}

// A.2 GetVersion / GetVersionByID 同样解析出 RollbackOfVersion；
// GetVersionByID 对非回滚版本也应保持留空。
func TestGetVersionPathsResolveRollbackOf(t *testing.T) {
	s := openTestStore(t)
	skillID, v1ID, _ := newRollbackFixture(t, s, "gv-owner", "gv-skill")
	rbID := createRollbackVersion(t, s, skillID, v1ID, "1.1.1")

	byName, err := s.GetVersion(skillID, "1.1.1")
	if err != nil {
		t.Fatalf("GetVersion: %v", err)
	}
	if byName.ID != rbID || byName.IsRollbackOf == nil || *byName.IsRollbackOf != v1ID {
		t.Fatalf("GetVersion rollback fields = id %d, isRollbackOf %v; want id %d, %d",
			byName.ID, byName.IsRollbackOf, rbID, v1ID)
	}
	if byName.RollbackOfVersion != "1.0.0" {
		t.Fatalf("GetVersion RollbackOfVersion = %q, want %q", byName.RollbackOfVersion, "1.0.0")
	}

	byID, err := s.GetVersionByID(rbID)
	if err != nil {
		t.Fatalf("GetVersionByID: %v", err)
	}
	if byID.Version != "1.1.1" || byID.IsRollbackOf == nil || *byID.IsRollbackOf != v1ID {
		t.Fatalf("GetVersionByID fields = %+v", byID)
	}
	if byID.RollbackOfVersion != "1.0.0" {
		t.Fatalf("GetVersionByID RollbackOfVersion = %q, want %q", byID.RollbackOfVersion, "1.0.0")
	}

	// 非回滚版本经 GetVersionByID 不得填充
	plain, err := s.GetVersionByID(v1ID)
	if err != nil {
		t.Fatalf("GetVersionByID(v1): %v", err)
	}
	if plain.IsRollbackOf != nil || plain.RollbackOfVersion != "" {
		t.Fatalf("GetVersionByID(v1) rollback fields = %v, %q; want empty",
			plain.IsRollbackOf, plain.RollbackOfVersion)
	}
}

// A.3 悬空引用：is_rollback_of 指向不存在的行 ID → 不报错，RollbackOfVersion 留空，
// IsRollbackOf 原值保留（is_rollback_of 列无外键约束，异常数据需容错）。
func TestRollbackOfDanglingReference(t *testing.T) {
	s := openTestStore(t)
	skillID, _, _ := newRollbackFixture(t, s, "dangle-owner", "dangle-skill")
	const danglingID int64 = 99999999
	rbID := createRollbackVersion(t, s, skillID, danglingID, "1.1.1")

	vs, err := s.ListVersions(skillID)
	if err != nil {
		t.Fatalf("ListVersions with dangling ref: %v", err)
	}
	var rollback *model.SkillVersion
	for _, v := range vs {
		if v.Version == "1.1.1" {
			rollback = v
		}
	}
	if rollback == nil {
		t.Fatalf("rollback version missing: %+v", vs)
	}
	if rollback.IsRollbackOf == nil || *rollback.IsRollbackOf != danglingID {
		t.Fatalf("dangling IsRollbackOf = %v, want %d", rollback.IsRollbackOf, danglingID)
	}
	if rollback.RollbackOfVersion != "" {
		t.Fatalf("dangling RollbackOfVersion = %q, want empty", rollback.RollbackOfVersion)
	}

	byName, err := s.GetVersion(skillID, "1.1.1")
	if err != nil {
		t.Fatalf("GetVersion with dangling ref: %v", err)
	}
	if byName.RollbackOfVersion != "" {
		t.Fatalf("GetVersion dangling RollbackOfVersion = %q, want empty", byName.RollbackOfVersion)
	}
	byID, err := s.GetVersionByID(rbID)
	if err != nil {
		t.Fatalf("GetVersionByID with dangling ref: %v", err)
	}
	if byID.RollbackOfVersion != "" {
		t.Fatalf("GetVersionByID dangling RollbackOfVersion = %q, want empty", byID.RollbackOfVersion)
	}
}

// A.4 跨技能隔离：is_rollback_of 指向另一技能的版本行 ID 时，
// 批量解析路径（ListVersions / GetVersion，按 skill_id 过滤）与
// GetVersionByID 单条解析路径（子查询按 skill_id 过滤）都必须查不到 → RollbackOfVersion 留空。
func TestRollbackOfCrossSkillIsolation(t *testing.T) {
	s := openTestStore(t)
	skillID, _, _ := newRollbackFixture(t, s, "iso-owner", "iso-skill-a")

	// 另一技能（独立用户，行 ID 属于另一技能命名空间）
	u2, err := s.CreateUser("iso-owner-b", "hash")
	if err != nil {
		t.Fatalf("CreateUser(b): %v", err)
	}
	otherID, err := s.CreateSkill(u2.ID, "iso-skill-b", "", "", "", "public")
	if err != nil {
		t.Fatalf("CreateSkill(b): %v", err)
	}
	otherVid, err := s.CreateVersion(&model.SkillVersion{
		SkillID: otherID, Version: "9.9.9", PkgPath: "packages/b/pkg.zip", TreePath: "tree-b", CreatedBy: 1,
	}, "", nil)
	if err != nil {
		t.Fatalf("CreateVersion(b): %v", err)
	}
	if otherVid == 0 {
		t.Fatal("other skill version id is 0")
	}
	rbID := createRollbackVersion(t, s, skillID, otherVid, "1.1.1")

	// ListVersions：跨技能目标不可被解析进来
	vs, err := s.ListVersions(skillID)
	if err != nil {
		t.Fatalf("ListVersions: %v", err)
	}
	for _, v := range vs {
		if v.Version == "1.1.1" && v.RollbackOfVersion != "" {
			t.Fatalf("ListVersions leaked cross-skill version %q, want empty", v.RollbackOfVersion)
		}
	}
	// GetVersion：同样按 skill_id 过滤
	byName, err := s.GetVersion(skillID, "1.1.1")
	if err != nil {
		t.Fatalf("GetVersion: %v", err)
	}
	if byName.RollbackOfVersion != "" {
		t.Fatalf("GetVersion leaked cross-skill version %q, want empty", byName.RollbackOfVersion)
	}
	// GetVersionByID：单条解析已与批量路径统一（按 skill_id 过滤），跨技能目标同样留空
	byID, err := s.GetVersionByID(rbID)
	if err != nil {
		t.Fatalf("GetVersionByID: %v", err)
	}
	if byID.RollbackOfVersion != "" {
		t.Fatalf("GetVersionByID leaked cross-skill version %q, want empty", byID.RollbackOfVersion)
	}
}
