package store

import (
	"testing"

	"skillhub/internal/auth"
)

func TestRegListRecommendationsUncategorizedNotBelowOtherCategory(t *testing.T) {
	s := openTestStore(t)
	owner := v3CreateUser(t, s, "m3-owner")
	favUser := v3CreateUser(t, s, "m3-fav")

	base := v3CreateSkill(t, s, owner.ID, "m3-base", "dev", "public", []string{"alpha", "beta"})

	// 未分类（category_id IS NULL）候选：与基准标签重合 1、低热度
	uncatTag1 := v3CreateSkill(t, s, owner.ID, "m3-uncat-tag1", "", "public", []string{"alpha"})
	// 异类候选：标签重合 0、极高热度（收藏数与下载量均远高于未分类候选）
	otherTag0Hot := v3CreateSkill(t, s, owner.ID, "m3-other-tag0-hot", "ops", "public", []string{"gamma"})
	if err := s.AddFavorite(favUser.ID, otherTag0Hot); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE skills SET download_count=999 WHERE id=?`, otherTag0Hot); err != nil {
		t.Fatal(err)
	}
	// 同档（tag 重合=0、收藏=0、下载=0）下：未分类与其他类别同权，按 ID 升序破同分
	otherPlainLowID := v3CreateSkill(t, s, owner.ID, "m3-other-plain-first", "ops", "public", []string{"gamma"})
	uncatPlainHighID := v3CreateSkill(t, s, owner.ID, "m3-uncat-plain-second", "", "public", []string{"gamma"})
	// 同属基准类候选排最前
	sameCat := v3CreateSkill(t, s, owner.ID, "m3-same-cat", "dev", "public", []string{"beta"})

	items, total, err := s.ListRecommendations(base, 0, 1, 50)
	if err != nil {
		t.Fatalf("ListRecommendations: %v", err)
	}
	if total != 5 {
		t.Fatalf("total = %d, want 5", total)
	}
	ids := v3SkillIDs(items)

	// 显式核验基准技能 category_id 非空、候选未分类候选 category_id IS NULL
	var nullCount int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM skills WHERE id IN (?,?) AND category_id IS NULL`, uncatTag1, uncatPlainHighID).Scan(&nullCount); err != nil || nullCount != 2 {
		t.Fatalf("fixture must have category_id NULL candidates (got %d, err=%v)", nullCount, err)
	}

	// 期望阶梯：
	// 1) sameCat（同类，优先）
	// 2) uncatTag1（未分类归一为非同类 0，但 tag 重合 1 高于异类 tag 重合 0 —— 旧 SQL 中 NULL 会排到 otherTag0Hot 之后）
	// 3) otherTag0Hot（tag 重合 0 档内，fav1 高于 fav0 的 4、5）
	// 4) otherPlainLowID（tag0/fav0/dl0，ID=4 小于 5）
	// 5) uncatPlainHighID（tag0/fav0/dl0，ID=5）
	want := []int64{sameCat, uncatTag1, otherTag0Hot, otherPlainLowID, uncatPlainHighID}
	if !v3EqualIDs(ids, want) {
		t.Fatalf("recommendation order with NULL-category candidates = %v, want %v", ids, want)
	}

	// 额外校验：若未分类候选 ID 更小，则同档下它排在异类候选之前（证明二者同为 0 而非 NULL < 0）
	s2 := openTestStore(t)
	o2 := v3CreateUser(t, s2, "m3b-owner")
	b2 := v3CreateSkill(t, s2, o2.ID, "m3b-base", "dev", "public", nil)
	uLow := v3CreateSkill(t, s2, o2.ID, "m3b-uncat-lowid", "", "public", nil)
	oHigh := v3CreateSkill(t, s2, o2.ID, "m3b-other-highid", "ops", "public", nil)
	items2, _, err := s2.ListRecommendations(b2, 0, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	if !v3EqualIDs(v3SkillIDs(items2), []int64{uLow, oHigh}) {
		t.Fatalf("same-tier NULL category should tie-break by ID ASC (%d before %d), got %v", uLow, oHigh, v3SkillIDs(items2))
	}
}

func TestRegStoreUpdateMetaRefreshFTSAndPasswordKeepsDisabled(t *testing.T) {
	s := openTestStore(t)
	owner := v3CreateUser(t, s, "m7-store-owner")
	skID, err := s.CreateSkill(owner.ID, "m7store", "OldDisplayM7", "olddescriptionm7 body", "dev", "public")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSkillTags(skID, []string{"oldtagm7"}); err != nil {
		t.Fatal(err)
	}
	// 造一行 FTS（模拟 CreateVersion 建立索引）
	if _, err := s.DB.Exec(`INSERT INTO skills_fts(rowid, name, display_name, description, tags, readme) VALUES (?,?,?,?,?,?)`,
		skID, "m7store", "OldDisplayM7", "olddescriptionm7 body", "oldtagm7", "readmekeepword"); err != nil {
		t.Fatal(err)
	}

	if err := s.UpdateSkillMeta(skID, "NewDisplayM7Unique", "newdescm7unique detail", "ops", "private"); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshSkillFTS(skID); err != nil {
		t.Fatalf("RefreshSkillFTS: %v", err)
	}
	// 直接查 FTS 表确认索引内容已替换且保留 readme
	var dn, desc, tagsCSV, readme string
	if err := s.DB.QueryRow(`SELECT display_name, description, tags, readme FROM skills_fts WHERE rowid=?`, skID).
		Scan(&dn, &desc, &tagsCSV, &readme); err != nil {
		t.Fatalf("read refreshed skills_fts: %v", err)
	}
	if dn != "NewDisplayM7Unique" || desc != "newdescm7unique detail" || readme != "readmekeepword" {
		t.Fatalf("skills_fts row after RefreshSkillFTS = (%q,%q,%q,%q)", dn, desc, tagsCSV, readme)
	}
	var oldRows int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM skills_fts WHERE skills_fts MATCH '"OldDisplayM7"'`).Scan(&oldRows); err != nil || oldRows != 0 {
		t.Fatalf("old display name still in FTS: rows=%d err=%v", oldRows, err)
	}

	// UpdatePasswordHash 只改密码哈希并清会话，绝不复位 disabled
	u2 := v3CreateUser(t, s, "m7-pw-user")
	h1, err := auth.HashPassword("old-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePasswordHash(u2.ID, h1); err != nil {
		t.Fatal(err)
	}
	if err := s.AdminSetUserDisabled(u2.ID, true); err != nil {
		t.Fatal(err)
	}
	h2, _ := auth.HashPassword("new-password-456")
	if err := s.UpdatePasswordHash(u2.ID, h2); err != nil {
		t.Fatalf("UpdatePasswordHash on disabled user: %v", err)
	}
	got, err := s.GetUserByID(u2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Disabled {
		t.Fatal("UpdatePasswordHash must not re-enable disabled account")
	}
	ok, _ := auth.VerifyPassword("new-password-456", got.PasswordHash)
	if !ok {
		t.Fatal("password hash was not updated on disabled account")
	}
}
