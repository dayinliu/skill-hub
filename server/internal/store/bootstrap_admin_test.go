package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"skillhub/internal/auth"
	"skillhub/internal/model"
)

// bootstrap_test 测试辅助：打开隔离库（可选指定目录以模拟重启）。
func bootstrapTestStore(t *testing.T, dir string) *Store {
	t.Helper()
	if dir == "" {
		dir = filepath.Join(t.TempDir(), "data")
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func countAdminsDB(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE role='admin'`).Scan(&n); err != nil {
		t.Fatalf("count admins: %v", err)
	}
	return n
}

// seedSessionAndToken 为用户造一条会话与一条 PAT（明文固定，测试内不涉真实凭据），
// 返回 (sid 明文, token 明文) 供撤销断言使用。
func seedSessionAndToken(t *testing.T, s *Store, userID int64, tag string) (string, string) {
	t.Helper()
	sid := "boot-sid-" + tag + "-0123456789abcdef"
	tok := "boot-pat-" + tag + "-0123456789abcdef"
	if err := s.CreateSession(auth.HashToken(sid), userID, time.Hour); err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, err := s.CreateToken(userID, "pat-"+tag, auth.HashToken(tok)); err != nil {
		t.Fatalf("create token: %v", err)
	}
	return sid, tok
}

func assertSessionValid(t *testing.T, s *Store, sid string, wantUserID int64, want bool) {
	t.Helper()
	uid, err := s.GetSession(auth.HashToken(sid), time.Hour)
	if want {
		if err != nil || uid != wantUserID {
			t.Fatalf("session %q expected valid for user %d, got uid=%d err=%v", sid, wantUserID, uid, err)
		}
		return
	}
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("session %q expected revoked, got uid=%d err=%v", sid, uid, err)
	}
}

func assertTokenValid(t *testing.T, s *Store, tok string, wantUserID int64, want bool) {
	t.Helper()
	uid, err := s.VerifyToken(tok)
	if want {
		if err != nil || uid != wantUserID {
			t.Fatalf("token expected valid for user %d, got uid=%d err=%v", wantUserID, uid, err)
		}
		return
	}
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("token expected revoked, got uid=%d err=%v", uid, err)
	}
}

func TestEnsureBootstrapAdmin(t *testing.T) {
	t.Run("skipped_when_password_empty_or_blank", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		for _, pw := range []string{"", "   ", "\t\n"} {
			act, err := s.EnsureBootstrapAdmin("admin", pw, auth.HashPassword, auth.VerifyPassword)
			if err != nil || act != "skipped" {
				t.Fatalf("password %q: expected skipped, got act=%q err=%v", pw, act, err)
			}
		}
		if n, _ := s.CountUsers(); n != 0 {
			t.Fatalf("empty password must not create any user, got %d", n)
		}
		if n := countAdminsDB(t, s); n != 0 {
			t.Fatalf("empty password must not grant admin, got %d admins", n)
		}
	})

	t.Run("blank_username_defaults_to_admin", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		act, err := s.EnsureBootstrapAdmin("  ", "InitPass123!", auth.HashPassword, auth.VerifyPassword)
		if err != nil || act != "created" {
			t.Fatalf("expected created, got act=%q err=%v", act, err)
		}
		u, err := s.GetUserByUsername("admin")
		if err != nil || u.Role != "admin" || u.Disabled {
			t.Fatalf("default admin not created correctly: u=%+v err=%v", u, err)
		}
	})

	t.Run("create_then_idempotent_and_keeps_credentials", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		act, err := s.EnsureBootstrapAdmin("admin", "InitPass123!", auth.HashPassword, auth.VerifyPassword)
		if err != nil || act != "created" {
			t.Fatalf("expected created, got act=%q err=%v", act, err)
		}
		u, err := s.GetUserByUsername("admin")
		if err != nil || u.Role != "admin" || u.Disabled {
			t.Fatalf("unexpected user after create: u=%+v err=%v", u, err)
		}
		if ok, _ := auth.VerifyPassword("InitPass123!", u.PasswordHash); !ok {
			t.Fatalf("password verify failed after create")
		}
		sid, tok := seedSessionAndToken(t, s, u.ID, "idem")

		// 计数包装：幂等重启不再哈希口令（避免无谓 Argon2 开销与写库）
		hashCalls := 0
		countingHash := func(pw string) (string, error) {
			hashCalls++
			return auth.HashPassword(pw)
		}
		act, err = s.EnsureBootstrapAdmin("admin", "InitPass123!", countingHash, auth.VerifyPassword)
		if err != nil || act != "unchanged" {
			t.Fatalf("expected unchanged, got act=%q err=%v", act, err)
		}
		if hashCalls != 0 {
			t.Fatalf("idempotent restart must not re-hash password, hashCalls=%d", hashCalls)
		}
		// 无变化不吊销任何凭据
		assertSessionValid(t, s, sid, u.ID, true)
		assertTokenValid(t, s, tok, u.ID, true)
		if n := countAdminsDB(t, s); n != 1 {
			t.Fatalf("expected exactly 1 admin, got %d", n)
		}
	})

	t.Run("conflict_with_ordinary_user_rejects_without_takeover", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		userHash, _ := auth.HashPassword("UserPass!123")
		u, err := s.CreateUser("admin", userHash)
		if err != nil {
			t.Fatalf("CreateUser: %v", err)
		}
		usid, utok := seedSessionAndToken(t, s, u.ID, "conflict-user")
		// 并存另一个管理员：冲突拒绝时不得有任何降权/吊销副作用
		otherHash, _ := auth.HashPassword("OtherPass!123")
		other, err := s.CreateUser("otheradmin", otherHash)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.AdminSetUserRole(other.ID, "admin"); err != nil {
			t.Fatal(err)
		}
		osid, otok := seedSessionAndToken(t, s, other.ID, "conflict-other")

		rawNew := "TakeoverAttempt!999"
		act, err := s.EnsureBootstrapAdmin("admin", rawNew, auth.HashPassword, auth.VerifyPassword)
		if !errors.Is(err, ErrBootstrapAdminConflict) {
			t.Fatalf("expected ErrBootstrapAdminConflict, got act=%q err=%v", act, err)
		}
		if act != "" {
			t.Fatalf("conflict must not report action, got %q", act)
		}
		// 错误信息给处理指引，且绝不含明文口令
		msg := err.Error()
		for _, want := range []string{"BOOTSTRAP_ADMIN_USERNAME", "不会自动接管"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("conflict error should mention %q, got: %s", want, msg)
			}
		}
		if strings.Contains(msg, rawNew) {
			t.Fatalf("conflict error leaked plaintext password")
		}
		// 普通用户未被接管：仍为 user、旧口令有效、新口令无效
		got, err := s.GetUserByUsername("admin")
		if err != nil || got.ID != u.ID || got.Role != "user" {
			t.Fatalf("ordinary user mutated: %+v err=%v", got, err)
		}
		if ok, _ := auth.VerifyPassword("UserPass!123", got.PasswordHash); !ok {
			t.Fatalf("ordinary user's old password must remain valid")
		}
		if ok, _ := auth.VerifyPassword(rawNew, got.PasswordHash); ok {
			t.Fatalf("ordinary user password must not be overwritten")
		}
		// 无副作用：其会话/PAT 与另一管理员均保持原样
		assertSessionValid(t, s, usid, u.ID, true)
		assertTokenValid(t, s, utok, u.ID, true)
		assertSessionValid(t, s, osid, other.ID, true)
		assertTokenValid(t, s, otok, other.ID, true)
		if n := countAdminsDB(t, s); n != 1 {
			t.Fatalf("conflict rejection must not demote others, admins=%d", n)
		}
	})

	t.Run("sync_password_revokes_designated_sessions_and_tokens", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		if act, err := s.EnsureBootstrapAdmin("admin", "PassOne!111", auth.HashPassword, auth.VerifyPassword); err != nil || act != "created" {
			t.Fatalf("create: act=%q err=%v", act, err)
		}
		u, _ := s.GetUserByUsername("admin")
		sid, tok := seedSessionAndToken(t, s, u.ID, "rotate")

		act, err := s.EnsureBootstrapAdmin("admin", "PassTwo!222", auth.HashPassword, auth.VerifyPassword)
		if err != nil || act != "synced" {
			t.Fatalf("expected synced, got act=%q err=%v", act, err)
		}
		got, _ := s.GetUserByUsername("admin")
		if ok, _ := auth.VerifyPassword("PassTwo!222", got.PasswordHash); !ok {
			t.Fatalf("new password not applied")
		}
		if ok, _ := auth.VerifyPassword("PassOne!111", got.PasswordHash); ok {
			t.Fatalf("old password still valid after rotation")
		}
		assertSessionValid(t, s, sid, u.ID, false)
		assertTokenValid(t, s, tok, u.ID, false)
		// 轮换后新发的凭据在下一次幂等重启中必须保留
		sid2, tok2 := seedSessionAndToken(t, s, u.ID, "after-rotate")
		if act, err := s.EnsureBootstrapAdmin("admin", "PassTwo!222", auth.HashPassword, auth.VerifyPassword); err != nil || act != "unchanged" {
			t.Fatalf("second restart: act=%q err=%v", act, err)
		}
		assertSessionValid(t, s, sid2, u.ID, true)
		assertTokenValid(t, s, tok2, u.ID, true)
	})

	t.Run("reenable_disabled_designated_admin_revokes_credentials", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		if _, err := s.EnsureBootstrapAdmin("admin", "KeepPass!333", auth.HashPassword, auth.VerifyPassword); err != nil {
			t.Fatal(err)
		}
		u, _ := s.GetUserByUsername("admin")
		if err := s.AdminSetUserDisabled(u.ID, true); err != nil {
			t.Fatal(err)
		}
		// 禁用后直接补种会话/PAT（模拟禁用前残留/异常状态），恢复启用时一并撤销
		sid, tok := seedSessionAndToken(t, s, u.ID, "reenable")
		act, err := s.EnsureBootstrapAdmin("admin", "KeepPass!333", auth.HashPassword, auth.VerifyPassword)
		if err != nil || act != "synced" {
			t.Fatalf("expected synced on re-enable, got act=%q err=%v", act, err)
		}
		got, _ := s.GetUserByUsername("admin")
		if got.Disabled {
			t.Fatalf("designated admin should be re-enabled")
		}
		if ok, _ := auth.VerifyPassword("KeepPass!333", got.PasswordHash); !ok {
			t.Fatalf("password should stay unchanged on re-enable")
		}
		assertSessionValid(t, s, sid, u.ID, false)
		assertTokenValid(t, s, tok, u.ID, false)
	})

	t.Run("demotes_other_admins_preserves_data_and_revokes_their_credentials", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		if _, err := s.EnsureBootstrapAdmin("admin", "RootPass!444", auth.HashPassword, auth.VerifyPassword); err != nil {
			t.Fatal(err)
		}
		root, _ := s.GetUserByUsername("admin")
		rootSid, rootTok := seedSessionAndToken(t, s, root.ID, "root-keep")

		legacyHash, _ := auth.HashPassword("LegacyPass!555")
		legacy, err := s.CreateUser("legacy", legacyHash)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.AdminSetUserRole(legacy.ID, "admin"); err != nil {
			t.Fatal(err)
		}
		legacySid, legacyTok := seedSessionAndToken(t, s, legacy.ID, "legacy")
		// 旧管理员名下的数据：技能与版本归属不得因降权改变
		skillID, err := s.CreateSkill(legacy.ID, "legacy-skill", "旧管理员技能", "", "", "public")
		if err != nil {
			t.Fatalf("CreateSkill: %v", err)
		}
		if _, err := s.CreateVersion(&model.SkillVersion{SkillID: skillID, Version: "1.0.0", SizeBytes: 123, PkgPath: "p", TreePath: "t", CreatedBy: legacy.ID}, "", nil); err != nil {
			t.Fatalf("CreateVersion: %v", err)
		}

		// 指定管理员未变，但存在其他管理员 → 需降级，动作应为 synced
		act, err := s.EnsureBootstrapAdmin("admin", "RootPass!444", auth.HashPassword, auth.VerifyPassword)
		if err != nil || act != "synced" {
			t.Fatalf("expected synced when demoting others, got act=%q err=%v", act, err)
		}
		gotLegacy, _ := s.GetUserByUsername("legacy")
		if gotLegacy.Role != "user" || gotLegacy.Disabled {
			t.Fatalf("legacy admin should be demoted to active user, got %+v", gotLegacy)
		}
		if ok, _ := auth.VerifyPassword("LegacyPass!555", gotLegacy.PasswordHash); !ok {
			t.Fatalf("demotion must not change legacy password")
		}
		// 数据保留且归属不变
		sk, err := s.GetSkillByOwnerName("legacy", "legacy-skill", false)
		if err != nil || sk.OwnerID != legacy.ID || sk.ID != skillID {
			t.Fatalf("legacy skill must be preserved, got %+v err=%v", sk, err)
		}
		if vs, err := s.ListVersions(skillID); err != nil || len(vs) != 1 {
			t.Fatalf("legacy skill versions must be preserved, got %v err=%v", vs, err)
		}
		assertSessionValid(t, s, legacySid, legacy.ID, false)
		assertTokenValid(t, s, legacyTok, legacy.ID, false)
		// 指定管理员在无变化时不得被误撤销
		assertSessionValid(t, s, rootSid, root.ID, true)
		assertTokenValid(t, s, rootTok, root.ID, true)
		if gotRoot, _ := s.GetUserByUsername("admin"); gotRoot.Role != "admin" {
			t.Fatalf("designated admin must remain admin, got %+v", gotRoot)
		}
		if n := countAdminsDB(t, s); n != 1 {
			t.Fatalf("expected exactly 1 admin after convergence, got %d", n)
		}
		// 再次重启幂等
		if act, err := s.EnsureBootstrapAdmin("admin", "RootPass!444", auth.HashPassword, auth.VerifyPassword); err != nil || act != "unchanged" {
			t.Fatalf("restart after demotion should be unchanged, got act=%q err=%v", act, err)
		}
	})

	t.Run("corrupt_hash_is_treated_as_credential_drift", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		if _, err := s.EnsureBootstrapAdmin("admin", "GoodPass!666", auth.HashPassword, auth.VerifyPassword); err != nil {
			t.Fatal(err)
		}
		u, _ := s.GetUserByUsername("admin")
		if _, err := s.DB.Exec(`UPDATE users SET password_hash='not-a-valid-phc-hash' WHERE id=?`, u.ID); err != nil {
			t.Fatal(err)
		}
		act, err := s.EnsureBootstrapAdmin("admin", "GoodPass!666", auth.HashPassword, auth.VerifyPassword)
		if err != nil || act != "synced" {
			t.Fatalf("corrupt hash should resync, got act=%q err=%v", act, err)
		}
		got, _ := s.GetUserByUsername("admin")
		if ok, _ := auth.VerifyPassword("GoodPass!666", got.PasswordHash); !ok {
			t.Fatalf("password not restored after corrupt hash")
		}
	})

	t.Run("restart_persistence_across_reopen", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "data")
		s1, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s1.EnsureBootstrapAdmin("admin", "Persist!777", auth.HashPassword, auth.VerifyPassword); err != nil {
			t.Fatal(err)
		}
		u, _ := s1.GetUserByUsername("admin")
		sid, tok := seedSessionAndToken(t, s1, u.ID, "persist-keep")
		lh, _ := auth.HashPassword("LegacyPass!888")
		legacy, _ := s1.CreateUser("legacy", lh)
		_ = s1.AdminSetUserRole(legacy.ID, "admin")
		lsid, ltok := seedSessionAndToken(t, s1, legacy.ID, "persist-legacy")
		if act, err := s1.EnsureBootstrapAdmin("admin", "Persist!777", auth.HashPassword, auth.VerifyPassword); err != nil || act != "synced" {
			t.Fatalf("demote legacy on first boot: act=%q err=%v", act, err)
		}
		if err := s1.Close(); err != nil {
			t.Fatal(err)
		}

		// 模拟进程重启：重新打开同一目录
		s2, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer s2.Close()
		act, err := s2.EnsureBootstrapAdmin("admin", "Persist!777", auth.HashPassword, auth.VerifyPassword)
		if err != nil || act != "unchanged" {
			t.Fatalf("restart should be idempotent, got act=%q err=%v", act, err)
		}
		got, err := s2.GetUserByUsername("admin")
		if err != nil || got.Role != "admin" {
			t.Fatalf("admin not persisted: %+v err=%v", got, err)
		}
		if ok, _ := auth.VerifyPassword("Persist!777", got.PasswordHash); !ok {
			t.Fatalf("admin password not persisted")
		}
		gotLegacy, err := s2.GetUserByUsername("legacy")
		if err != nil || gotLegacy.Role != "user" {
			t.Fatalf("demotion not persisted: %+v err=%v", gotLegacy, err)
		}
		// 指定管理员凭据保留；被降级管理员的撤销状态持久保留
		assertSessionValid(t, s2, sid, u.ID, true)
		assertTokenValid(t, s2, tok, u.ID, true)
		assertSessionValid(t, s2, lsid, legacy.ID, false)
		assertTokenValid(t, s2, ltok, legacy.ID, false)
		if n := countAdminsDB(t, s2); n != 1 {
			t.Fatalf("expected exactly 1 admin after restart, got %d", n)
		}
	})

	t.Run("transaction_rollback_on_hash_failure", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		boom := errors.New("hash unavailable")
		failHash := func(string) (string, error) { return "", boom }
		act, err := s.EnsureBootstrapAdmin("admin", "AnyPass!999", failHash, auth.VerifyPassword)
		if !errors.Is(err, boom) || act != "" {
			t.Fatalf("expected hash failure, got act=%q err=%v", act, err)
		}
		if n, _ := s.CountUsers(); n != 0 {
			t.Fatalf("failed create must roll back, users=%d", n)
		}
		if n := countAdminsDB(t, s); n != 0 {
			t.Fatalf("failed create must not leave admin, admins=%d", n)
		}
	})

	t.Run("transaction_rollback_when_demotion_fails", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		if _, err := s.EnsureBootstrapAdmin("admin", "PassOne!111", auth.HashPassword, auth.VerifyPassword); err != nil {
			t.Fatal(err)
		}
		root, _ := s.GetUserByUsername("admin")
		rsid, rtok := seedSessionAndToken(t, s, root.ID, "rb-root")
		lh, _ := auth.HashPassword("LegacyPass!222")
		legacy, _ := s.CreateUser("legacy", lh)
		_ = s.AdminSetUserRole(legacy.ID, "admin")
		lsid, ltok := seedSessionAndToken(t, s, legacy.ID, "rb-legacy")

		// 在降级语句处强制失败：验证此前已执行的密码同步/吊销被整体回滚
		if _, err := s.DB.Exec(`CREATE TRIGGER fail_demote BEFORE UPDATE OF role ON users
			WHEN NEW.role='user' BEGIN SELECT RAISE(ABORT, 'forced rollback'); END`); err != nil {
			t.Fatalf("create trigger: %v", err)
		}
		act, err := s.EnsureBootstrapAdmin("admin", "PassTwo!333", auth.HashPassword, auth.VerifyPassword)
		if err == nil || act != "" {
			t.Fatalf("expected demotion failure, got act=%q err=%v", act, err)
		}
		// 全量回滚：密码仍是旧口令，旧会话/PAT 未被吊销，legacy 仍是管理员
		gotRoot, _ := s.GetUserByUsername("admin")
		if ok, _ := auth.VerifyPassword("PassOne!111", gotRoot.PasswordHash); !ok {
			t.Fatalf("password change must be rolled back")
		}
		if ok, _ := auth.VerifyPassword("PassTwo!333", gotRoot.PasswordHash); ok {
			t.Fatalf("new password must not persist after rollback")
		}
		assertSessionValid(t, s, rsid, root.ID, true)
		assertTokenValid(t, s, rtok, root.ID, true)
		gotLegacy, _ := s.GetUserByUsername("legacy")
		if gotLegacy.Role != "admin" {
			t.Fatalf("legacy demotion must be rolled back, role=%q", gotLegacy.Role)
		}
		assertSessionValid(t, s, lsid, legacy.ID, true)
		assertTokenValid(t, s, ltok, legacy.ID, true)
		if n := countAdminsDB(t, s); n != 2 {
			t.Fatalf("expected both admins intact after rollback, admins=%d", n)
		}
	})
}

// 事务内各失败分支（哈希/写库/吊销/降级失败）必须整体回滚，不得留下半同步状态。
func TestEnsureBootstrapAdminRollbackAndErrorBranches(t *testing.T) {
	t.Run("create_insert_error_rolls_back", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		if _, err := s.DB.Exec(`CREATE TRIGGER fail_user_insert BEFORE INSERT ON users
			BEGIN SELECT RAISE(ABORT, 'forced insert failure'); END`); err != nil {
			t.Fatal(err)
		}
		act, err := s.EnsureBootstrapAdmin("admin", "InitPass!123", auth.HashPassword, auth.VerifyPassword)
		if err == nil || act != "" {
			t.Fatalf("expected insert error, got act=%q err=%v", act, err)
		}
		if n, _ := s.CountUsers(); n != 0 {
			t.Fatalf("failed insert must roll back, users=%d", n)
		}
	})

	t.Run("sync_hash_failure_rolls_back", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		if _, err := s.EnsureBootstrapAdmin("admin", "PassOne!111", auth.HashPassword, auth.VerifyPassword); err != nil {
			t.Fatal(err)
		}
		root, _ := s.GetUserByUsername("admin")
		rsid, rtok := seedSessionAndToken(t, s, root.ID, "hashfail-root")
		lh, _ := auth.HashPassword("LegacyPass!222")
		legacy, _ := s.CreateUser("legacy", lh)
		_ = s.AdminSetUserRole(legacy.ID, "admin")

		boom := errors.New("hash down")
		failHash := func(string) (string, error) { return "", boom }
		act, err := s.EnsureBootstrapAdmin("admin", "PassTwo!333", failHash, auth.VerifyPassword)
		if !errors.Is(err, boom) || act != "" {
			t.Fatalf("expected hash failure, got act=%q err=%v", act, err)
		}
		got, _ := s.GetUserByUsername("admin")
		if ok, _ := auth.VerifyPassword("PassOne!111", got.PasswordHash); !ok {
			t.Fatalf("password must stay unchanged after hash failure")
		}
		assertSessionValid(t, s, rsid, root.ID, true)
		assertTokenValid(t, s, rtok, root.ID, true)
		if g, _ := s.GetUserByUsername("legacy"); g.Role != "admin" {
			t.Fatalf("legacy must remain admin after rollback, role=%q", g.Role)
		}
	})

	t.Run("sync_password_update_error_rolls_back", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		if _, err := s.EnsureBootstrapAdmin("admin", "PassOne!111", auth.HashPassword, auth.VerifyPassword); err != nil {
			t.Fatal(err)
		}
		root, _ := s.GetUserByUsername("admin")
		rsid, rtok := seedSessionAndToken(t, s, root.ID, "pwfail-root")
		if _, err := s.DB.Exec(`CREATE TRIGGER fail_pw_update BEFORE UPDATE OF password_hash ON users
			BEGIN SELECT RAISE(ABORT, 'forced password update failure'); END`); err != nil {
			t.Fatal(err)
		}
		act, err := s.EnsureBootstrapAdmin("admin", "PassTwo!333", auth.HashPassword, auth.VerifyPassword)
		if err == nil || act != "" {
			t.Fatalf("expected password update error, got act=%q err=%v", act, err)
		}
		got, _ := s.GetUserByUsername("admin")
		if ok, _ := auth.VerifyPassword("PassOne!111", got.PasswordHash); !ok {
			t.Fatalf("password must stay old after failed update")
		}
		assertSessionValid(t, s, rsid, root.ID, true)
		assertTokenValid(t, s, rtok, root.ID, true)
	})

	t.Run("reenable_update_error_rolls_back", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		if _, err := s.EnsureBootstrapAdmin("admin", "KeepPass!333", auth.HashPassword, auth.VerifyPassword); err != nil {
			t.Fatal(err)
		}
		root, _ := s.GetUserByUsername("admin")
		if err := s.AdminSetUserDisabled(root.ID, true); err != nil {
			t.Fatal(err)
		}
		rsid, rtok := seedSessionAndToken(t, s, root.ID, "disablefail-root")
		if _, err := s.DB.Exec(`CREATE TRIGGER fail_enable BEFORE UPDATE OF disabled ON users
			BEGIN SELECT RAISE(ABORT, 'forced enable failure'); END`); err != nil {
			t.Fatal(err)
		}
		act, err := s.EnsureBootstrapAdmin("admin", "KeepPass!333", auth.HashPassword, auth.VerifyPassword)
		if err == nil || act != "" {
			t.Fatalf("expected enable update error, got act=%q err=%v", act, err)
		}
		got, _ := s.GetUserByUsername("admin")
		if !got.Disabled {
			t.Fatalf("disabled flag must roll back to disabled")
		}
		assertSessionValid(t, s, rsid, root.ID, true)
		// 禁用账号的 VerifyToken 一律拒绝，故直接检查数据库确认 PAT 未被吊销
		var revoked int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM tokens WHERE token_hash=? AND revoked_at IS NULL`,
			auth.HashToken(rtok)).Scan(&revoked); err != nil || revoked != 1 {
			t.Fatalf("token must not be revoked after rollback, count=%d err=%v", revoked, err)
		}
	})

	t.Run("revoke_token_update_error_rolls_back_rotation", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		if _, err := s.EnsureBootstrapAdmin("admin", "PassOne!111", auth.HashPassword, auth.VerifyPassword); err != nil {
			t.Fatal(err)
		}
		root, _ := s.GetUserByUsername("admin")
		rsid, rtok := seedSessionAndToken(t, s, root.ID, "revokefail-root")
		if _, err := s.DB.Exec(`CREATE TRIGGER fail_token_revoke BEFORE UPDATE ON tokens
			BEGIN SELECT RAISE(ABORT, 'forced token revoke failure'); END`); err != nil {
			t.Fatal(err)
		}
		act, err := s.EnsureBootstrapAdmin("admin", "PassTwo!333", auth.HashPassword, auth.VerifyPassword)
		if err == nil || act != "" {
			t.Fatalf("expected token revoke error, got act=%q err=%v", act, err)
		}
		got, _ := s.GetUserByUsername("admin")
		if ok, _ := auth.VerifyPassword("PassOne!111", got.PasswordHash); !ok {
			t.Fatalf("password change must roll back when revoke fails")
		}
		assertSessionValid(t, s, rsid, root.ID, true)
		assertTokenValid(t, s, rtok, root.ID, true)
	})

	t.Run("demotion_revoke_error_rolls_back_demotion", func(t *testing.T) {
		s := bootstrapTestStore(t, "")
		if _, err := s.EnsureBootstrapAdmin("admin", "RootPass!444", auth.HashPassword, auth.VerifyPassword); err != nil {
			t.Fatal(err)
		}
		root, _ := s.GetUserByUsername("admin")
		rsid, rtok := seedSessionAndToken(t, s, root.ID, "demote-err-root")
		lh, _ := auth.HashPassword("LegacyPass!555")
		legacy, _ := s.CreateUser("legacy", lh)
		_ = s.AdminSetUserRole(legacy.ID, "admin")
		lsid, ltok := seedSessionAndToken(t, s, legacy.ID, "demote-err-legacy")
		if _, err := s.DB.Exec(`CREATE TRIGGER fail_demote_revoke BEFORE UPDATE ON tokens
			BEGIN SELECT RAISE(ABORT, 'forced demotion revoke failure'); END`); err != nil {
			t.Fatal(err)
		}
		act, err := s.EnsureBootstrapAdmin("admin", "RootPass!444", auth.HashPassword, auth.VerifyPassword)
		if err == nil || act != "" {
			t.Fatalf("expected demotion revoke error, got act=%q err=%v", act, err)
		}
		if g, _ := s.GetUserByUsername("legacy"); g.Role != "admin" {
			t.Fatalf("demotion must roll back, role=%q", g.Role)
		}
		assertSessionValid(t, s, lsid, legacy.ID, true)
		assertTokenValid(t, s, ltok, legacy.ID, true)
		assertSessionValid(t, s, rsid, root.ID, true)
		assertTokenValid(t, s, rtok, root.ID, true)
	})
}
