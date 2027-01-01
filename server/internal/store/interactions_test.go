package store

import (
	"database/sql"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"skillhub/internal/model"
)

// ---------------------------------------------------------------- 测试辅助

func v3CreateUser(t *testing.T, s *Store, name string) *model.User {
	t.Helper()
	u, err := s.CreateUser(name, "hash-"+name)
	if err != nil {
		t.Fatalf("CreateUser(%s): %v", name, err)
	}
	return u
}

func v3CreateSkill(t *testing.T, s *Store, ownerID int64, name, cat, vis string, tags []string) int64 {
	t.Helper()
	id, err := s.CreateSkill(ownerID, name, name, "desc-"+name, cat, vis)
	if err != nil {
		t.Fatalf("CreateSkill(%s): %v", name, err)
	}
	if len(tags) > 0 {
		if err := s.SetSkillTags(id, tags); err != nil {
			t.Fatalf("SetSkillTags(%s): %v", name, err)
		}
	}
	return id
}

func v3InsertDownloadAt(t *testing.T, s *Store, skillID int64, ts time.Time) {
	t.Helper()
	_, err := s.DB.Exec(`INSERT INTO downloads(skill_id, ip_hash, source, created_at) VALUES (?,?,?,?)`,
		skillID, fmt.Sprintf("ip-%d-%d", skillID, ts.UnixNano()), "web", ts.UTC().Format(time.RFC3339))
	if err != nil {
		t.Fatalf("insert download: %v", err)
	}
}

func v3InsertRatingAt(t *testing.T, s *Store, userID, skillID int64, score int, ts time.Time) {
	t.Helper()
	u := ts.UTC().Format(time.RFC3339)
	_, err := s.DB.Exec(`INSERT INTO ratings(user_id, skill_id, score, created_at, updated_at) VALUES (?,?,?,?,?)`,
		userID, skillID, score, u, u)
	if err != nil {
		t.Fatalf("insert rating: %v", err)
	}
}

func v3SkillIDs(items []*model.Skill) []int64 {
	out := make([]int64, len(items))
	for i, sk := range items {
		out[i] = sk.ID
	}
	return out
}

func v3RankingIDs(items []*RankingItem) []int64 {
	out := make([]int64, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}

func v3EqualIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func v3ContainsID(ids []int64, want int64) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func v3TableExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n); err != nil {
		t.Fatalf("check table %s: %v", name, err)
	}
	return n == 1
}

func v3IndexOnTable(t *testing.T, db *sql.DB, name string) string {
	t.Helper()
	var tbl string
	err := db.QueryRow(`SELECT tbl_name FROM sqlite_master WHERE type='index' AND name=?`, name).Scan(&tbl)
	if err == sql.ErrNoRows {
		return ""
	}
	if err != nil {
		t.Fatalf("check index %s: %v", name, err)
	}
	return tbl
}

// v3BuildLegacyDB 构造真实 V1 或 V2 结构的存量库（不经过 Open 的全量迁移链）。
func v3BuildLegacyDB(t *testing.T, dir string, version int) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir legacy: %v", err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("sql.Open legacy: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	for _, p := range []string{"PRAGMA foreign_keys=ON", "PRAGMA journal_mode=WAL", "PRAGMA busy_timeout=5000"} {
		if _, err := db.Exec(p); err != nil {
			t.Fatalf("legacy pragma: %v", err)
		}
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		t.Fatalf("create schema_version: %v", err)
	}
	ls := &Store{DB: db, DataDir: dir}
	if err := ls.migrateV1(); err != nil {
		t.Fatalf("migrateV1: %v", err)
	}
	if version >= 2 {
		if err := ls.migrateV2(); err != nil {
			t.Fatalf("migrateV2: %v", err)
		}
	}
	// V1 users 无 disabled 列，统一用原生 INSERT 构造 V1/V2 共有列的存量用户。
	res, err := db.Exec(`INSERT INTO users(username, password_hash, role, created_at) VALUES (?,?,?,?)`,
		"legacy-owner", "hash-legacy", "user", nowStr())
	if err != nil {
		t.Fatalf("legacy insert user: %v", err)
	}
	uid, _ := res.LastInsertId()
	u := &model.User{ID: uid}
	if _, err := ls.CreateSkill(u.ID, "legacy-skill", "Legacy", "before upgrade", "dev", "public"); err != nil {
		t.Fatalf("legacy CreateSkill: %v", err)
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatalf("legacy checkpoint: %v", err)
	}
}

// ---------------------------------------------------------------- 迁移契约

func TestV3MigrationFreshSchemaConstraintsAndIndexes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open fresh: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	var maxV, v3Rows int
	if err := s.DB.QueryRow(`SELECT COALESCE(MAX(version),0), COUNT(*) FROM schema_version WHERE version=3`).Scan(&maxV, &v3Rows); err != nil {
		t.Fatalf("query schema_version: %v", err)
	}
	if maxV != 3 || v3Rows != 1 {
		t.Fatalf("schema_version: max=%d v3rows=%d, want 3,1", maxV, v3Rows)
	}
	if _, err := os.Stat(filepath.Join(dir, "app.db.pre-v3.bak")); !os.IsNotExist(err) {
		t.Fatalf("fresh V3 DB must not create pre-v3 backup, stat err=%v", err)
	}

	for _, tbl := range []string{"favorites", "ratings"} {
		rows, err := s.DB.Query(`PRAGMA table_info(` + tbl + `)`)
		if err != nil {
			t.Fatalf("table_info %s: %v", tbl, err)
		}
		cols := map[string]struct{ notnull, pk int }{}
		for rows.Next() {
			var cid int
			var name, ctype string
			var notnull, pk int
			var dflt any
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				rows.Close()
				t.Fatalf("scan table_info: %v", err)
			}
			cols[name] = struct{ notnull, pk int }{notnull, pk}
		}
		rows.Close()
		if cols["user_id"].pk != 1 || cols["skill_id"].pk != 2 {
			t.Fatalf("%s composite PK order wrong: %+v", tbl, cols)
		}
		if cols["created_at"].notnull != 1 {
			t.Fatalf("%s created_at must be NOT NULL", tbl)
		}
		frows, err := s.DB.Query(`PRAGMA foreign_key_list(` + tbl + `)`)
		if err != nil {
			t.Fatalf("foreign_key_list %s: %v", tbl, err)
		}
		cascades := map[string]bool{}
		for frows.Next() {
			var id, seq int
			var refTbl, fromCol, toCol, onUpd, onDel, match string
			if err := frows.Scan(&id, &seq, &refTbl, &fromCol, &toCol, &onUpd, &onDel, &match); err != nil {
				frows.Close()
				t.Fatalf("scan fk: %v", err)
			}
			if toCol != "id" {
				t.Errorf("%s FK %s references %s(%s), want id", tbl, fromCol, refTbl, toCol)
			}
			if onDel == "CASCADE" {
				cascades[refTbl] = true
			}
		}
		frows.Close()
		if !cascades["users"] || !cascades["skills"] {
			t.Fatalf("%s must cascade on users and skills delete: %v", tbl, cascades)
		}
	}
	if got := v3IndexOnTable(t, s.DB, "idx_favorites_skill"); got != "favorites" {
		t.Fatalf("idx_favorites_skill on %q, want favorites", got)
	}
	if got := v3IndexOnTable(t, s.DB, "idx_ratings_skill"); got != "ratings" {
		t.Fatalf("idx_ratings_skill on %q, want ratings", got)
	}

	owner := v3CreateUser(t, s, "owner-u")
	voter := v3CreateUser(t, s, "voter-u")
	sid := v3CreateSkill(t, s, owner.ID, "sk", "dev", "public", nil)

	for _, bad := range []int{0, 6, -1} {
		if _, err := s.DB.Exec(`INSERT INTO ratings(user_id, skill_id, score, created_at, updated_at) VALUES (?,?,?,?,?)`,
			voter.ID, sid, bad, nowStr(), nowStr()); err == nil {
			t.Fatalf("DB CHECK allowed score=%d", bad)
		}
		if err := s.SetRating(voter.ID, sid, bad); err == nil {
			t.Fatalf("SetRating store DB constraint allowed score=%d", bad)
		}
	}
	if _, err := s.DB.Exec(`INSERT INTO favorites(user_id, skill_id, created_at) VALUES (?,?,NULL)`, voter.ID, sid); err == nil {
		t.Fatal("favorites allowed NULL created_at")
	}
	if err := s.SetRating(voter.ID, sid, 1); err != nil {
		t.Fatalf("SetRating 1 failed: %v", err)
	}
	if err := s.SetRating(voter.ID, sid, 5); err != nil {
		t.Fatalf("SetRating 5 failed: %v", err)
	}
	if _, err := s.DB.Exec(`INSERT INTO favorites(user_id, skill_id, created_at) VALUES (?,?,?)`, voter.ID, sid, nowStr()); err != nil {
		t.Fatalf("valid favorite insert failed: %v", err)
	}
	if _, err := s.DB.Exec(`INSERT INTO favorites(user_id, skill_id, created_at) VALUES (?,?,?)`, voter.ID, sid, nowStr()); err == nil {
		t.Fatal("duplicate favorite composite PK succeeded in raw SQL")
	}
}

func TestV3MigrationFromV1AndV2BackupReopenAndRollbackCompat(t *testing.T) {
	for _, legacyV := range []int{1, 2} {
		t.Run(fmt.Sprintf("from-v%d", legacyV), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "data")
			v3BuildLegacyDB(t, dir, legacyV)

			s, err := Open(dir)
			if err != nil {
				t.Fatalf("Open upgrade from v%d: %v", legacyV, err)
			}
			defer func() { _ = s.Close() }()

			var maxV, cnt3 int
			if err := s.DB.QueryRow(`SELECT COALESCE(MAX(version),0), COALESCE(SUM(CASE WHEN version=3 THEN 1 ELSE 0 END),0) FROM schema_version`).Scan(&maxV, &cnt3); err != nil || maxV != 3 || cnt3 != 1 {
				t.Fatalf("after upgrade schema_version max=%d cnt3=%d err=%v", maxV, cnt3, err)
			}
			u, err := s.GetUserByUsername("legacy-owner")
			if err != nil {
				t.Fatalf("legacy user lost after upgrade: %v", err)
			}
			sk, err := s.GetSkillByOwnerName("legacy-owner", "legacy-skill", false)
			if err != nil {
				t.Fatalf("legacy skill lost after upgrade: %v", err)
			}
			voter := v3CreateUser(t, s, "post-voter")
			if err := s.AddFavorite(voter.ID, sk.ID); err != nil {
				t.Fatalf("AddFavorite after upgrade: %v", err)
			}
			if err := s.SetRating(voter.ID, sk.ID, 4); err != nil {
				t.Fatalf("SetRating after upgrade: %v", err)
			}

			// 升级前备份必须是 V3 事务前的快照（链式迁移下为 V2 状态，尚无 favorites 表），
			// 含存量数据、不含升级后才写入的用户，且重开后不被覆盖。
			bakPath := filepath.Join(dir, "app.db.pre-v3.bak")
			assertBackupLegacy := func() {
				t.Helper()
				bdb, err := sql.Open("sqlite", bakPath)
				if err != nil {
					t.Fatalf("open backup: %v", err)
				}
				defer bdb.Close()
				var bv, nu, nVoter, nFavTbl int
				if err := bdb.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&bv); err != nil {
					t.Fatalf("backup max version: %v", err)
				}
				if err := bdb.QueryRow(`SELECT COUNT(*) FROM users WHERE username='legacy-owner'`).Scan(&nu); err != nil {
					t.Fatalf("backup users: %v", err)
				}
				if err := bdb.QueryRow(`SELECT COUNT(*) FROM users WHERE username='post-voter'`).Scan(&nVoter); err != nil {
					t.Fatalf("backup post-voter count: %v", err)
				}
				if err := bdb.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='favorites'`).Scan(&nFavTbl); err != nil {
					t.Fatalf("backup sqlite_master: %v", err)
				}
				if bv != 2 || nu != 1 || nVoter != 0 || nFavTbl != 0 {
					t.Fatalf("backup pre-V3 snapshot: version=%d legacyUsers=%d postVoter=%d favTable=%d, want 2,1,0,0",
						bv, nu, nVoter, nFavTbl)
				}
			}
			assertBackupLegacy()

			if err := s.Close(); err != nil {
				t.Fatalf("Close before reopen: %v", err)
			}
			s2, err := Open(dir)
			if err != nil {
				t.Fatalf("reopen migrated V3 store: %v", err)
			}
			defer func() { _ = s2.Close() }()
			if fav, err := s2.HasFavorite(voter.ID, sk.ID); err != nil || !fav {
				t.Fatalf("favorite lost on reopen: fav=%v err=%v", fav, err)
			}
			if score, ok, err := s2.GetRating(voter.ID, sk.ID); err != nil || !ok || score != 4 {
				t.Fatalf("rating lost on reopen: score=%d ok=%v err=%v", score, ok, err)
			}
			if err := s2.DB.QueryRow(`SELECT COUNT(*) FROM schema_version WHERE version=3`).Scan(&cnt3); err != nil || cnt3 != 1 {
				t.Fatalf("reopen inserted duplicate v3 version row: cnt=%d err=%v", cnt3, err)
			}
			assertBackupLegacy()

			// 模拟回退到旧版应用：旧代码只读写旧表、忽略 favorites/ratings 新表。
			rdb, err := sql.Open("sqlite", filepath.Join(dir, "app.db"))
			if err != nil {
				t.Fatalf("rollback raw open: %v", err)
			}
			defer rdb.Close()
			if _, err := rdb.Exec(`PRAGMA foreign_keys=ON`); err != nil {
				t.Fatalf("rollback pragma: %v", err)
			}
			if _, err := rdb.Exec(`INSERT INTO users(username, password_hash, role, disabled, created_at) VALUES (?,?,?,?,?)`,
				"legacy-binary-user", "hash", "user", 0, nowStr()); err != nil {
				t.Fatalf("V2 binary INSERT into users after V3 upgrade failed: %v", err)
			}
			var legacySkillCount int
			if err := rdb.QueryRow(`SELECT COUNT(*) FROM skills WHERE name='legacy-skill'`).Scan(&legacySkillCount); err != nil || legacySkillCount != 1 {
				t.Fatalf("legacy query skills failed: n=%d err=%v", legacySkillCount, err)
			}
			_ = u
		})
	}
}

func TestV3MigrationFailureRollsBackAtomically(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	v3BuildLegacyDB(t, dir, 2)

	db, err := sql.Open("sqlite", filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA foreign_keys=ON`); err != nil {
		t.Fatalf("pragma: %v", err)
	}
	// 预占 idx_ratings_skill 名称，使迁移在创建完 favorites 表与其索引后才失败。
	if _, err := db.Exec(`CREATE INDEX idx_ratings_skill ON skills(id)`); err != nil {
		t.Fatalf("pre-create conflicting index: %v", err)
	}
	s := &Store{DB: db, DataDir: dir}
	err = s.migrate()
	if err == nil {
		t.Fatal("migrate succeeded despite conflicting index idx_ratings_skill, want rollback error")
	}

	if v3TableExists(t, db, "favorites") || v3TableExists(t, db, "ratings") {
		t.Fatal("failed migrateV3 left partially created favorites/ratings tables (transaction not rolled back)")
	}
	if tbl := v3IndexOnTable(t, db, "idx_favorites_skill"); tbl != "" {
		t.Fatalf("failed migrateV3 left partial index idx_favorites_skill on %s", tbl)
	}
	if tbl := v3IndexOnTable(t, db, "idx_ratings_skill"); tbl != "skills" {
		t.Fatalf("conflicting index altered unexpectedly: tbl=%q", tbl)
	}
	var maxV int
	if err := db.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&maxV); err != nil || maxV != 2 {
		t.Fatalf("schema_version after failed migration = %d (err=%v), want 2", maxV, err)
	}
	var userOK int
	if err := db.QueryRow(`SELECT COUNT(*) FROM users WHERE username='legacy-owner'`).Scan(&userOK); err != nil || userOK != 1 {
		t.Fatalf("legacy user lost after failed migration rollback: n=%d err=%v", userOK, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "app.db.pre-v3.bak")); err != nil {
		t.Fatalf("pre-upgrade backup should exist before migration attempt: %v", err)
	}
}

func TestV3ForeignKeyCascadeAndAdminHardDelete(t *testing.T) {
	s := openTestStore(t)
	owner := v3CreateUser(t, s, "fk-owner")
	u1 := v3CreateUser(t, s, "fk-u1")
	u2 := v3CreateUser(t, s, "fk-u2")
	s1 := v3CreateSkill(t, s, owner.ID, "fk-s1", "dev", "public", nil)
	s2 := v3CreateSkill(t, s, owner.ID, "fk-s2", "dev", "public", nil)

	for _, uid := range []int64{u1.ID, u2.ID} {
		for _, sid := range []int64{s1, s2} {
			if err := s.AddFavorite(uid, sid); err != nil {
				t.Fatal(err)
			}
			if err := s.SetRating(uid, sid, 3); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := s.DB.Exec(`DELETE FROM skills WHERE id=?`, s1); err != nil {
		t.Fatalf("hard delete skill: %v", err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM favorites WHERE skill_id=?`, s1).Scan(&n); err != nil || n != 0 {
		t.Fatalf("favorites not cascaded on skill delete: n=%d err=%v", n, err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM ratings WHERE skill_id=?`, s1).Scan(&n); err != nil || n != 0 {
		t.Fatalf("ratings not cascaded on skill delete: n=%d err=%v", n, err)
	}

	// AdminDeleteUser 硬删用户应级联清理其投票与收藏（u2 的保留）。
	if err := s.AdminDeleteUser(u1.ID); err != nil {
		t.Fatalf("AdminDeleteUser: %v", err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM favorites WHERE user_id=?`, u1.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("AdminDeleteUser left user favorites: n=%d err=%v", n, err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM ratings WHERE user_id=?`, u1.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("AdminDeleteUser left user ratings: n=%d err=%v", n, err)
	}
	if has, _ := s.HasFavorite(u2.ID, s2); !has {
		t.Fatal("other user's favorite wrongly removed")
	}
}

// ---------------------------------------------------------------- 收藏与评分存储

func TestFavoriteStoreIdempotencyCountsAndTimestamps(t *testing.T) {
	s := openTestStore(t)
	u := v3CreateUser(t, s, "fav-u")
	owner := v3CreateUser(t, s, "fav-owner")
	sid := v3CreateSkill(t, s, owner.ID, "fav-sk", "dev", "public", nil)

	if ok, err := s.HasFavorite(u.ID, sid); err != nil || ok {
		t.Fatalf("initial HasFavorite = %v, %v", ok, err)
	}
	for i := 0; i < 3; i++ {
		if err := s.AddFavorite(u.ID, sid); err != nil {
			t.Fatalf("AddFavorite #%d: %v", i, err)
		}
	}
	if n, _ := s.CountFavorites(sid); n != 1 {
		t.Fatalf("idempotent AddFavorite count = %d, want 1", n)
	}
	var created string
	if err := s.DB.QueryRow(`SELECT created_at FROM favorites WHERE user_id=? AND skill_id=?`, u.ID, sid).Scan(&created); err != nil {
		t.Fatal(err)
	}
	ts, err := time.Parse(time.RFC3339, created)
	if err != nil || ts.Location() != time.UTC {
		t.Fatalf("favorite created_at not UTC RFC3339: %q err=%v", created, err)
	}
	for i := 0; i < 2; i++ {
		if err := s.RemoveFavorite(u.ID, sid); err != nil {
			t.Fatalf("RemoveFavorite #%d: %v", i, err)
		}
	}
	if ok, _ := s.HasFavorite(u.ID, sid); ok {
		t.Fatal("HasFavorite true after RemoveFavorite")
	}
	if n, _ := s.CountFavorites(sid); n != 0 {
		t.Fatalf("CountFavorites after remove = %d, want 0", n)
	}
}

func TestRatingStoreUpsertUnroundedAggregateAndPublicFields(t *testing.T) {
	s := openTestStore(t)
	owner := v3CreateUser(t, s, "r-owner")
	u1 := v3CreateUser(t, s, "r-u1")
	u2 := v3CreateUser(t, s, "r-u2")
	u3 := v3CreateUser(t, s, "r-u3")
	sid := v3CreateSkill(t, s, owner.ID, "r-sk", "dev", "public", nil)

	avg, n, err := s.SkillRatingAggregate(sid)
	if err != nil || avg != nil || n != 0 {
		t.Fatalf("zero-vote aggregate = %v, %d, %v; want nil,0,nil", avg, n, err)
	}
	if score, ok, err := s.GetRating(u1.ID, sid); err != nil || ok || score != 0 {
		t.Fatalf("empty GetRating = %d,%v,%v", score, ok, err)
	}
	if err := s.SetRating(u1.ID, sid, 5); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRating(u1.ID, sid, 2); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRating(u2.ID, sid, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRating(u3.ID, sid, 2); err != nil {
		t.Fatal(err)
	}
	// 5/3 未舍入均分
	wantAvg := 5.0 / 3.0
	avg, n, err = s.SkillRatingAggregate(sid)
	if err != nil || avg == nil || math.Abs(*avg-wantAvg) > 1e-12 || n != 3 {
		t.Fatalf("aggregate = %v n=%d, want %v n=3 (unrounded)", avg, n, wantAvg)
	}
	if score, ok, _ := s.GetRating(u1.ID, sid); !ok || score != 2 {
		t.Fatalf("updated rating = %d ok=%v, want 2", score, ok)
	}
	sk, err := s.GetSkillByID(sid)
	if err != nil {
		t.Fatal(err)
	}
	if sk.RatingCount != 3 || sk.RatingAvg == nil || math.Abs(*sk.RatingAvg-wantAvg) > 1e-12 {
		t.Fatalf("GetSkillByID rating fields: count=%d avg=%v", sk.RatingCount, sk.RatingAvg)
	}
	list, total, err := s.ListSkills(SkillFilter{Page: 1, Size: 10})
	if err != nil || total != 1 || len(list) != 1 || list[0].RatingCount != 3 || list[0].RatingAvg == nil {
		t.Fatalf("ListSkills rating fields mismatch: total=%d err=%v list=%+v", total, err, list)
	}
	sk0 := v3CreateSkill(t, s, owner.ID, "zero-vote-sk", "dev", "public", nil)
	z, err := s.GetSkillByID(sk0)
	if err != nil || z.RatingAvg != nil || z.RatingCount != 0 {
		t.Fatalf("zero-vote skill rating_avg must be nil: %+v err=%v", z, err)
	}
}

func TestListFavoritesStoreFiltersPrivateDeletedAndPaginates(t *testing.T) {
	s := openTestStore(t)
	owner := v3CreateUser(t, s, "lf-owner")
	u := v3CreateUser(t, s, "lf-user")
	other := v3CreateUser(t, s, "lf-other")

	ids := make([]int64, 5)
	for i := range ids {
		ids[i] = v3CreateSkill(t, s, owner.ID, fmt.Sprintf("lf-%d", i), "dev", "public", nil)
		if err := s.AddFavorite(u.ID, ids[i]); err != nil {
			t.Fatal(err)
		}
		// 固定收藏时间，验证按收藏时间倒序
		ts := time.Now().UTC().Add(time.Duration(i-10) * time.Minute).Format(time.RFC3339)
		if _, err := s.DB.Exec(`UPDATE favorites SET created_at=? WHERE user_id=? AND skill_id=?`, ts, u.ID, ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	priv := v3CreateSkill(t, s, owner.ID, "lf-priv", "dev", "private", nil)
	_ = s.AddFavorite(u.ID, priv)
	gone := v3CreateSkill(t, s, owner.ID, "lf-gone", "dev", "public", nil)
	_ = s.AddFavorite(u.ID, gone)
	_ = s.SoftDeleteSkill(gone)

	otherFav := v3CreateSkill(t, s, owner.ID, "lf-other-only", "dev", "public", nil)
	_ = s.AddFavorite(other.ID, otherFav)

	p1, total, err := s.ListFavorites(u.ID, 1, 2)
	if err != nil || total != 5 || len(p1) != 2 {
		t.Fatalf("page1: total=%d len=%d err=%v, want total=5 len=2", total, len(p1), err)
	}
	p2, total2, err := s.ListFavorites(u.ID, 2, 2)
	if err != nil || total2 != 5 || len(p2) != 2 {
		t.Fatalf("page2: total=%d len=%d err=%v", total2, len(p2), err)
	}
	p3, total3, err := s.ListFavorites(u.ID, 3, 2)
	if err != nil || total3 != 5 || len(p3) != 1 {
		t.Fatalf("page3: total=%d len=%d err=%v", total3, len(p3), err)
	}
	got := append(append(v3SkillIDs(p1), v3SkillIDs(p2)...), v3SkillIDs(p3)...)
	// 按 created_at 倒序即 ids 逆序
	want := []int64{ids[4], ids[3], ids[2], ids[1], ids[0]}
	if !v3EqualIDs(got, want) {
		t.Fatalf("ListFavorites ordered IDs = %v, want %v", got, want)
	}
	for _, sk := range append(append(append([]*model.Skill{}, p1...), p2...), p3...) {
		if sk.Visibility != "public" || sk.DeletedAt != nil || v3EqualIDs([]int64{sk.ID}, []int64{otherFav}) {
			t.Fatalf("non-public or other user's favorite leaked: %+v", sk)
		}
	}
}

// ---------------------------------------------------------------- 榜单

func TestListRankingsDownloadsWindowBoundarySameSecondDedupAndTie(t *testing.T) {
	s := openTestStore(t)
	owner := v3CreateUser(t, s, "rk-owner")
	// sLeft: 仅在左闭边界 from 一条事件 → 恰好 1 次
	// sOutLeft: 在 from-1s 一条事件 → 7d 榜 0 次（不进榜），all 榜按累计值 1 次
	// sRightIn: 当前秒 now（= to-1s）两条事件 → 同秒事件必须计入
	// sAtRightOpen: 恰在右开边界 to 一条事件 → 必须排除
	sLeft := v3CreateSkill(t, s, owner.ID, "rk-left", "dev", "public", nil)
	sOutLeft := v3CreateSkill(t, s, owner.ID, "rk-out-left", "dev", "public", nil)
	sRightIn := v3CreateSkill(t, s, owner.ID, "rk-same-sec", "dev", "public", nil)
	sAtTo := v3CreateSkill(t, s, owner.ID, "rk-at-to", "dev", "public", nil)
	priv := v3CreateSkill(t, s, owner.ID, "rk-priv", "dev", "private", nil)

	var items []*RankingItem
	var gotFrom, gotTo *time.Time
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		now := time.Now().UTC().Truncate(time.Second)
		from := now.AddDate(0, 0, -7)
		// 清理上一轮（若跨秒重试）并写入精确边界时间戳
		if _, err := s.DB.Exec(`DELETE FROM downloads`); err != nil {
			t.Fatal(err)
		}
		v3InsertDownloadAt(t, s, sLeft, from)                      // 左闭边界，包含
		v3InsertDownloadAt(t, s, sOutLeft, from.Add(-time.Second)) // 左界前 1s，排除
		v3InsertDownloadAt(t, s, sRightIn, now)                    // 同秒事件 1
		v3InsertDownloadAt(t, s, sRightIn, now)                    // 同秒事件 2
		v3InsertDownloadAt(t, s, sAtTo, now.Add(time.Second))      // to = now+1s 右开边界，排除
		v3InsertDownloadAt(t, s, priv, now)                        // 私有技能排除

		items, gotFrom, gotTo, err = s.ListRankings("downloads", "7d", 10)
		if err != nil {
			t.Fatalf("ListRankings: %v", err)
		}
		if gotFrom != nil && gotFrom.Equal(from) {
			break
		}
	}
	if gotFrom == nil || gotTo == nil {
		t.Fatal("7d window must return non-nil from/to")
	}
	if dur := gotTo.Sub(*gotFrom); dur < 7*24*time.Hour || dur > 7*24*time.Hour+2*time.Second {
		t.Fatalf("7d window span = %v, want ~168h", dur)
	}
	byID := map[int64]*RankingItem{}
	for i, it := range items {
		if it.Rank != i+1 {
			t.Fatalf("rank[%d] = %d, want %d", i, it.Rank, i+1)
		}
		if it.Votes != 0 {
			t.Fatalf("downloads ranking votes must be 0, got %d", it.Votes)
		}
		byID[it.ID] = it
	}
	if byID[sLeft] == nil || byID[sLeft].Value != 1 {
		t.Fatalf("left-closed boundary event missing: %+v", byID[sLeft])
	}
	if byID[sOutLeft] != nil {
		t.Fatalf("event before left boundary wrongly included: %+v", byID[sOutLeft])
	}
	if byID[sRightIn] == nil || byID[sRightIn].Value != 2 {
		t.Fatalf("same-second current events must be included (count 2): %+v", byID[sRightIn])
	}
	if byID[sAtTo] != nil {
		t.Fatalf("event at right-open to boundary wrongly included: %+v", byID[sAtTo])
	}
	if byID[priv] != nil {
		t.Fatal("private skill leaked into rankings")
	}

	// 同下载数按技能 ID 升序：sLeft 和另一个技能各 1 次
	sTie := v3CreateSkill(t, s, owner.ID, "rk-tie", "dev", "public", nil)
	now := time.Now().UTC().Truncate(time.Second)
	v3InsertDownloadAt(t, s, sTie, now)
	items, _, _, err = s.ListRankings("downloads", "7d", 10)
	if err != nil {
		t.Fatal(err)
	}
	posLeft, posTie := -1, -1
	for i, it := range items {
		if it.ID == sLeft {
			posLeft = i
		}
		if it.ID == sTie {
			posTie = i
		}
	}
	if posLeft < 0 || posTie < 0 || (posLeft < posTie) == (sLeft > sTie) {
		t.Fatalf("equal downloads tie-break by ID asc failed: ids=%v", v3RankingIDs(items))
	}

	// 已去重单技能事件：同 IP 1h 内重复 RecordDownload 只产生一条 downloads 事件
	sDedup := v3CreateSkill(t, s, owner.ID, "rk-dedup", "dev", "public", nil)
	if counted, err := s.RecordDownload(sDedup, 0, nil, "ip-hash-a", "web"); err != nil || !counted {
		t.Fatalf("first RecordDownload: counted=%v err=%v", counted, err)
	}
	if counted, err := s.RecordDownload(sDedup, 0, nil, "ip-hash-a", "web"); err != nil || counted {
		t.Fatalf("second same-IP RecordDownload must dedup: counted=%v err=%v", counted, err)
	}
	if counted, err := s.RecordDownload(sDedup, 0, nil, "ip-hash-b", "cli"); err != nil || !counted {
		t.Fatalf("different IP RecordDownload should count: counted=%v err=%v", counted, err)
	}

	// all 榜沿用累计 download_count，from/to 为 nil
	if _, err := s.DB.Exec(`UPDATE skills SET download_count=? WHERE id=?`, 50, sOutLeft); err != nil {
		t.Fatal(err)
	}
	allItems, allFrom, allTo, err := s.ListRankings("downloads", "all", 10)
	if err != nil || allFrom != nil || allTo != nil {
		t.Fatalf("all rankings from/to must be nil: %v %v %v", allFrom, allTo, err)
	}
	for i, it := range allItems {
		if i > 0 && allItems[i-1].Value < it.Value {
			t.Fatalf("all downloads not sorted desc: %+v", allItems)
		}
		if it.ID == sOutLeft && it.Value != 50 {
			t.Fatalf("all downloads must use cumulative download_count=50, got %v", it.Value)
		}
	}
}

func TestListRankingsRatingWindowOrderNoVotesAndVisibility(t *testing.T) {
	s := openTestStore(t)
	owner := v3CreateUser(t, s, "rt-owner")
	v1 := v3CreateUser(t, s, "rt-v1")
	v2 := v3CreateUser(t, s, "rt-v2")
	v3 := v3CreateUser(t, s, "rt-v3")
	v4 := v3CreateUser(t, s, "rt-v4")

	sTwoFive := v3CreateSkill(t, s, owner.ID, "rt-two-five", "dev", "public", nil) // avg5 votes2
	sOneFive := v3CreateSkill(t, s, owner.ID, "rt-one-five", "dev", "public", nil) // avg5 votes1
	sFrac := v3CreateSkill(t, s, owner.ID, "rt-frac", "dev", "public", nil)        // avg 5/3
	sTieA := v3CreateSkill(t, s, owner.ID, "rt-tie-a", "dev", "public", nil)       // avg4 votes1
	sTieB := v3CreateSkill(t, s, owner.ID, "rt-tie-b", "dev", "public", nil)       // avg4 votes1
	sNoVote := v3CreateSkill(t, s, owner.ID, "rt-novote", "dev", "public", nil)    // 0 votes
	sOldVote := v3CreateSkill(t, s, owner.ID, "rt-oldvote", "dev", "public", nil)  // only 10d-old vote
	sUpdatedRecent := v3CreateSkill(t, s, owner.ID, "rt-upd-recent", "dev", "public", nil)
	sPriv := v3CreateSkill(t, s, owner.ID, "rt-priv", "dev", "private", nil)
	sDel := v3CreateSkill(t, s, owner.ID, "rt-del", "dev", "public", nil)

	_ = s.SetRating(v1.ID, sTwoFive, 5)
	_ = s.SetRating(v2.ID, sTwoFive, 5)
	_ = s.SetRating(v1.ID, sOneFive, 5)
	_ = s.SetRating(v1.ID, sFrac, 1)
	_ = s.SetRating(v2.ID, sFrac, 2)
	_ = s.SetRating(v3.ID, sFrac, 2)
	_ = s.SetRating(v1.ID, sTieA, 4)
	_ = s.SetRating(v2.ID, sTieB, 4)
	_ = s.SetRating(v4.ID, sPriv, 5)
	_ = s.SetRating(v4.ID, sDel, 5)
	_ = s.SoftDeleteSkill(sDel)

	now := time.Now().UTC()
	v3InsertRatingAt(t, s, v4.ID, sOldVote, 5, now.AddDate(0, 0, -10)) // 10 天前，超出 7d 在 30d 内
	v3InsertRatingAt(t, s, v4.ID, sUpdatedRecent, 3, now.AddDate(0, 0, -10))
	// 最新投票时间入窗：created_at 在 10 天前，updated_at 更新为当前时间
	if _, err := s.DB.Exec(`UPDATE ratings SET updated_at=? WHERE skill_id=?`, now.Format(time.RFC3339), sUpdatedRecent); err != nil {
		t.Fatal(err)
	}

	items7, from7, to7, err := s.ListRankings("rating", "7d", 50)
	if err != nil {
		t.Fatalf("ListRankings rating 7d: %v", err)
	}
	if from7 == nil || to7 == nil {
		t.Fatal("7d rating from/to must be non-nil")
	}
	ids7 := v3RankingIDs(items7)
	want7 := []int64{sTwoFive, sOneFive, sTieA, sTieB, sUpdatedRecent, sFrac}
	if !v3EqualIDs(ids7, want7) {
		t.Fatalf("7d rating order = %v, want %v", ids7, want7)
	}
	for i, it := range items7 {
		if it.Rank != i+1 || it.Votes < 1 || it.LatestAt == nil {
			t.Fatalf("rank item fields missing: idx=%d rank=%d votes=%d latest=%v", i, it.Rank, it.Votes, it.LatestAt)
		}
		if it.ID == sFrac && math.Abs(it.Value-5.0/3.0) > 1e-12 {
			t.Fatalf("ranking Value must be unrounded avg 5/3, got %v", it.Value)
		}
	}
	// 票数/均分相同时按 ID 升序（sTieA 创建早于 sTieB）
	if sTieA > sTieB {
		t.Fatal("fixture assumption sTieA<sTieB broken")
	}

	// 30d 与 all 纳入 10 天前那票
	items30, _, _, err := s.ListRankings("rating", "30d", 50)
	if err != nil || !v3ContainsID(v3RankingIDs(items30), sOldVote) {
		t.Fatalf("30d rating should include 10d-old vote: %v err=%v", v3RankingIDs(items30), err)
	}
	itemsAll, fAll, tAll, err := s.ListRankings("rating", "all", 50)
	if err != nil || fAll != nil || tAll != nil || !v3ContainsID(v3RankingIDs(itemsAll), sOldVote) {
		t.Fatalf("all rating window mismatch: from=%v to=%v err=%v", fAll, tAll, err)
	}
	if v3ContainsID(v3RankingIDs(itemsAll), sNoVote) || v3ContainsID(v3RankingIDs(itemsAll), sPriv) || v3ContainsID(v3RankingIDs(itemsAll), sDel) {
		t.Fatalf("no-vote/private/deleted skill entered all rating board: %v", v3RankingIDs(itemsAll))
	}

	// limit 截断与默认值兜底
	limited, _, _, err := s.ListRankings("rating", "all", 2)
	if err != nil || len(limited) != 2 {
		t.Fatalf("limit=2 returned %d items err=%v", len(limited), err)
	}
}

// ---------------------------------------------------------------- 推荐

func TestListRecommendationsStoreTierOrderExclusionsAndColdStart(t *testing.T) {
	s := openTestStore(t)
	owner := v3CreateUser(t, s, "rec-owner")
	reader := v3CreateUser(t, s, "rec-reader")
	botA := v3CreateUser(t, s, "rec-bota")
	botB := v3CreateUser(t, s, "rec-botb")

	favTimes := func(skillID int64, users ...*model.User) {
		for _, u := range users {
			if err := s.AddFavorite(u.ID, skillID); err != nil {
				t.Fatal(err)
			}
		}
	}
	setDL := func(skillID int64, n int) {
		if _, err := s.DB.Exec(`UPDATE skills SET download_count=? WHERE id=?`, n, skillID); err != nil {
			t.Fatal(err)
		}
	}

	base := v3CreateSkill(t, s, owner.ID, "rec-base", "dev", "public", []string{"alpha", "beta"})
	b1 := v3CreateSkill(t, s, owner.ID, "rec-b1", "dev", "public", []string{"alpha", "beta"}) // tag=2
	b2 := v3CreateSkill(t, s, owner.ID, "rec-b2", "dev", "public", []string{"alpha"})         // tag=1 fav5 dl10
	b4 := v3CreateSkill(t, s, owner.ID, "rec-b4", "dev", "public", []string{"alpha"})         // 与 b2 全同 → ID 破同分
	b5 := v3CreateSkill(t, s, owner.ID, "rec-b5", "dev", "public", []string{"alpha"})         // tag=1 fav5 dl5
	b3 := v3CreateSkill(t, s, owner.ID, "rec-b3", "dev", "public", []string{"alpha"})         // tag=1 fav3 dl500
	c1 := v3CreateSkill(t, s, owner.ID, "rec-c1", "ops", "public", []string{"alpha", "beta"}) // 异类但 tag=2 高热度

	extra1 := v3CreateUser(t, s, "rec-extra1")
	extra2 := v3CreateUser(t, s, "rec-extra2")
	favTimes(b2, botA, botB, extra1, extra2, reader) // reader 收藏 b2 → 对 reader 应排除
	// 为 b4 补 5 个收藏（用专门账号避免与 reader 混淆）
	makers := []*model.User{v3CreateUser(t, s, "m1"), v3CreateUser(t, s, "m2"), v3CreateUser(t, s, "m3"), v3CreateUser(t, s, "m4"), v3CreateUser(t, s, "m5")}
	favTimes(b4, makers...)
	favTimes(b5, makers...)
	setDL(b2, 10)
	setDL(b4, 10)
	setDL(b5, 5)
	favTimes(b3, botA, botB, extra1) // fav 3
	setDL(b3, 500)
	favTimes(c1, makers...) // 不同类但 5 收藏（再加码使 fav 更高也无妨）
	setDL(c1, 999)

	anonItems, total, err := s.ListRecommendations(base, 0, 1, 50)
	if err != nil {
		t.Fatalf("ListRecommendations base: %v", err)
	}
	// b1(tag2) > b2,b4(tag1,fav5,dl10, ID升序) > b5(tag1,fav5,dl5) > b3(tag1,fav3) > 异类 c1
	wantAnon := []int64{b1, b2, b4, b5, b3, c1}
	if !v3EqualIDs(v3SkillIDs(anonItems), wantAnon) {
		t.Fatalf("base recommendation order = %v, want %v", v3SkillIDs(anonItems), wantAnon)
	}
	if total != 6 {
		t.Fatalf("total should count all eligible non-base candidates = 6, got %d", total)
	}

	// 登录用户视角：排除 base 与 reader 已收藏的 b2，其余顺序保持相对一致
	rItems, rTotal, err := s.ListRecommendations(base, reader.ID, 1, 50)
	if err != nil {
		t.Fatalf("ListRecommendations reader: %v", err)
	}
	wantReader := []int64{b1, b4, b5, b3, c1}
	if !v3EqualIDs(v3SkillIDs(rItems), wantReader) || rTotal != 5 {
		t.Fatalf("reader recommendations = %v total=%d, want %v total=5", v3SkillIDs(rItems), rTotal, wantReader)
	}
	// 他人（botA）的收藏不排除 reader 可见技能：b4 被 makers 收藏但仍在 reader 列表中
	if !v3ContainsID(v3SkillIDs(rItems), b4) {
		t.Fatal("favorites by other users wrongly excluded candidate for reader")
	}

	// 分页信封 total 与 items 独立
	page1, t1, _ := s.ListRecommendations(base, reader.ID, 1, 2)
	page2, t2, _ := s.ListRecommendations(base, reader.ID, 2, 2)
	if t1 != 5 || t2 != 5 || len(page1) != 2 || len(page2) != 2 || page1[0].ID == page2[0].ID {
		t.Fatalf("recommendation pagination broken: p1=%v p2=%v", v3SkillIDs(page1), v3SkillIDs(page2))
	}
	if page1[0].Tags == nil {
		t.Fatal("recommendation items should carry tags slice")
	}

	// 私有与软删候选不出现；私有/不存在基准由 API 层降级，store 层排除当前 ID
	privCand := v3CreateSkill(t, s, owner.ID, "rec-priv-cand", "dev", "private", []string{"alpha"})
	delCand := v3CreateSkill(t, s, owner.ID, "rec-del-cand", "dev", "public", []string{"alpha"})
	_ = s.SoftDeleteSkill(delCand)
	allRec, _, _ := s.ListRecommendations(base, 0, 1, 50)
	idsAllRec := v3SkillIDs(allRec)
	if v3ContainsID(idsAllRec, privCand) || v3ContainsID(idsAllRec, delCand) || v3ContainsID(idsAllRec, base) {
		t.Fatalf("private/deleted/base leaked into recommendations: %v", idsAllRec)
	}

	// 冷启动：按收藏偏好（聚合收藏数）→ 下载量 → ID 升序，排除请求者已收藏。
	// 另起干净库避免上面推荐基准夹具的收藏数干扰冷启动相对序。
	sCold := openTestStore(t)
	cOwner := v3CreateUser(t, sCold, "cold-owner")
	cu1 := v3CreateUser(t, sCold, "cold-u1")
	cu2 := v3CreateUser(t, sCold, "cold-u2")
	cu3 := v3CreateUser(t, sCold, "cold-u3")
	cx := v3CreateSkill(t, sCold, cOwner.ID, "cold-x", "dev", "public", nil) // fav2(cu1,cu2) dl1
	cy := v3CreateSkill(t, sCold, cOwner.ID, "cold-y", "dev", "public", nil) // fav2(cu2,cu3) dl10
	cz := v3CreateSkill(t, sCold, cOwner.ID, "cold-z", "dev", "public", nil) // fav1(cu1) dl999
	_ = sCold.AddFavorite(cu1.ID, cx)
	_ = sCold.AddFavorite(cu2.ID, cx)
	_ = sCold.AddFavorite(cu2.ID, cy)
	_ = sCold.AddFavorite(cu3.ID, cy)
	_ = sCold.AddFavorite(cu1.ID, cz)
	_, _ = sCold.DB.Exec(`UPDATE skills SET download_count=1 WHERE id=?`, cx)
	_, _ = sCold.DB.Exec(`UPDATE skills SET download_count=10 WHERE id=?`, cy)
	_, _ = sCold.DB.Exec(`UPDATE skills SET download_count=999 WHERE id=?`, cz)

	coldAll, _, err := sCold.ListRecommendations(0, 0, 1, 10)
	if err != nil || !v3EqualIDs(v3SkillIDs(coldAll), []int64{cy, cx, cz}) {
		t.Fatalf("cold start order = %v, want [cy cx cz] err=%v", v3SkillIDs(coldAll), err)
	}
	// cu1 收藏了 cx 与 cz → 两者都排除，只剩 cu1 未收藏的 cy
	coldU1, totalU1, err := sCold.ListRecommendations(0, cu1.ID, 1, 10)
	if err != nil || totalU1 != 1 || !v3EqualIDs(v3SkillIDs(coldU1), []int64{cy}) {
		t.Fatalf("cold start for user must exclude their favorites: %v total=%d err=%v, want [cy] 1", v3SkillIDs(coldU1), totalU1, err)
	}
}

// ---------------------------------------------------------------- 并发

func TestInteractionStoreConcurrentVotesAndFavorites(t *testing.T) {
	s := openTestStore(t)
	owner := v3CreateUser(t, s, "cc-owner")
	sid := v3CreateSkill(t, s, owner.ID, "cc-skill", "dev", "public", nil)

	const nUsers = 16
	users := make([]*model.User, nUsers)
	for i := range users {
		users[i] = v3CreateUser(t, s, fmt.Sprintf("cc-u%d", i))
	}
	expectedSum := 0
	for i := range users {
		expectedSum += i%5 + 1
	}

	errs := make(chan error, nUsers*4)
	var wg sync.WaitGroup
	for i, u := range users {
		wg.Add(1)
		go func(idx int, user *model.User) {
			defer wg.Done()
			score := idx%5 + 1
			if err := s.SetRating(user.ID, sid, score); err != nil {
				errs <- fmt.Errorf("SetRating: %w", err)
			}
			// 同一用户并发改票与取消/收藏自身技能，验证联合主键下不产生重复行
			if err := s.SetRating(user.ID, sid, score); err != nil {
				errs <- fmt.Errorf("SetRating repeat: %w", err)
			}
			if err := s.AddFavorite(user.ID, sid); err != nil {
				errs <- fmt.Errorf("AddFavorite: %w", err)
			}
			if err := s.AddFavorite(user.ID, sid); err != nil {
				errs <- fmt.Errorf("AddFavorite repeat: %w", err)
			}
		}(i, u)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	avg, n, err := s.SkillRatingAggregate(sid)
	if err != nil || n != nUsers || avg == nil || math.Abs(*avg-float64(expectedSum)/nUsers) > 1e-12 {
		t.Fatalf("concurrent rating aggregate avg=%v n=%d err=%v, want avg=%v n=%d", avg, n, err, float64(expectedSum)/nUsers, nUsers)
	}
	if favN, err := s.CountFavorites(sid); err != nil || favN != nUsers {
		t.Fatalf("concurrent favorite count = %d err=%v, want %d", favN, err, nUsers)
	}
	for i, u := range users {
		if score, ok, err := s.GetRating(u.ID, sid); err != nil || !ok || score != i%5+1 {
			t.Fatalf("user %d rating = %d ok=%v err=%v, want %d", u.ID, score, ok, err, i%5+1)
		}
	}
}
