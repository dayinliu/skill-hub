package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type admUserRow struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

type admUserPage struct {
	Items []admUserRow `json:"items"`
	Total int64        `json:"total"`
	Page  int          `json:"page"`
	Size  int          `json:"size"`
}

type admSkillPage struct {
	Items []struct {
		ID         int64  `json:"id"`
		Owner      string `json:"owner"`
		Name       string `json:"name"`
		Visibility string `json:"visibility"`
	} `json:"items"`
	Total int64 `json:"total"`
	Page  int   `json:"page"`
	Size  int   `json:"size"`
}

func admGetUsersPage(t *testing.T, r http.Handler, query string, hdr map[string]string) admUserPage {
	t.Helper()
	w := do(r, http.MethodGet, "/api/v1/admin/users?"+query, nil, hdr)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /admin/users?%s = %d: %s", query, w.Code, w.Body.String())
	}
	var p admUserPage
	decode(t, w, &p)
	return p
}

func admGetSkillsPage(t *testing.T, r http.Handler, query string, hdr map[string]string) admSkillPage {
	t.Helper()
	w := do(r, http.MethodGet, "/api/v1/admin/skills?"+query, nil, hdr)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /admin/skills?%s = %d: %s", query, w.Code, w.Body.String())
	}
	var p admSkillPage
	decode(t, w, &p)
	return p
}

func TestAdminUsersPaginationFilterIndependenceAndLegacyCompat(t *testing.T) {
	srv, r := newTestServer(t)
	adminHdr, _ := register(t, r, "adm-root", "password-123")
	promoteToAdmin(t, srv, "adm-root")
	alphaNames := []string{}
	for i := 1; i <= 6; i++ {
		name := fmt.Sprintf("alpha-u%02d", i)
		register(t, r, name, "password-123")
		alphaNames = append(alphaNames, name)
	}
	for i := 1; i <= 3; i++ {
		register(t, r, fmt.Sprintf("beta-u%02d", i), "password-123")
	}

	// 旧契约兼容：无参数仍返回裸数组全量
	wLegacy := do(r, http.MethodGet, "/api/v1/admin/users", nil, adminHdr)
	if wLegacy.Code != http.StatusOK {
		t.Fatalf("legacy /admin/users = %d", wLegacy.Code)
	}
	var legacyRows []map[string]any
	decode(t, wLegacy, &legacyRows)
	if len(legacyRows) != 10 {
		t.Fatalf("legacy /admin/users rows = %d, want 10", len(legacyRows))
	}

	// 分页与 total 独立：翻页不改变 total，页间无交集
	p1 := admGetUsersPage(t, r, "page=1&size=4", adminHdr)
	p2 := admGetUsersPage(t, r, "page=2&size=4", adminHdr)
	p3 := admGetUsersPage(t, r, "page=3&size=4", adminHdr)
	if p1.Total != 10 || p2.Total != 10 || p3.Total != 10 || len(p1.Items) != 4 || len(p2.Items) != 4 || len(p3.Items) != 2 {
		t.Fatalf("unfiltered users pagination mismatch: p1=%+v p2=%+v p3=%+v", p1, p2, p3)
	}
	if p1.Page != 1 || p2.Page != 2 || p3.Page != 3 || p1.Size != 4 {
		t.Fatalf("users pagination page/size echo mismatch")
	}
	seen := map[int64]bool{}
	for _, pg := range []admUserPage{p1, p2, p3} {
		for _, u := range pg.Items {
			if seen[u.ID] {
				t.Fatalf("duplicate user ID %d across pages", u.ID)
			}
			seen[u.ID] = true
		}
	}
	// size 改变不改变 total
	if pSize3 := admGetUsersPage(t, r, "page=1&size=3", adminHdr); pSize3.Total != 10 || len(pSize3.Items) != 3 {
		t.Fatalf("changing size altered total: %+v", pSize3)
	}

	// 筛选 + 分页相互独立：每一页 total 都等于筛选总数 6，过滤条件在所有页生效
	seenF := map[int64]bool{}
	gotNames := map[string]bool{}
	for _, page := range []int{1, 2} {
		pg := admGetUsersPage(t, r, fmt.Sprintf("q=alpha-u&page=%d&size=4", page), adminHdr)
		if pg.Total != 6 || pg.Page != page || pg.Size != 4 || len(pg.Items) != map[int]int{1: 4, 2: 2}[page] {
			t.Fatalf("filtered users page %d mismatch: %+v", page, pg)
		}
		for _, u := range pg.Items {
			if !strings.Contains(u.Username, "alpha-u") {
				t.Fatalf("filtered users leaked non-matching username %q", u.Username)
			}
			if seenF[u.ID] {
				t.Fatalf("user %s duplicated across filtered pages", u.Username)
			}
			seenF[u.ID] = true
			gotNames[u.Username] = true
		}
	}
	for _, wantName := range alphaNames {
		if !gotNames[wantName] {
			t.Fatalf("filtered pages missed %s: got %v", wantName, gotNames)
		}
	}
	// 换 size 后筛选 total 仍为 6
	if pg := admGetUsersPage(t, r, "q=alpha-u&page=1&size=5", adminHdr); pg.Total != 6 || len(pg.Items) != 5 {
		t.Fatalf("filtered size=5 mismatch: %+v", pg)
	}
	// 无匹配筛选返回 total=0、items 空
	if pg := admGetUsersPage(t, r, "q=no-such-user-xyz&page=1&size=5", adminHdr); pg.Total != 0 || len(pg.Items) != 0 {
		t.Fatalf("no-match users filter mismatch: %+v", pg)
	}

	// 权限：非管理员会话/PAT 403，匿名 401
	plainHdr, _ := login(t, r, "alpha-u01", "password-123")
	plainTok := createTokenViaAPI(t, r, plainHdr, "plain-admin-test")
	for _, hdr := range []map[string]string{plainHdr, bearer(plainTok)} {
		for _, path := range []string{"/api/v1/admin/users?page=1&size=2", "/api/v1/admin/skills?page=1&size=2", "/api/v1/admin/stats"} {
			if w := do(r, http.MethodGet, path, nil, hdr); w.Code != http.StatusForbidden {
				t.Fatalf("non-admin GET %s = %d, want 403", path, w.Code)
			}
		}
	}
	for _, path := range []string{"/api/v1/admin/users?page=1&size=2", "/api/v1/admin/skills?page=1&size=2", "/api/v1/admin/stats"} {
		if w := do(r, http.MethodGet, path, nil, nil); w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous GET %s = %d, want 401", path, w.Code)
		}
	}
}

func TestAdminSkillsPaginationVisibilityFilterIndependenceAndStats(t *testing.T) {
	srv, r := newTestServer(t)
	adminHdr, _ := register(t, r, "adm-skill-root", "password-123")
	promoteToAdmin(t, srv, "adm-skill-root")
	auth1, _ := register(t, r, "adm-author1", "password-123")
	auth2, _ := register(t, r, "adm-author2", "password-123")

	// author1: 3 个公开 alpha + 2 个私有 alpha；author2: 2 个公开 beta
	for i := 1; i <= 3; i++ {
		itPub(t, r, auth1, fmt.Sprintf("alpha-tool-p%d", i), "public", "dev", "")
	}
	privIDs := []int64{
		itPub(t, r, auth1, "alpha-tool-x1", "private", "dev", ""),
		itPub(t, r, auth1, "alpha-tool-x2", "private", "dev", ""),
	}
	itPub(t, r, auth2, "beta-tool-p1", "public", "ops", "")
	itPub(t, r, auth2, "beta-tool-p2", "public", "ops", "")

	// 概览统计
	wStats := do(r, http.MethodGet, "/api/v1/admin/stats", nil, adminHdr)
	if wStats.Code != http.StatusOK {
		t.Fatalf("/admin/stats = %d", wStats.Code)
	}
	var st struct {
		Users         int64 `json:"users"`
		Admins        int64 `json:"admins"`
		Skills        int64 `json:"skills"`
		PublicSkills  int64 `json:"public_skills"`
		PrivateSkills int64 `json:"private_skills"`
		Versions      int64 `json:"versions"`
	}
	decode(t, wStats, &st)
	if st.Users != 3 || st.Admins != 1 || st.Skills != 7 || st.PublicSkills != 5 || st.PrivateSkills != 2 || st.Versions != 7 {
		t.Fatalf("admin stats mismatch: %+v", st)
	}

	// 旧契约：{items,total} 全量（含私有）
	wLegacy := do(r, http.MethodGet, "/api/v1/admin/skills", nil, adminHdr)
	var legacy struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	decode(t, wLegacy, &legacy)
	if legacy.Total != 7 || len(legacy.Items) != 7 {
		t.Fatalf("legacy admin skills = total %d len %d, want 7/7", legacy.Total, len(legacy.Items))
	}

	// 分页独立
	s1 := admGetSkillsPage(t, r, "page=1&size=3", adminHdr)
	s2 := admGetSkillsPage(t, r, "page=2&size=3", adminHdr)
	if s1.Total != 7 || s2.Total != 7 || len(s1.Items) != 3 || len(s2.Items) != 3 || s1.Page != 1 || s2.Page != 2 {
		t.Fatalf("admin skills pagination mismatch: s1=%+v s2=%+v", s1, s2)
	}
	for _, a := range s1.Items {
		for _, b := range s2.Items {
			if a.ID == b.ID {
				t.Fatalf("admin skills pages overlap at id=%d", a.ID)
			}
		}
	}

	// visibility 筛选与分页独立
	vp1 := admGetSkillsPage(t, r, "visibility=private&page=1&size=1", adminHdr)
	vp2 := admGetSkillsPage(t, r, "visibility=private&page=2&size=1", adminHdr)
	if vp1.Total != 2 || vp2.Total != 2 || len(vp1.Items) != 1 || len(vp2.Items) != 1 {
		t.Fatalf("private pagination mismatch: vp1=%+v vp2=%+v", vp1, vp2)
	}
	if vp1.Items[0].Visibility != "private" || vp2.Items[0].Visibility != "private" || vp1.Items[0].ID == vp2.Items[0].ID {
		t.Fatalf("private page items wrong: %+v %+v", vp1.Items, vp2.Items)
	}
	vAll := admGetSkillsPage(t, r, "visibility=private&page=1&size=10", adminHdr)
	if vAll.Total != 2 || len(vAll.Items) != 2 {
		t.Fatalf("private size=10 total should still be 2: %+v", vAll)
	}
	gotPrivSet := map[int64]bool{}
	for _, it := range vAll.Items {
		gotPrivSet[it.ID] = true
	}
	if !gotPrivSet[privIDs[0]] || !gotPrivSet[privIDs[1]] {
		t.Fatalf("private filter items = %+v, want IDs %v", vAll.Items, privIDs)
	}

	// q + visibility 组合筛选跨页并集精确，total 不随页码改变
	gotPubAlpha := map[int64]bool{}
	for _, pg := range []admSkillPage{
		admGetSkillsPage(t, r, "q=alpha-tool&visibility=public&page=1&size=2", adminHdr),
		admGetSkillsPage(t, r, "q=alpha-tool&visibility=public&page=2&size=2", adminHdr),
	} {
		if pg.Total != 3 {
			// q=alpha-tool 匹配 alpha-tool-p1..p3（公开 3 个）
			t.Fatalf("combined q+visibility total = %d, want 3 (pg=%+v)", pg.Total, pg)
		}
		for _, it := range pg.Items {
			if it.Visibility != "public" || !strings.HasPrefix(it.Name, "alpha-tool-") {
				t.Fatalf("combined filter leaked item %+v", it)
			}
			if gotPubAlpha[it.ID] {
				t.Fatalf("combined filter page overlap id=%d", it.ID)
			}
			gotPubAlpha[it.ID] = true
		}
	}
	if len(gotPubAlpha) != 3 {
		t.Fatalf("combined filter collected %d distinct items, want 3", len(gotPubAlpha))
	}

	// 评论保留：q 同时匹配名称/展示名/作者名
	if byOwner := admGetSkillsPage(t, r, "q=adm-author2&page=1&size=20", adminHdr); byOwner.Total != 2 {
		t.Fatalf("q matching owner username total = %d, want 2", byOwner.Total)
	}
	// 非法 visibility 参数按不过滤处理，total 保持全量 7
	if badV := admGetSkillsPage(t, r, "visibility=bogus&page=1&size=20", adminHdr); badV.Total != 7 || len(badV.Items) != 7 {
		t.Fatalf("invalid visibility filter should behave as unfiltered: %+v", badV)
	}
}

func TestAdminDangerousOperationsTargetConfirmAndVisibilityFlip(t *testing.T) {
	srv, r := newTestServer(t)
	adminHdr, _ := register(t, r, "adm-danger-root", "password-123")
	promoteToAdmin(t, srv, "adm-danger-root")
	ownerHdr, _ := register(t, r, "adm-target-owner", "password-123")
	bystanderHdr, _ := register(t, r, "adm-bystander", "password-123")

	itPub(t, r, ownerHdr, "dangerone", "public", "dev", "dangertag")
	itPub(t, r, ownerHdr, "keeppub", "public", "dev", "keeptag")
	_ = do(r, http.MethodPut, "/api/v1/skills/adm-target-owner/dangerone/favorite", nil, bystanderHdr)
	_ = do(r, http.MethodPut, "/api/v1/skills/adm-target-owner/keeppub/favorite", nil, bystanderHdr)
	_ = doJSON(r, http.MethodPut, "/api/v1/skills/adm-target-owner/dangerone/rating", map[string]int{"score": 5}, bystanderHdr)

	idOf := func(name string) int64 {
		w := do(r, http.MethodGet, "/api/v1/skills/adm-target-owner/"+name, nil, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("detail %s = %d", name, w.Code)
		}
		var m map[string]any
		decode(t, w, &m)
		return int64(m["id"].(float64))
	}
	dangerID := idOf("dangerone")
	keepID := idOf("keeppub")

	var targetID, adminID int64
	_ = srv.Store.DB.QueryRow(`SELECT id FROM users WHERE username='adm-target-owner'`).Scan(&targetID)
	_ = srv.Store.DB.QueryRow(`SELECT id FROM users WHERE username='adm-danger-root'`).Scan(&adminID)

	// 危险操作目标保护：错误 confirm 拒绝、自删/自禁用拒绝，目标不被误伤
	if w := doJSON(r, http.MethodDelete, fmt.Sprintf("/api/v1/admin/users/%d", targetID),
		map[string]string{"confirm": "wrong-confirm-name"}, adminHdr); w.Code != http.StatusBadRequest {
		t.Fatalf("delete user with wrong confirm = %d, want 400", w.Code)
	}
	if w := do(r, http.MethodGet, "/api/v1/auth/me", nil, ownerHdr); w.Code != http.StatusOK {
		t.Fatalf("target user harmed by wrong-confirm delete: me=%d", w.Code)
	}
	if w := doJSON(r, http.MethodDelete, fmt.Sprintf("/api/v1/admin/users/%d", adminID),
		map[string]string{"confirm": "adm-danger-root"}, adminHdr); w.Code != http.StatusBadRequest {
		t.Fatalf("admin self-delete = %d, want 400", w.Code)
	}
	if w := doJSON(r, http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/status", adminID),
		map[string]bool{"disabled": true}, adminHdr); w.Code != http.StatusBadRequest {
		t.Fatalf("admin self-disable = %d, want 400", w.Code)
	}

	// 管理员强制软删目标技能：只影响该目标，公共详情/收藏/标签字典同步移除，保留项不受影响
	wDelSk := doJSON(r, http.MethodDelete, fmt.Sprintf("/api/v1/admin/skills/%d", dangerID), nil, adminHdr)
	if wDelSk.Code != http.StatusOK {
		t.Fatalf("admin delete skill = %d: %s", wDelSk.Code, wDelSk.Body.String())
	}
	if w := do(r, http.MethodGet, "/api/v1/skills/adm-target-owner/dangerone", nil, nil); w.Code != http.StatusNotFound {
		t.Fatalf("admin soft-deleted skill still public = %d, want 404", w.Code)
	}
	if w := do(r, http.MethodGet, "/api/v1/skills/adm-target-owner/keeppub", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("non-target skill wrongly affected by admin delete = %d", w.Code)
	}
	favEnv := itGetFavorites(t, r, "/api/v1/my/favorites", bystanderHdr)
	if favEnv.Total != 1 || !itContains(itIDs(favEnv.Items), keepID) || itContains(itIDs(favEnv.Items), dangerID) {
		t.Fatalf("bystander favorites after target admin delete = total %d ids %v", favEnv.Total, itIDs(favEnv.Items))
	}
	if itPublicTagSet(t, r)["dangertag"] || !itPublicTagSet(t, r)["keeptag"] {
		t.Fatalf("tag dictionary after target admin delete mismatch")
	}

	// 管理员修改目标可见性：立即退出公共展示，作者仍可读写
	if w := doJSON(r, http.MethodPost, fmt.Sprintf("/api/v1/admin/skills/%d/visibility", keepID),
		map[string]string{"visibility": "private"}, adminHdr); w.Code != http.StatusOK {
		t.Fatalf("admin set visibility private = %d: %s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodGet, "/api/v1/skills/adm-target-owner/keeppub", nil, nil); w.Code != http.StatusNotFound {
		t.Fatalf("admin-privatized skill still anonymously readable = %d", w.Code)
	}
	wAuthorKeep := do(r, http.MethodGet, "/api/v1/skills/adm-target-owner/keeppub", nil, ownerHdr)
	if wAuthorKeep.Code != http.StatusOK {
		t.Fatalf("author lost access to admin-privatized own skill = %d", wAuthorKeep.Code)
	}
	var keepDet struct {
		Tags []string `json:"tags"`
	}
	decode(t, wAuthorKeep, &keepDet)
	if !hasString(keepDet.Tags, "keeptag") {
		t.Fatalf("admin visibility flip wiped skill tags: %v", keepDet.Tags)
	}

	// 正确回填目标用户名：硬删目标用户并级联清理其技能上的收藏/评分，旁观者账号不受影响
	if w := doJSON(r, http.MethodDelete, fmt.Sprintf("/api/v1/admin/users/%d", targetID),
		map[string]string{"confirm": "adm-target-owner"}, adminHdr); w.Code != http.StatusOK {
		t.Fatalf("admin delete user with valid confirm = %d: %s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodGet, "/api/v1/auth/me", nil, ownerHdr); w.Code != http.StatusUnauthorized {
		t.Fatalf("deleted user session still valid = %d, want 401", w.Code)
	}
	if w := do(r, http.MethodGet, "/api/v1/auth/me", nil, bystanderHdr); w.Code != http.StatusOK {
		t.Fatalf("bystander harmed by deleting target user: me=%d", w.Code)
	}
	var leftoverFav, leftoverRate int
	if err := srv.Store.DB.QueryRow(`SELECT COUNT(*) FROM favorites WHERE skill_id IN (?,?)`, dangerID, keepID).Scan(&leftoverFav); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.DB.QueryRow(`SELECT COUNT(*) FROM ratings WHERE skill_id IN (?,?)`, dangerID, keepID).Scan(&leftoverRate); err != nil {
		t.Fatal(err)
	}
	if leftoverFav != 0 || leftoverRate != 0 {
		t.Fatalf("hard-deleted user's skills left orphan favorites/ratings: fav=%d rate=%d", leftoverFav, leftoverRate)
	}
}
