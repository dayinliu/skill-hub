package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// ---------------------------------------------------------------- 本文件辅助（独立命名避免与既有测试冲突）

type itInteraction struct {
	Favorited bool `json:"favorited"`
	Rating    *int `json:"rating"`
}

type itEnvelope struct {
	Items []map[string]any `json:"items"`
	Total int64            `json:"total"`
	Page  int              `json:"page"`
	Size  int              `json:"size"`
}

type itRankItem struct {
	ID            int64      `json:"id"`
	Owner         string     `json:"owner"`
	Name          string     `json:"name"`
	Rank          int        `json:"rank"`
	Value         float64    `json:"value"`
	Votes         int64      `json:"votes"`
	FavoriteCount int64      `json:"favorite_count"`
	RatingCount   int64      `json:"rating_count"`
	RatingAvg     *float64   `json:"rating_avg"`
	LatestAt      *time.Time `json:"latest_at"`
}

type itRankResp struct {
	Metric string       `json:"metric"`
	Period string       `json:"period"`
	From   *time.Time   `json:"from"`
	To     *time.Time   `json:"to"`
	Items  []itRankItem `json:"items"`
}

func itPub(t *testing.T, r http.Handler, hdr map[string]string, name, vis, cat, tags string) int64 {
	t.Helper()
	fields := map[string]string{"name": name, "version": "1.0.0", "visibility": vis}
	if cat != "" {
		fields["category"] = cat
	}
	if tags != "" {
		fields["tags"] = tags
	}
	w := publish(t, r, hdr, makeSkillZip(t), fields)
	if w.Code != http.StatusOK {
		t.Fatalf("publish %s (%s) = %d: %s", name, vis, w.Code, w.Body.String())
	}
	var resp struct {
		Skill map[string]any `json:"skill"`
	}
	decode(t, w, &resp)
	itCheckSkillAggregateFields(t, resp.Skill)
	id, ok := resp.Skill["id"].(float64)
	if !ok || id <= 0 {
		t.Fatalf("published skill response missing id: %v", resp.Skill)
	}
	return int64(id)
}

func itCheckSkillAggregateFields(t *testing.T, m map[string]any) {
	t.Helper()
	fc, ok := m["favorite_count"].(float64)
	if !ok || fc < 0 {
		t.Fatalf("favorite_count missing/invalid: %v in %v", m["favorite_count"], m["name"])
	}
	rc, ok := m["rating_count"].(float64)
	if !ok || rc < 0 {
		t.Fatalf("rating_count missing/invalid: %v in %v", m["rating_count"], m["name"])
	}
	rawAvg, hasKey := m["rating_avg"]
	if !hasKey {
		t.Fatalf("rating_avg key missing in %v", m["name"])
	}
	if rawAvg == nil {
		if rc != 0 {
			t.Fatalf("rating_count=%v but rating_avg null", rc)
		}
		return
	}
	avg, ok := rawAvg.(float64)
	if !ok || avg < 1 || avg > 5 {
		t.Fatalf("rating_avg invalid value %v", rawAvg)
	}
	if rc == 0 {
		t.Fatalf("zero votes must have null rating_avg, got %v", avg)
	}
}

func itIDs(items []map[string]any) []int64 {
	out := make([]int64, len(items))
	for i, m := range items {
		out[i] = int64(m["id"].(float64))
	}
	return out
}

func itContains(ids []int64, want int64) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func itCheckEnvelopeKeys(t *testing.T, body []byte) {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("envelope JSON invalid: %s err=%v", body, err)
	}
	for _, k := range []string{"items", "total", "page", "size"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("envelope missing key %q: %s", k, body)
		}
	}
}

func itGetFavorites(t *testing.T, r http.Handler, path string, hdr map[string]string) itEnvelope {
	t.Helper()
	w := do(r, http.MethodGet, path, nil, hdr)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", path, w.Code, w.Body.String())
	}
	itCheckEnvelopeKeys(t, w.Body.Bytes())
	var env itEnvelope
	decode(t, w, &env)
	for _, m := range env.Items {
		itCheckSkillAggregateFields(t, m)
	}
	return env
}

func itGetInteraction(t *testing.T, r http.Handler, owner, name string, hdr map[string]string) itInteraction {
	t.Helper()
	w := do(r, http.MethodGet, "/api/v1/skills/"+owner+"/"+name+"/interaction", nil, hdr)
	if w.Code != http.StatusOK {
		t.Fatalf("GET interaction = %d: %s", w.Code, w.Body.String())
	}
	var out itInteraction
	decode(t, w, &out)
	return out
}

func itDoFromIP(r http.Handler, method, path, ip string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = ip + ":45678"
	req.Header.Set("X-Forwarded-For", ip)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func itGetRankings(t *testing.T, r http.Handler, query string) itRankResp {
	t.Helper()
	w := do(r, http.MethodGet, "/api/v1/rankings?"+query, nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /rankings?%s = %d: %s", query, w.Code, w.Body.String())
	}
	var out itRankResp
	decode(t, w, &out)
	if out.Items == nil {
		t.Fatalf("rankings items must be non-null array: %s", w.Body.String())
	}
	return out
}

func itPublicTagSet(t *testing.T, r http.Handler) map[string]bool {
	t.Helper()
	w := do(r, http.MethodGet, "/api/v1/tags", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /tags = %d", w.Code)
	}
	var tags []struct {
		Name string `json:"name"`
	}
	decode(t, w, &tags)
	out := make(map[string]bool, len(tags))
	for _, tg := range tags {
		out[tg.Name] = true
	}
	return out
}

// ---------------------------------------------------------------- 收藏

func TestAPIFavoriteLifecycleSessionPATAndPublicCounts(t *testing.T) {
	_, r := newTestServer(t)
	ownerHdr, _ := register(t, r, "it-fav-owner", "password-123")
	u1Hdr, _ := register(t, r, "it-fav-u1", "password-123")
	u2Hdr, _ := register(t, r, "it-fav-u2", "password-123")
	_ = itPub(t, r, ownerHdr, "itfavskill", "public", "dev", "go")

	base := "/api/v1/skills/it-fav-owner/itfavskill"
	// 匿名与无效凭据写收藏均拒绝 401
	for _, hdr := range []map[string]string{nil, bearer("it-invalid-token")} {
		if w := do(r, http.MethodPut, base+"/favorite", nil, hdr); w.Code != http.StatusUnauthorized {
			t.Fatalf("unauth favorite PUT = %d, want 401", w.Code)
		}
		if w := do(r, http.MethodDelete, base+"/favorite", nil, hdr); w.Code != http.StatusUnauthorized {
			t.Fatalf("unauth favorite DELETE = %d, want 401", w.Code)
		}
	}
	// 匿名读个人互动状态：契约允许匿名放行并返回默认 false/null
	anonSt := itGetInteraction(t, r, "it-fav-owner", "itfavskill", nil)
	if anonSt.Favorited || anonSt.Rating != nil {
		t.Fatalf("anonymous interaction = %+v, want false/nil", anonSt)
	}

	// 会话收藏：幂等计数与响应字段
	for i := 0; i < 2; i++ {
		w := do(r, http.MethodPut, base+"/favorite", nil, u1Hdr)
		if w.Code != http.StatusOK {
			t.Fatalf("favorite PUT #%d = %d: %s", i, w.Code, w.Body.String())
		}
		var resp struct {
			OK            bool  `json:"ok"`
			Favorited     bool  `json:"favorited"`
			FavoriteCount int64 `json:"favorite_count"`
		}
		decode(t, w, &resp)
		if !resp.OK || !resp.Favorited || resp.FavoriteCount != 1 {
			t.Fatalf("favorite PUT #%d resp = %+v, want ok true favorited true count 1", i, resp)
		}
	}
	if st := itGetInteraction(t, r, "it-fav-owner", "itfavskill", u1Hdr); !st.Favorited || st.Rating != nil {
		t.Fatalf("u1 interaction after favorite = %+v", st)
	}

	// PAT 收藏第二个用户 → 计数 2；u2 自己的互动状态独立
	u1Tok := createTokenViaAPI(t, r, u1Hdr, "fav-pat")
	u2Tok := createTokenViaAPI(t, r, u2Hdr, "fav-pat")
	if w := do(r, http.MethodPut, base+"/favorite", nil, bearer(u2Tok)); w.Code != http.StatusOK {
		t.Fatalf("PAT favorite PUT = %d: %s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodPut, base+"/favorite", nil, bearer(u1Tok)); w.Code != http.StatusOK {
		t.Fatalf("u1 PAT favorite PUT idempotent = %d: %s", w.Code, w.Body.String())
	}
	if st := itGetInteraction(t, r, "it-fav-owner", "itfavskill", bearer(u2Tok)); !st.Favorited {
		t.Fatalf("PAT interaction favorited = %+v, want true", st)
	}
	if st := itGetInteraction(t, r, "it-fav-owner", "itfavskill", u2Hdr); !st.Favorited {
		t.Fatal("session and PAT of same user must share favorite state")
	}

	// 公共列表与详情反映 favorite_count=2
	wd := do(r, http.MethodGet, base, nil, nil)
	var det map[string]any
	decode(t, wd, &det)
	itCheckSkillAggregateFields(t, det)
	if det["favorite_count"].(float64) != 2 {
		t.Fatalf("detail favorite_count = %v, want 2", det["favorite_count"])
	}
	wl := do(r, http.MethodGet, "/api/v1/skills?q=itfavskill", nil, nil)
	var env itEnvelope
	decode(t, wl, &env)
	if len(env.Items) != 1 {
		t.Fatalf("list q=itfavskill items = %d", len(env.Items))
	}
	itCheckSkillAggregateFields(t, env.Items[0])
	if env.Items[0]["favorite_count"].(float64) != 2 {
		t.Fatalf("list favorite_count = %v, want 2", env.Items[0]["favorite_count"])
	}

	// 取消收藏幂等
	for i := 0; i < 2; i++ {
		w := do(r, http.MethodDelete, base+"/favorite", nil, u1Hdr)
		if w.Code != http.StatusOK {
			t.Fatalf("favorite DELETE #%d = %d", i, w.Code)
		}
		var resp struct {
			Favorited     bool  `json:"favorited"`
			FavoriteCount int64 `json:"favorite_count"`
		}
		decode(t, w, &resp)
		if resp.Favorited || resp.FavoriteCount != 1 {
			t.Fatalf("DELETE #%d resp = %+v, want favorited=false count=1", i, resp)
		}
	}
	if st := itGetInteraction(t, r, "it-fav-owner", "itfavskill", u1Hdr); st.Favorited {
		t.Fatal("u1 interaction still favorited after DELETE")
	}
	if st := itGetInteraction(t, r, "it-fav-owner", "itfavskill", u2Hdr); !st.Favorited {
		t.Fatal("u1 DELETE wrongly removed u2's favorite")
	}
}

// AC2 只禁止自评，不禁止收藏自己的公开技能；互动端点一律只接受公开未删除技能。
func TestAPIInteractionVisibilityRulesAndSelfFavoriteAllowed(t *testing.T) {
	_, r := newTestServer(t)
	ownerHdr, _ := register(t, r, "it-vis-owner", "password-123")
	otherHdr, _ := register(t, r, "it-vis-other", "password-123")

	pubID := itPub(t, r, ownerHdr, "vispubskill", "public", "dev", "")
	privID := itPub(t, r, ownerHdr, "visprivskill", "private", "dev", "")
	_ = pubID
	_ = privID

	// 作者收藏自己的公开技能：200（AC2 仅禁止自评）
	pubBase := "/api/v1/skills/it-vis-owner/vispubskill"
	if w := do(r, http.MethodPut, pubBase+"/favorite", nil, ownerHdr); w.Code != http.StatusOK {
		t.Fatalf("self favorite on public skill = %d, want 200: %s", w.Code, w.Body.String())
	}

	// 私有技能对所有人（含作者本人）都不可互动；对非公开不区分 404 原因
	privBase := "/api/v1/skills/it-vis-owner/visprivskill"
	for _, hdr := range []map[string]string{ownerHdr, otherHdr, bearer(createTokenViaAPI(t, r, ownerHdr, "p"))} {
		if w := do(r, http.MethodPut, privBase+"/favorite", nil, hdr); w.Code != http.StatusNotFound {
			t.Fatalf("private favorite PUT = %d, want 404", w.Code)
		}
		if w := do(r, http.MethodDelete, privBase+"/favorite", nil, hdr); w.Code != http.StatusNotFound {
			t.Fatalf("private favorite DELETE = %d, want 404", w.Code)
		}
		if w := doJSON(r, http.MethodPut, privBase+"/rating", map[string]int{"score": 5}, hdr); w.Code != http.StatusNotFound {
			t.Fatalf("private rating PUT by non-owner/owner = %d, want 404: %s", w.Code, w.Body.String())
		}
		if w := do(r, http.MethodGet, privBase+"/interaction", nil, hdr); w.Code != http.StatusNotFound {
			t.Fatalf("private interaction GET = %d, want 404", w.Code)
		}
	}
	// 不存在技能同样 404
	naBase := "/api/v1/skills/it-vis-owner/no-such-skill"
	if w := do(r, http.MethodPut, naBase+"/favorite", nil, otherHdr); w.Code != http.StatusNotFound {
		t.Fatalf("missing skill favorite PUT = %d, want 404", w.Code)
	}
	if w := doJSON(r, http.MethodPut, naBase+"/rating", map[string]int{"score": 5}, otherHdr); w.Code != http.StatusNotFound {
		t.Fatalf("missing skill rating PUT = %d, want 404", w.Code)
	}

	// 软删公开技能立即退出互动
	if w := do(r, http.MethodDelete, pubBase, nil, ownerHdr); w.Code != http.StatusOK {
		t.Fatalf("owner delete skill = %d: %s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodPut, pubBase+"/favorite", nil, otherHdr); w.Code != http.StatusNotFound {
		t.Fatalf("soft-deleted skill favorite PUT = %d, want 404", w.Code)
	}
	if w := do(r, http.MethodDelete, pubBase+"/favorite", nil, ownerHdr); w.Code != http.StatusNotFound {
		t.Fatalf("soft-deleted skill favorite DELETE = %d, want 404", w.Code)
	}
	if w := doJSON(r, http.MethodPut, pubBase+"/rating", map[string]int{"score": 3}, otherHdr); w.Code != http.StatusNotFound {
		t.Fatalf("soft-deleted skill rating PUT = %d, want 404", w.Code)
	}
	if w := do(r, http.MethodGet, pubBase+"/interaction", nil, otherHdr); w.Code != http.StatusNotFound {
		t.Fatalf("soft-deleted skill interaction GET = %d, want 404", w.Code)
	}
}

// ---------------------------------------------------------------- 评分

func TestAPIRatingAuthSelfRatingValidationAndUpsertUnrounded(t *testing.T) {
	_, r := newTestServer(t)
	ownerHdr, _ := register(t, r, "it-rt-owner", "password-123")
	u1Hdr, _ := register(t, r, "it-rt-u1", "password-123")
	u2Hdr, _ := register(t, r, "it-rt-u2", "password-123")
	u3Hdr, _ := register(t, r, "it-rt-u3", "password-123")
	itPub(t, r, ownerHdr, "itrating", "public", "dev", "")

	base := "/api/v1/skills/it-rt-owner/itrating"
	if w := doJSON(r, http.MethodPut, base+"/rating", map[string]int{"score": 5}, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous rating PUT = %d, want 401", w.Code)
	}
	// 自评：会话与 PAT 均 403 self_rating_forbidden，且不产生票
	ownerTok := createTokenViaAPI(t, r, ownerHdr, "self-pat")
	for _, hdr := range []map[string]string{ownerHdr, bearer(ownerTok)} {
		w := doJSON(r, http.MethodPut, base+"/rating", map[string]int{"score": 5}, hdr)
		if w.Code != http.StatusForbidden {
			t.Fatalf("self rating = %d, want 403: %s", w.Code, w.Body.String())
		}
		var e struct {
			Code string `json:"code"`
		}
		decode(t, w, &e)
		if e.Code != "self_rating_forbidden" {
			t.Fatalf("self rating error code = %q, want self_rating_forbidden", e.Code)
		}
	}
	if st := itGetInteraction(t, r, "it-rt-owner", "itrating", ownerHdr); st.Rating != nil {
		t.Fatalf("self rating was persisted: %+v", st)
	}

	// 非法 score 载荷：越界、非整数、缺失、null、字符串、浮点、坏 JSON → 400 且不记票
	badBodies := []any{
		map[string]any{"score": 0},
		map[string]any{"score": 6},
		map[string]any{"score": -1},
		map[string]any{"score": 4.5},
		map[string]any{"score": 1.00001},
		map[string]any{},
		map[string]any{"score": nil},
		map[string]any{"score": "3"},
		map[string]any{"score": true},
	}
	for i, payload := range badBodies {
		w := doJSON(r, http.MethodPut, base+"/rating", payload, u1Hdr)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("bad payload #%d (%v) = %d, want 400: %s", i, payload, w.Code, w.Body.String())
		}
	}
	if w := do(r, http.MethodPut, base+"/rating", bytes.NewBufferString("{not-json"), map[string]string{
		"Cookie": u1Hdr["Cookie"], "Content-Type": "application/json",
	}); w.Code != http.StatusBadRequest {
		t.Fatalf("malformed JSON rating = %d, want 400", w.Code)
	}
	wd := do(r, http.MethodGet, base, nil, nil)
	var det map[string]any
	decode(t, wd, &det)
	if det["rating_count"].(float64) != 0 || det["rating_avg"] != nil {
		t.Fatalf("invalid ratings leaked into aggregate: count=%v avg=%v", det["rating_count"], det["rating_avg"])
	}

	// 边界 1 与 5 合法；每人一票可改；未舍入均分 5/3
	for _, tc := range []struct {
		hdr   map[string]string
		score int
	}{{u1Hdr, 1}, {u2Hdr, 5}, {u3Hdr, 2}} {
		w := doJSON(r, http.MethodPut, base+"/rating", map[string]int{"score": tc.score}, tc.hdr)
		if w.Code != http.StatusOK {
			t.Fatalf("valid rating %d = %d: %s", tc.score, w.Code, w.Body.String())
		}
	}
	// 改票保持每人一票：u1 1→2、u2 5→1，最终三票 [2,1,2] sum=5 avg=5/3，总人数仍 3
	if w := doJSON(r, http.MethodPut, base+"/rating", map[string]int{"score": 2}, u1Hdr); w.Code != http.StatusOK {
		t.Fatalf("u1 update rating = %d", w.Code)
	}
	wu2 := doJSON(r, http.MethodPut, base+"/rating", map[string]int{"score": 1}, u2Hdr)
	if wu2.Code != http.StatusOK {
		t.Fatalf("u2 update rating = %d", wu2.Code)
	}
	var rresp struct {
		OK          bool     `json:"ok"`
		Score       int      `json:"score"`
		RatingCount int64    `json:"rating_count"`
		RatingAvg   *float64 `json:"rating_avg"`
	}
	decode(t, wu2, &rresp)
	if !rresp.OK || rresp.Score != 1 || rresp.RatingCount != 3 || rresp.RatingAvg == nil || math.Abs(*rresp.RatingAvg-5.0/3.0) > 1e-12 {
		t.Fatalf("rating update response = %+v, want score=1 count=3 avg=%v", rresp, 5.0/3.0)
	}

	if st := itGetInteraction(t, r, "it-rt-owner", "itrating", u1Hdr); st.Rating == nil || *st.Rating != 2 {
		t.Fatalf("u1 interaction rating = %+v, want 2", st)
	}
	if st := itGetInteraction(t, r, "it-rt-owner", "itrating", bearer(createTokenViaAPI(t, r, u2Hdr, "u2pat"))); st.Rating == nil || *st.Rating != 1 {
		t.Fatalf("u2 PAT interaction rating = %+v, want 1", st)
	}
	// 公共响应：零票 null、有票未舍入
	wd = do(r, http.MethodGet, base, nil, nil)
	decode(t, wd, &det)
	itCheckSkillAggregateFields(t, det)
	if math.Abs(det["rating_avg"].(float64)-5.0/3.0) > 1e-12 || det["rating_count"].(float64) != 3 {
		t.Fatalf("public detail aggregate = avg %v count %v", det["rating_avg"], det["rating_count"])
	}
}

// ---------------------------------------------------------------- 禁用与令牌撤销权限

func TestAPIInteractionDisabledUserAndRevokedPATRejected(t *testing.T) {
	srv, r := newTestServer(t)
	adminHdr, _ := register(t, r, "it-admin-root", "password-123")
	promoteToAdmin(t, srv, "it-admin-root")
	ownerHdr, _ := register(t, r, "it-auth-owner", "password-123")
	voterHdr, _ := register(t, r, "it-auth-voter", "password-123")
	itPub(t, r, ownerHdr, "authpubskill", "public", "dev", "")
	base := "/api/v1/skills/it-auth-owner/authpubskill"

	tok := createTokenViaAPI(t, r, voterHdr, "to-revoke")
	if w := do(r, http.MethodPut, base+"/favorite", nil, bearer(tok)); w.Code != http.StatusOK {
		t.Fatalf("pre-revoke PAT favorite = %d", w.Code)
	}
	var tokenID int64
	if err := srv.Store.DB.QueryRow(`SELECT id FROM tokens WHERE token_hash IS NOT NULL AND user_id=(SELECT id FROM users WHERE username='it-auth-voter') ORDER BY id DESC LIMIT 1`).Scan(&tokenID); err != nil {
		t.Fatalf("query token id: %v", err)
	}
	if w := do(r, http.MethodDelete, fmt.Sprintf("/api/v1/tokens/%d", tokenID), nil, voterHdr); w.Code != http.StatusOK {
		t.Fatalf("revoke token = %d: %s", w.Code, w.Body.String())
	}
	for _, w := range []*httptest.ResponseRecorder{
		do(r, http.MethodPut, base+"/favorite", nil, bearer(tok)),
		do(r, http.MethodDelete, base+"/favorite", nil, bearer(tok)),
		doJSON(r, http.MethodPut, base+"/rating", map[string]int{"score": 4}, bearer(tok)),
		do(r, http.MethodGet, "/api/v1/my/favorites", nil, bearer(tok)),
	} {
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("revoked PAT request = %d, want 401: %s", w.Code, w.Body.String())
		}
	}

	// 新 PAT + 会话在禁用账号后都必须被拒绝
	tok2 := createTokenViaAPI(t, r, voterHdr, "keeper")
	_ = do(r, http.MethodPut, base+"/favorite", nil, bearer(tok2))
	_ = doJSON(r, http.MethodPut, base+"/rating", map[string]int{"score": 4}, bearer(tok2))
	var voterUser struct {
		ID int64 `json:"id"`
	}
	wme := do(r, http.MethodGet, "/api/v1/auth/me", nil, voterHdr)
	decode(t, wme, &voterUser)
	if w := doJSON(r, http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/status", voterUser.ID),
		map[string]bool{"disabled": true}, adminHdr); w.Code != http.StatusOK {
		t.Fatalf("admin disable voter = %d: %s", w.Code, w.Body.String())
	}
	for name, hdr := range map[string]map[string]string{
		"cleared session": voterHdr,
		"disabled PAT":    bearer(tok2),
	} {
		for _, req := range []*httptest.ResponseRecorder{
			do(r, http.MethodPut, base+"/favorite", nil, hdr),
			do(r, http.MethodDelete, base+"/favorite", nil, hdr),
			doJSON(r, http.MethodPut, base+"/rating", map[string]int{"score": 5}, hdr),
			do(r, http.MethodGet, "/api/v1/my/favorites", nil, hdr),
		} {
			if req.Code != http.StatusUnauthorized {
				t.Fatalf("%s interaction request = %d, want 401: %s", name, req.Code, req.Body.String())
			}
		}
	}
}

// ---------------------------------------------------------------- 我的收藏、私有化隔离与标签字典（API e2e）

func TestAPIMyFavoritesPaginationAndPrivateFlipTagIsolation(t *testing.T) {
	_, r := newTestServer(t)
	authorHdr, _ := register(t, r, "it-pv-author", "password-123")
	readerHdr, _ := register(t, r, "it-pv-reader", "password-123")
	otherHdr, _ := register(t, r, "it-pv-other", "password-123")

	ids := make([]int64, 5)
	for i := 0; i < 5; i++ {
		tags := "shared-pv"
		if i == 2 {
			tags = "priv-only-pv,shared-pv"
		}
		ids[i] = itPub(t, r, authorHdr, fmt.Sprintf("pvskill%d", i), "public", "dev", tags)
	}
	privID := itPub(t, r, authorHdr, "pvauthorpriv", "private", "dev", "author-only-pv")

	for i := range ids {
		name := fmt.Sprintf("pvskill%d", i)
		if w := do(r, http.MethodPut, fmt.Sprintf("/api/v1/skills/it-pv-author/%s/favorite", name), nil, readerHdr); w.Code != http.StatusOK {
			t.Fatalf("favorite %s = %d: %s", name, w.Code, w.Body.String())
		}
	}
	// 私有技能不能收藏
	if w := do(r, http.MethodPut, "/api/v1/skills/it-pv-author/pvauthorpriv/favorite", nil, readerHdr); w.Code != http.StatusNotFound {
		t.Fatalf("favorite private skill = %d, want 404", w.Code)
	}

	// 未登录 /my/favorites 401
	if w := do(r, http.MethodGet, "/api/v1/my/favorites", nil, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous /my/favorites = %d, want 401", w.Code)
	}

	// 分页独立性：page 变化不改变 total；页间无交集；并集为全部 5 项
	var collected []int64
	for page, wantLen := range map[int]int{1: 2, 2: 2, 3: 1} {
		env := itGetFavorites(t, r, fmt.Sprintf("/api/v1/my/favorites?page=%d&size=2", page), readerHdr)
		if env.Total != 5 || env.Page != page || env.Size != 2 || len(env.Items) != wantLen {
			t.Fatalf("page=%d envelope total=%d len=%d page=%d size=%d", page, env.Total, len(env.Items), env.Page, env.Size)
		}
		collected = append(collected, itIDs(env.Items)...)
	}
	if len(collected) != 5 || len(uniqueInts(collected)) != 5 {
		t.Fatalf("favorites pages overlap or incomplete: %v", collected)
	}

	// 公共标签字典前置：公开技能标签在字典中；只挂在私有技能上的 author-only-pv 不可见
	tagsBefore := itPublicTagSet(t, r)
	if !tagsBefore["priv-only-pv"] || !tagsBefore["shared-pv"] {
		t.Fatalf("public skill tags missing before flip: %v", tagsBefore)
	}
	if tagsBefore["author-only-pv"] {
		t.Fatal("author-only-pv (private skill tag) must not be in public dictionary")
	}

	// 将第 3 个技能（ids[2]，独占标签 priv-only-pv）转为私有。
	// PUT /metadata 为全量替换语义（category/tags 需一并提交，与前端 Edit.vue 一致）。
	flipName := "pvskill2"
	wflip := doJSON(r, http.MethodPut, "/api/v1/skills/it-pv-author/"+flipName+"/metadata",
		map[string]any{"visibility": "private", "category": "dev", "tags": []string{"priv-only-pv", "shared-pv"}}, authorHdr)
	if wflip.Code != http.StatusOK {
		t.Fatalf("flip to private = %d: %s", wflip.Code, wflip.Body.String())
	}

	// 收藏列表立即不再展示私有技能，total 同步缩减
	favAfter := itGetFavorites(t, r, "/api/v1/my/favorites?page=1&size=20", readerHdr)
	if favAfter.Total != 4 || itContains(itIDs(favAfter.Items), ids[2]) {
		t.Fatalf("privatized skill still in /my/favorites: total=%d ids=%v", favAfter.Total, itIDs(favAfter.Items))
	}
	// 公共列表、搜索、标签筛选、详情、互动全部不可见
	wl := do(r, http.MethodGet, "/api/v1/skills?size=50", nil, nil)
	var pubEnv itEnvelope
	decode(t, wl, &pubEnv)
	if itContains(itIDs(pubEnv.Items), ids[2]) || itContains(itIDs(pubEnv.Items), privID) {
		t.Fatalf("private skill in public /skills list: ids=%v", itIDs(pubEnv.Items))
	}
	wtagList := do(r, http.MethodGet, "/api/v1/skills?tags=priv-only-pv&size=50", nil, nil)
	var tagEnv itEnvelope
	decode(t, wtagList, &tagEnv)
	if tagEnv.Total != 0 || len(tagEnv.Items) != 0 {
		t.Fatalf("tag filter priv-only-pv still finds privatized skill: %+v", tagEnv)
	}
	for _, hdr := range []map[string]string{nil, otherHdr, readerHdr} {
		if w := do(r, http.MethodGet, "/api/v1/skills/it-pv-author/"+flipName, nil, hdr); w.Code != http.StatusNotFound {
			t.Fatalf("privatized detail for non-author = %d, want 404", w.Code)
		}
	}
	if w := do(r, http.MethodPut, "/api/v1/skills/it-pv-author/"+flipName+"/favorite", nil, readerHdr); w.Code != http.StatusNotFound {
		t.Fatalf("privatized favorite PUT = %d, want 404", w.Code)
	}

	// 作者凭有效会话 Cookie 与 PAT 均可读自己的私有详情；他人 PAT 不可读
	if w := do(r, http.MethodGet, "/api/v1/skills/it-pv-author/"+flipName, nil, authorHdr); w.Code != http.StatusOK {
		t.Fatalf("author Cookie read own private detail = %d, want 200: %s", w.Code, w.Body.String())
	}
	authorTok := createTokenViaAPI(t, r, authorHdr, "author-priv")
	wPat := do(r, http.MethodGet, "/api/v1/skills/it-pv-author/"+flipName, nil, bearer(authorTok))
	if wPat.Code != http.StatusOK {
		t.Fatalf("author PAT read own private detail = %d, want 200", wPat.Code)
	}
	var privDet map[string]any
	decode(t, wPat, &privDet)
	if privDet["visibility"] != "private" {
		t.Fatalf("author private detail visibility = %v", privDet["visibility"])
	}
	// 私有技能自身标签关系必须保留（公共字典按可见性过滤，而非破坏 skill_tags）
	privTags, _ := privDet["tags"].([]any)
	privTagFound := false
	for _, tv := range privTags {
		if tv == "priv-only-pv" {
			privTagFound = true
		}
	}
	if !privTagFound {
		t.Fatalf("privatized skill lost its own tags in author detail: %v", privDet["tags"])
	}
	otherTok := createTokenViaAPI(t, r, otherHdr, "other-pat")
	if w := do(r, http.MethodGet, "/api/v1/skills/it-pv-author/"+flipName, nil, bearer(otherTok)); w.Code != http.StatusNotFound {
		t.Fatalf("other user PAT read private detail = %d, want 404", w.Code)
	}

	// 标签字典：独占标签立即消失，共享标签仍在；私有独占标签始终不出现
	tagsAfter := itPublicTagSet(t, r)
	if tagsAfter["priv-only-pv"] {
		t.Fatal("tag priv-only-pv still in public dictionary after privatization")
	}
	if !tagsAfter["shared-pv"] {
		t.Fatal("shared public tag wrongly removed from dictionary")
	}
	if tagsAfter["author-only-pv"] {
		t.Fatal("private-only tag author-only-pv leaked into dictionary")
	}

	// 转回公开后标签恢复可见（公共字典实时反映当前公开技能）
	if w := doJSON(r, http.MethodPut, "/api/v1/skills/it-pv-author/"+flipName+"/metadata",
		map[string]any{"visibility": "public", "category": "dev", "tags": []string{"priv-only-pv", "shared-pv"}}, authorHdr); w.Code != http.StatusOK {
		t.Fatalf("flip back to public = %d: %s", w.Code, w.Body.String())
	}
	if tagsRestored := itPublicTagSet(t, r); !tagsRestored["priv-only-pv"] {
		t.Fatal("restored public tag missing from dictionary")
	}
}

func uniqueInts(in []int64) []int64 {
	m := map[int64]bool{}
	var out []int64
	for _, v := range in {
		if !m[v] {
			m[v] = true
			out = append(out, v)
		}
	}
	return out
}

func TestAPIMyFavoritesExcludesSoftDeletedSkillAndItsTag(t *testing.T) {
	_, r := newTestServer(t)
	authorHdr, _ := register(t, r, "it-del-author", "password-123")
	readerHdr, _ := register(t, r, "it-del-reader", "password-123")
	id := itPub(t, r, authorHdr, "delcand", "public", "dev", "del-exclusive-tag")

	if w := do(r, http.MethodPut, "/api/v1/skills/it-del-author/delcand/favorite", nil, readerHdr); w.Code != http.StatusOK {
		t.Fatal("favorite failed")
	}
	if !itPublicTagSet(t, r)["del-exclusive-tag"] {
		t.Fatal("precondition: tag should be public before delete")
	}
	if w := do(r, http.MethodDelete, "/api/v1/skills/it-del-author/delcand", nil, authorHdr); w.Code != http.StatusOK {
		t.Fatalf("delete skill = %d: %s", w.Code, w.Body.String())
	}
	env := itGetFavorites(t, r, "/api/v1/my/favorites", readerHdr)
	if env.Total != 0 || len(env.Items) != 0 || itContains(itIDs(env.Items), id) {
		t.Fatalf("soft-deleted skill still shown in favorites: %+v", env)
	}
	if itPublicTagSet(t, r)["del-exclusive-tag"] {
		t.Fatal("soft-deleted skill exclusive tag still in public tag dictionary")
	}
}

// ---------------------------------------------------------------- 榜单 API

func TestAPIRankingsParamValidationEmptyAndWindowEnvelope(t *testing.T) {
	_, r := newTestServer(t)
	for _, q := range []string{
		"", "metric=", "metric=stars&period=7d", "metric=downloads&period=1d",
		"metric=rating", "period=7d", "metric=downloads&period=7D",
	} {
		w := do(r, http.MethodGet, "/api/v1/rankings?"+q, nil, nil)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("GET /rankings?%s = %d, want 400: %s", q, w.Code, w.Body.String())
		}
	}

	for _, metric := range []string{"downloads", "rating"} {
		for _, period := range []string{"7d", "30d", "all"} {
			q := fmt.Sprintf("metric=%s&period=%s", metric, period)
			w := do(r, http.MethodGet, "/api/v1/rankings?"+q, nil, nil)
			if w.Code != http.StatusOK {
				t.Fatalf("valid rankings %s = %d: %s", q, w.Code, w.Body.String())
			}
			rawMap := map[string]any{}
			decode(t, w, &rawMap)
			if _, ok := rawMap["from"]; !ok {
				t.Fatal("rankings response missing from key")
			}
			if _, ok := rawMap["to"]; !ok {
				t.Fatal("rankings response missing to key")
			}
			res := itGetRankings(t, r, q)
			if res.Metric != metric || res.Period != period || len(res.Items) != 0 {
				t.Fatalf("empty rankings echo/items mismatch: %+v", res)
			}
			if period == "all" {
				if res.From != nil || res.To != nil || rawMap["from"] != nil || rawMap["to"] != nil {
					t.Fatalf("all rankings from/to must be null: from=%v to=%v", res.From, res.To)
				}
			} else {
				if res.From == nil || res.To == nil {
					t.Fatalf("%s from/to must be non-null UTC timestamps", period)
				}
				days := 7
				if period == "30d" {
					days = 30
				}
				want := time.Duration(days) * 24 * time.Hour
				if d := res.To.Sub(*res.From); d < want || d > want+2*time.Second {
					t.Fatalf("%s window span = %v, want ~%v", period, d, want)
				}
				if res.From.Location() != time.UTC {
					t.Fatalf("from timezone = %v, want UTC", res.From.Location())
				}
			}
		}
	}
}

func TestAPIRankingsOrderVotesDownloadsDedupAndVisibility(t *testing.T) {
	srv, r := newTestServer(t)
	ownerHdr, _ := register(t, r, "it-rk-owner", "password-123")
	u1Hdr, _ := register(t, r, "it-rk-u1", "password-123")
	u2Hdr, _ := register(t, r, "it-rk-u2", "password-123")
	u3Hdr, _ := register(t, r, "it-rk-u3", "password-123")

	s1 := itPub(t, r, ownerHdr, "rktoptwo", "public", "dev", "ranktag")
	s2 := itPub(t, r, ownerHdr, "rktoptone", "public", "dev", "")
	sPriv := itPub(t, r, ownerHdr, "rkpriv", "private", "dev", "")
	sDel := itPub(t, r, ownerHdr, "rkdel", "public", "dev", "")

	// s1: 两票 5（avg5, votes2）；s2: 一票 5（avg5, votes1）→ 同均分按票数降序
	if w := doJSON(r, http.MethodPut, "/api/v1/skills/it-rk-owner/rktoptwo/rating", map[string]int{"score": 5}, u1Hdr); w.Code != http.StatusOK {
		t.Fatalf("u1 rate s1 = %d", w.Code)
	}
	_ = doJSON(r, http.MethodPut, "/api/v1/skills/it-rk-owner/rktoptwo/rating", map[string]int{"score": 5}, u2Hdr)
	_ = doJSON(r, http.MethodPut, "/api/v1/skills/it-rk-owner/rktoptone/rating", map[string]int{"score": 5}, u3Hdr)

	// 私有与软删技能即便库里有高分也不入榜：直接落库绕过 API 可见性限制以验证 SQL 过滤
	ownerUser, _ := srv.Store.GetUserByUsername("it-rk-owner")
	_ = srv.Store.SetRating(ownerUser.ID, sPriv, 5)
	_ = srv.Store.SetRating(ownerUser.ID, sDel, 5)
	_ = srv.Store.SoftDeleteSkill(sDel)
	// 私有技能补 10 条下载事件确保若不过滤可见性必然登顶下载榜
	for i := 0; i < 10; i++ {
		_, _ = srv.Store.DB.Exec(`INSERT INTO downloads(skill_id, ip_hash, source, created_at) VALUES (?,?,?,?)`,
			sPriv, fmt.Sprintf("priv-ip-%d", i), "web", time.Now().UTC().Format(time.RFC3339))
	}
	_, _ = srv.Store.DB.Exec(`UPDATE skills SET download_count=10 WHERE id=?`, sPriv)

	r7 := itGetRankings(t, r, "metric=rating&period=7d")
	if len(r7.Items) != 2 || r7.Items[0].ID != s1 || r7.Items[1].ID != s2 {
		t.Fatalf("7d rating rankings order = %+v, want [s1(id=%d), s2(id=%d)]", r7.Items, s1, s2)
	}
	if r7.Items[0].Rank != 1 || r7.Items[1].Rank != 2 || r7.Items[0].Votes != 2 || r7.Items[1].Votes != 1 {
		t.Fatalf("rating ranks/votes = %+v", r7.Items)
	}
	if r7.Items[0].RatingCount != 2 || r7.Items[0].RatingAvg == nil || *r7.Items[0].RatingAvg != 5 || r7.Items[0].LatestAt == nil {
		t.Fatalf("rating item aggregate fields mismatch: %+v", r7.Items[0])
	}
	for _, it := range r7.Items {
		if it.ID == sPriv || it.ID == sDel {
			t.Fatalf("private/deleted skill in rating rankings: %+v", it)
		}
	}
	if lim := itGetRankings(t, r, "metric=rating&period=all&limit=1"); len(lim.Items) != 1 || lim.Items[0].Rank != 1 {
		t.Fatalf("limit=1 not honored: %+v", lim.Items)
	}

	// 下载去重经真实 HTTP 下载验证：同 IP 两次下载只记 1 次，另一 IP 再记 1 次 → 共 2 次
	for i, ip := range []string{"203.0.113.10", "203.0.113.10", "203.0.113.11"} {
		w := itDoFromIP(r, http.MethodGet, "/api/v1/skills/it-rk-owner/rktoptwo/download", ip)
		if w.Code != http.StatusOK {
			t.Fatalf("download #%d = %d: %s", i, w.Code, w.Body.String())
		}
	}
	wd := do(r, http.MethodGet, "/api/v1/skills/it-rk-owner/rktoptwo", nil, nil)
	var det map[string]any
	decode(t, wd, &det)
	if det["download_count"].(float64) != 2 {
		t.Fatalf("detail download_count after 3 requests (2 same IP) = %v, want 2", det["download_count"])
	}
	d7 := itGetRankings(t, r, "metric=downloads&period=7d")
	if len(d7.Items) == 0 || d7.Items[0].ID != s1 || d7.Items[0].Value != 2 || d7.Items[0].Votes != 0 {
		t.Fatalf("7d downloads top item mismatch: %+v", d7.Items)
	}
	for _, it := range d7.Items {
		if it.ID == sPriv {
			t.Fatal("private skill leaked into downloads rankings")
		}
	}
	dAll := itGetRankings(t, r, "metric=downloads&period=all")
	found := false
	for _, it := range dAll.Items {
		if it.ID == s1 {
			found = true
			if it.Value != 2 {
				t.Fatalf("all downloads value = %v, want cumulative 2", it.Value)
			}
		}
	}
	if !found {
		t.Fatal("downloaded skill missing from all downloads board")
	}
}

// ---------------------------------------------------------------- 推荐 API

func TestAPIRecommendationsOrderExclusionsPaginationAndFallback(t *testing.T) {
	_, r := newTestServer(t)
	ownerHdr, _ := register(t, r, "it-rec-owner", "password-123")
	u1Hdr, _ := register(t, r, "it-rec-u1", "password-123")
	u2Hdr, _ := register(t, r, "it-rec-u2", "password-123")

	baseID := itPub(t, r, ownerHdr, "recbaseone", "public", "dev", "rgo,rcli")
	topCand := itPub(t, r, ownerHdr, "rectopcand", "public", "dev", "rgo,rcli")
	otherFavCand := itPub(t, r, ownerHdr, "recotherfav", "public", "ops", "rgo,rcli")
	privID := itPub(t, r, ownerHdr, "recprivskill", "private", "dev", "rgo,rcli")

	// u1 收藏 topCand：u1 请求推荐应排除 topCand 和 base，但 u2（未收藏 topCand）仍应看到 topCand
	if w := do(r, http.MethodPut, "/api/v1/skills/it-rec-owner/rectopcand/favorite", nil, u1Hdr); w.Code != http.StatusOK {
		t.Fatalf("u1 favorite topCand = %d", w.Code)
	}

	fetchRec := func(query string, hdr map[string]string) itEnvelope {
		t.Helper()
		w := do(r, http.MethodGet, "/api/v1/recommendations"+query, nil, hdr)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /recommendations%s = %d: %s", query, w.Code, w.Body.String())
		}
		itCheckEnvelopeKeys(t, w.Body.Bytes())
		var env itEnvelope
		decode(t, w, &env)
		for _, m := range env.Items {
			itCheckSkillAggregateFields(t, m)
			if m["visibility"] != "public" {
				t.Fatalf("non-public skill in recommendations: %v", m)
			}
		}
		return env
	}

	anon := fetchRec("?skill_id="+fmt.Sprint(baseID)+"&size=50", nil)
	anonIDs := itIDs(anon.Items)
	if itContains(anonIDs, baseID) || itContains(anonIDs, privID) {
		t.Fatalf("base or private skill in anonymous base recommendations: %v", anonIDs)
	}
	if !itContains(anonIDs, topCand) {
		t.Fatal("expected topCand in anonymous recommendations to prove exclusion test discriminates")
	}
	if anon.Total != int64(len(anon.Items)) {
		t.Fatalf("size=50 should fit all eligible candidates: total=%d len=%d", anon.Total, len(anon.Items))
	}

	u1Env := fetchRec("?skill_id="+fmt.Sprint(baseID)+"&size=50", u1Hdr)
	u1IDs := itIDs(u1Env.Items)
	if itContains(u1IDs, baseID) || itContains(u1IDs, topCand) || itContains(u1IDs, privID) {
		t.Fatalf("u1 recommendations leaked base/favorited/private: %v", u1IDs)
	}
	// otherFavCand 被他人收藏的情况不影响 u1：先让 u2 收藏 otherFavCand 并确认 u1 仍可见
	if w := do(r, http.MethodPut, "/api/v1/skills/it-rec-owner/recotherfav/favorite", nil, u2Hdr); w.Code != http.StatusOK {
		t.Fatal("u2 favorite failed")
	}
	u1Env2 := fetchRec("?skill_id="+fmt.Sprint(baseID)+"&size=50", u1Hdr)
	if !itContains(itIDs(u1Env2.Items), otherFavCand) {
		t.Fatal("skill favorited by another user u2 wrongly excluded from u1 recommendations")
	}
	// u2 的推荐只排除 u2 自己收藏的 otherFavCand 与 base，不排除 u1 收藏的 topCand
	u2Env := fetchRec("?skill_id="+fmt.Sprint(baseID)+"&size=50", u2Hdr)
	u2IDs := itIDs(u2Env.Items)
	if itContains(u2IDs, otherFavCand) || !itContains(u2IDs, topCand) {
		t.Fatalf("u2 per-user exclusion wrong: %v", u2IDs)
	}

	// 推荐排序同类优先于标签重合：topCand（同类 dev）应在 otherFavCand（异类 ops，相同标签）之前
	// 注意 u1 视角 topCand 被排除，故用匿名列表检查
	posTop, posOther := -1, -1
	for i, m := range anon.Items {
		id := int64(m["id"].(float64))
		if id == topCand {
			posTop = i
		}
		if id == otherFavCand {
			posOther = i
		}
	}
	if posTop < 0 || posOther < 0 || posTop > posOther {
		t.Fatalf("same-category candidate should precede different-category candidate: posTop=%d posOther=%d", posTop, posOther)
	}

	// 分页信封：page/size 回显且 total 不随分页改变
	p1 := fetchRec("?skill_id="+fmt.Sprint(baseID)+"&page=1&size=1", nil)
	p2 := fetchRec("?skill_id="+fmt.Sprint(baseID)+"&page=2&size=1", nil)
	if p1.Size != 1 || p1.Page != 1 || len(p1.Items) != 1 || p2.Page != 2 || p1.Total != p2.Total {
		t.Fatalf("recommendation pagination mismatch: p1=%+v p2=%+v", p1, p2)
	}

	// 私有/不存在 skill_id 降级冷启动，返回 200 且不泄露私有技能
	for _, sidQ := range []string{fmt.Sprint(privID), "99999999"} {
		env := fetchRec("?skill_id="+sidQ+"&size=50", nil)
		if itContains(itIDs(env.Items), privID) {
			t.Fatalf("private skill leaked for cold-start fallback skill_id=%s", sidQ)
		}
	}
}

func TestAPIRecommendationsColdStartPopularOrder(t *testing.T) {
	_, r := newTestServer(t)
	ownerHdr, _ := register(t, r, "it-cold-owner", "password-123")
	uA, _ := register(t, r, "it-cold-ua", "password-123")
	uB, _ := register(t, r, "it-cold-ub", "password-123")

	// popTwo: 2 人收藏；popOne: 1 人收藏但下载更多 → 收藏偏好优先于下载量
	itPub(t, r, ownerHdr, "coldpopone", "public", "dev", "")
	lowFavHighDL := "coldpopone"
	itPub(t, r, ownerHdr, "coldpoptwo", "public", "dev", "")
	for _, h := range []map[string]string{uA, uB} {
		_ = do(r, http.MethodPut, "/api/v1/skills/it-cold-owner/coldpoptwo/favorite", nil, h)
	}
	_ = do(r, http.MethodPut, "/api/v1/skills/it-cold-owner/coldpopone/favorite", nil, uA)
	// 提升 coldpopone 的累计下载量
	wD := itDoFromIP(r, http.MethodGet, "/api/v1/skills/it-cold-owner/coldpopone/download", "198.51.100.5")
	if wD.Code != http.StatusOK {
		t.Fatalf("download coldpopone = %d", wD.Code)
	}

	w := do(r, http.MethodGet, "/api/v1/recommendations?size=50", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("cold start GET = %d", w.Code)
	}
	var env itEnvelope
	decode(t, w, &env)
	if env.Total != 2 || len(env.Items) != 2 {
		t.Fatalf("cold start total/items = %d/%d, want 2/2: %s", env.Total, len(env.Items), w.Body.String())
	}
	if env.Items[0]["name"] != "coldpoptwo" || env.Items[1]["name"] != lowFavHighDL {
		t.Fatalf("cold start must sort favorites before downloads: first=%v second=%v", env.Items[0]["name"], env.Items[1]["name"])
	}
}

// ---------------------------------------------------------------- 搜索参数与兼容（AC1 后端契约）

func TestAPISearchListQCategoryTagsSortPageContract(t *testing.T) {
	srv, r := newTestServer(t)
	ownerHdr, _ := register(t, r, "it-sq-owner", "password-123")

	itPub(t, r, ownerHdr, "alphadev", "public", "dev", "go,cli")
	itPub(t, r, ownerHdr, "alphapub", "public", "dev", "go")
	itPub(t, r, ownerHdr, "alphamix", "public", "ops", "go,cli")
	itPub(t, r, ownerHdr, "alphasecret", "private", "dev", "go,secret-go-only")

	// 累计下载量排序验证：alphamix 下载量最高
	_, err := srv.Store.DB.Exec(`UPDATE skills SET download_count=42 WHERE name='alphamix'`)
	if err != nil {
		t.Fatal(err)
	}

	list := func(query string) itEnvelope {
		t.Helper()
		w := do(r, http.MethodGet, "/api/v1/skills?"+query, nil, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /skills?%s = %d: %s", query, w.Code, w.Body.String())
		}
		var env itEnvelope
		decode(t, w, &env)
		for _, m := range env.Items {
			itCheckSkillAggregateFields(t, m)
			if m["visibility"] != "public" {
				t.Fatalf("private skill in public list: %v", m)
			}
		}
		return env
	}

	names := func(env itEnvelope) []string {
		out := make([]string, len(env.Items))
		for i, m := range env.Items {
			out[i] = m["name"].(string)
		}
		return out
	}

	allQ := list("q=alpha&size=50")
	if allQ.Total != 3 || len(names(allQ)) != 3 {
		t.Fatalf("q=alpha total = %d names=%v, want 3 public skills", allQ.Total, names(allQ))
	}
	if env := list("q=alpha&category=dev&size=50"); env.Total != 2 {
		t.Fatalf("q=alpha&category=dev total = %d, want 2", env.Total)
	}
	// 多标签逗号分隔：必须同时命中 go 与 cli（alphapub 只有 go）
	tagEnv := list("q=alpha&tags=go,cli&size=50")
	if tagEnv.Total != 2 {
		t.Fatalf("tags=go,cli total = %d, want 2 (got %v)", tagEnv.Total, names(tagEnv))
	}
	if env := list("q=alpha&tags=go,cli&category=ops"); env.Total != 1 || env.Items[0]["name"] != "alphamix" {
		t.Fatalf("combined q/category/tags filter failed: %+v", env)
	}
	if env := list("q=alpha&sort=downloads&size=50"); env.Items[0]["name"] != "alphamix" {
		t.Fatalf("sort=downloads first = %v, want alphamix", env.Items[0]["name"])
	}
	// 分页 envelope 与页间不重叠
	pg1 := list("q=alpha&page=1&size=2")
	pg2 := list("q=alpha&page=2&size=2")
	if pg1.Total != 3 || pg2.Total != 3 || pg2.Page != 2 || pg2.Size != 2 || len(pg1.Items) != 2 || len(pg2.Items) != 1 {
		t.Fatalf("search pagination mismatch: pg1=%+v pg2=%+v", pg1, pg2)
	}
	if itIDs(pg1.Items)[0] == itIDs(pg2.Items)[0] {
		t.Fatal("search page 1 and page 2 overlap")
	}
	// tags=go 命中 alphadev/alphapub/alphamix 共 3 个公开技能（私有 alphasecret 不计入）
	if env := list("tags=go&size=50"); env.Total != 3 {
		t.Fatalf("tags=go total = %d, want 3 public skills (got %v)", env.Total, names(env))
	}
	// 私有独占标签 secret-go-only 不进字典、按该标签筛选公开结果为空
	if env := list("tags=secret-go-only&size=50"); env.Total != 0 || len(env.Items) != 0 {
		t.Fatalf("private-only tag returned public skills: %+v", env)
	}
	if itPublicTagSet(t, r)["secret-go-only"] {
		t.Fatal("private-only tag secret-go-only leaked into public tag dictionary")
	}
	// 旧参数 query 兼容；q 与 query 同时存在时 q 优先
	if env := list("query=alphamix"); env.Total != 1 || env.Items[0]["name"] != "alphamix" {
		t.Fatalf("legacy query param broken: %+v", env)
	}
	if env := list("q=alphadev&query=alphamix"); env.Total != 1 || env.Items[0]["name"] != "alphadev" {
		t.Fatalf("q precedence over query broken: %v", names(env))
	}
	// 空库与无匹配语义：无匹配 total=0、items=[]
	if env := list("q=zzzznotfound999"); env.Total != 0 || len(env.Items) != 0 {
		t.Fatalf("no-match search should return total=0 empty items: %+v", env)
	}
}

// ---------------------------------------------------------------- CLI 下载与 Git 网关兼容

func TestAPIInteractionAndV3DoNotBreakCLIDownloadOrGitProtocol(t *testing.T) {
	_, r := newTestServer(t)
	ownerHdr, _ := register(t, r, "it-cli-owner", "password-123")
	userHdr, _ := register(t, r, "it-cli-user", "password-123")
	itPub(t, r, ownerHdr, "cliskill", "public", "dev", "cli")

	// PAT 收藏/评分后，CLI 下载（Bearer PAT + src=cli）与 ZIP/TGZ 格式保持兼容
	tok := createTokenViaAPI(t, r, userHdr, "cli-pat")
	patHdr := bearer(tok)
	if w := do(r, http.MethodPut, "/api/v1/skills/it-cli-owner/cliskill/favorite", nil, patHdr); w.Code != http.StatusOK {
		t.Fatalf("PAT favorite = %d", w.Code)
	}
	if w := doJSON(r, http.MethodPut, "/api/v1/skills/it-cli-owner/cliskill/rating", map[string]int{"score": 5}, patHdr); w.Code != http.StatusOK {
		t.Fatalf("PAT rating = %d", w.Code)
	}

	wZip := do(r, http.MethodGet, "/api/v1/skills/it-cli-owner/cliskill/download?src=cli", nil, patHdr)
	if wZip.Code != http.StatusOK || wZip.Body.Len() < 4 {
		t.Fatalf("CLI zip download bad status/size: code=%d len=%d", wZip.Code, wZip.Body.Len())
	}
	if !bytes.Equal(wZip.Body.Bytes()[:2], []byte("PK")) {
		t.Fatalf("CLI zip download bad magic: %q", wZip.Body.Bytes()[:2])
	}
	wTgz := do(r, http.MethodGet, "/api/v1/skills/it-cli-owner/cliskill/download?format=tgz&src=cli", nil, patHdr)
	if wTgz.Code != http.StatusOK || wTgz.Body.Len() < 2 || !bytes.Equal(wTgz.Body.Bytes()[:2], []byte{0x1f, 0x8b}) {
		t.Fatalf("CLI tgz download invalid: code=%d ct=%s", wTgz.Code, wTgz.Header().Get("Content-Type"))
	}

	// latest 与 Git smart HTTP：公开技能匿名可读 refs，PAT 也可读
	wLat := do(r, http.MethodGet, "/api/v1/skills/it-cli-owner/cliskill/latest", nil, patHdr)
	if wLat.Code != http.StatusOK {
		t.Fatalf("GET latest with PAT = %d: %s", wLat.Code, wLat.Body.String())
	}
	var lat struct {
		Version string `json:"version"`
	}
	decode(t, wLat, &lat)
	if lat.Version != "1.0.0" {
		t.Fatalf("latest version = %q, want 1.0.0", lat.Version)
	}
	wGit := do(r, http.MethodGet, "/git/it-cli-owner/cliskill.git/info/refs?service=git-upload-pack", nil, nil)
	if wGit.Code != http.StatusOK {
		t.Fatalf("anonymous git smart-http info/refs = %d: %s", wGit.Code, wGit.Body.String())
	}
	wGitPAT := do(r, http.MethodGet, "/git/it-cli-owner/cliskill.git/info/refs?service=git-upload-pack", nil, patHdr)
	if wGitPAT.Code != http.StatusOK {
		t.Fatalf("PAT git smart-http info/refs = %d", wGitPAT.Code)
	}
}

// ---------------------------------------------------------------- doJSON 共享 map 污染回归（专项）

func TestDoJSONHeaderMapIsolationOnSharedSessionMapReuse(t *testing.T) {
	_, r := newTestServer(t)
	hdr, _ := register(t, r, "it-map-owner", "password-123")
	cookieBefore := hdr["Cookie"]
	beforeLen := len(hdr)

	// 连续多次 doJSON 带 payload，调用方复用的会话 map 不得被写入 Content-Type
	for i := 0; i < 3; i++ {
		w := doJSON(r, http.MethodPost, "/api/v1/tokens", map[string]string{"name": fmt.Sprintf("tok-%d", i)}, hdr)
		if w.Code != http.StatusOK {
			t.Fatalf("POST /tokens #%d = %d: %s", i, w.Code, w.Body.String())
		}
		if _, exists := hdr["Content-Type"]; exists || len(hdr) != beforeLen || hdr["Cookie"] != cookieBefore {
			t.Fatalf("doJSON polluted caller's shared header map: %v", hdr)
		}
	}

	// 同一 map 紧接着复用做 multipart 发布：Content-Type 必须仍是 multipart 而非残留 JSON
	wPub := publish(t, r, hdr, makeSkillZip(t), map[string]string{
		"name": "mapreuseskill", "version": "1.0.0", "visibility": "public",
	})
	if wPub.Code != http.StatusOK {
		t.Fatalf("publish after doJSON with reused session map = %d: %s (map=%v)", wPub.Code, wPub.Body.String(), hdr)
	}

	// 复用 map 传自定义 Content-Type 时保留自定义值，且不修改调用方 map
	custom := map[string]string{"Cookie": cookieBefore, "Content-Type": "application/json; charset=utf-8"}
	wCustom := doJSON(r, http.MethodPost, "/api/v1/tokens", map[string]string{"name": "custom-ct"}, custom)
	if wCustom.Code != http.StatusOK {
		t.Fatalf("custom Content-Type doJSON = %d: %s", wCustom.Code, wCustom.Body.String())
	}
	if custom["Content-Type"] != "application/json; charset=utf-8" {
		t.Fatalf("caller map Content-Type mutated: %v", custom)
	}

	// nil hdr 调用方不受影响（不 panic）
	if wNil := doJSON(r, http.MethodGet, "/api/v1/skills/mapreuseskillx", nil, nil); wNil.Code != http.StatusNotFound && wNil.Code != http.StatusOK {
		t.Fatalf("doJSON with nil payload/nil hdr unexpected code = %d", wNil.Code)
	}
}
