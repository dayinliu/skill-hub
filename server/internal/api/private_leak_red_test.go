// gored 岗 RED 回归（先红后绿）：私有技能作者 Cookie/PAT 读取 + 私有标签泄露。
// 设计依据 task.md AC2：「需有效登录或 PAT，禁用用户拒绝」「作者凭有效身份可读自己的
// 私有内容」「私有化立即从公共数据与收藏移除展示」；docs/03-架构设计.md §4.6 权限矩阵
// 「私有读=作者+持有效 token 的 owner 本人」；router.repoACL 注释「全库只含公开技能」。
//
// 覆盖缺陷（基线 6766a01 实测全红；修复后本文件应全绿）：
//
//	D1 私有技能作者 Cookie 读 /latest 404 —— handleLatest 缺 optionalSession，
//	   Cookie 身份进不了 canRead（PAT 路径经 loadSkill 兜底不受影响）。
//	D2 git 网关任意有效 PAT 可读他人私有库 —— repoACL 只判可见性，
//	   gateway.checkToken 只验证 token 有效、未校验 token 属主=库属主。
//	D3 禁用作者 PAT 仍可读私有内容 —— AdminSetUserDisabled 只清会话不清 token；
//	   loadSkill 的 PAT 兜底与 git 网关都只验 token、不查 disabled。
//	D4 私有标签泄露公共字典 —— GET /api/v1/tags（store.ListTags）全量返回 tags 表，
//	   未按「公开未删除技能」过滤；独占标签暴露私有技能元数据。
//	D5 转私/软删后标签残留公共字典 —— AC2「立即从公共数据移除展示」不成立。
//	D6 私有技能内容进入匿名可读 hub.git —— handlePublish/handleSaveEdit/
//	   handleRollback 无条件 Mirror.UpdateHub，未按可见性过滤。
//
// 每个缺陷一个独立测试函数（AC3：每项独立单测）；httptest 走完整 Router()，
// 属测试策略里的 Go API 集成/e2e 层（docs/testing-policy.md §二）。
// 「契约锁」断言为当前基线已绿、修复后必须保持绿的语义，防止修复过度过滤。
package api

import (
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"skillhub/internal/auth"
)

// ---------------------------------------------------------------- 小工具

// hasString / hasPrefixStr / filterPrefix：本文件专用断言辅助（避免与包内其他测试重名）。
func hasString(ss []string, s string) bool {
	for _, v := range ss {
		if v == s {
			return true
		}
	}
	return false
}

func hasPrefixStr(ss []string, prefix string) bool {
	for _, v := range ss {
		if strings.HasPrefix(v, prefix) {
			return true
		}
	}
	return false
}

func filterPrefix(ss []string, prefix string) []string {
	var out []string
	for _, v := range ss {
		if strings.HasPrefix(v, prefix) {
			out = append(out, v)
		}
	}
	return out
}

// publicTagNames GET /api/v1/tags 并返回标签名列表。
func publicTagNames(t *testing.T, r http.Handler) []string {
	t.Helper()
	w := do(r, http.MethodGet, "/api/v1/tags", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/tags = %d: %s", w.Code, w.Body.String())
	}
	var tags []struct {
		Name string `json:"name"`
	}
	decode(t, w, &tags)
	names := make([]string, 0, len(tags))
	for _, tg := range tags {
		names = append(names, tg.Name)
	}
	return names
}

// gitHubTree 列出裸库 HEAD 的全部文件路径（git ls-tree，路径为 git 正斜杠规范）。
func gitHubTree(t *testing.T, gitDir string) []string {
	t.Helper()
	out, err := exec.Command("git", "--git-dir", gitDir, "ls-tree", "-r", "--name-only", "HEAD").Output()
	if err != nil {
		t.Fatalf("git ls-tree %s: %v", gitDir, err)
	}
	var files []string
	for _, line := range strings.Split(string(out), "\n") {
		if line != "" {
			files = append(files, line)
		}
	}
	return files
}

// publishPrivateSkill 注册 owner-a 并发布 v1.0.0 私有技能 e2e-skill，返回其会话头。
func publishPrivateSkill(t *testing.T, r http.Handler, tags string) map[string]string {
	t.Helper()
	ahdr, _ := register(t, r, "owner-a", "password-123")
	fields := map[string]string{"name": "e2e-skill", "version": "1.0.0", "visibility": "private"}
	if tags != "" {
		fields["tags"] = tags
	}
	if w := publish(t, r, ahdr, makeSkillZip(t), fields); w.Code != http.StatusOK {
		t.Fatalf("publish private = %d: %s", w.Code, w.Body.String())
	}
	return ahdr
}

const privateRefs = "/git/owner-a/e2e-skill.git/info/refs?service=git-upload-pack"

// ---------------------------------------------------------------- D1 作者 Cookie 读私有 /latest

// AC2：作者凭有效身份可读自己的私有内容；docs/02 F9：/latest 是取最新版本号的入口。
// 先红：作者会话 Cookie 当前得到 404（同技能同作者，PAT 却是 200，对照即缺陷证据）。
func TestRedPrivateLatestAuthorSession(t *testing.T) {
	_, r := newTestServer(t)
	ahdr := publishPrivateSkill(t, r, "")

	// 契约锁：匿名一律 404（不暴露存在性）
	if w := do(r, http.MethodGet, "/api/v1/skills/owner-a/e2e-skill/latest", nil, nil); w.Code != http.StatusNotFound {
		t.Fatalf("anonymous private latest = %d, want 404", w.Code)
	}
	// 契约锁：作者 PAT 可读（基线已绿，修复后必须保持）
	tok := createTokenViaAPI(t, r, ahdr, "read-private")
	if w := do(r, http.MethodGet, "/api/v1/skills/owner-a/e2e-skill/latest", nil, bearer(tok)); w.Code != http.StatusOK {
		t.Fatalf("owner PAT latest = %d, want 200: %s", w.Code, w.Body.String())
	}
	// 先红：作者会话 Cookie 读 /latest
	w := do(r, http.MethodGet, "/api/v1/skills/owner-a/e2e-skill/latest", nil, ahdr)
	if w.Code != http.StatusOK {
		t.Fatalf("RED[D1] 作者会话读私有 /latest = %d, want 200（handleLatest 缺 optionalSession，Cookie 身份丢失）: %s",
			w.Code, w.Body.String())
	}
	var latest struct {
		Version string `json:"version"`
	}
	decode(t, w, &latest)
	if latest.Version != "1.0.0" {
		t.Fatalf("owner session latest version = %q, want 1.0.0", latest.Version)
	}
}

// ---------------------------------------------------------------- D2 git 网关跨用户 PAT 读私有库

// docs/03 §4.6：私有读 = 作者 + 持有效 token 的 owner 本人。
// 先红：他人（other-b）的有效 PAT 当前 200 —— 网关只验证 token 有效，不校验属主。
func TestRedGitGatewayCrossUserPATPrivateRepo(t *testing.T) {
	_, r := newTestServer(t)
	ahdr := publishPrivateSkill(t, r, "")
	ownerTok := createTokenViaAPI(t, r, ahdr, "owner-token")

	bhdr, _ := register(t, r, "other-b", "password-123")
	otherTok := createTokenViaAPI(t, r, bhdr, "cross-token")

	// 契约锁：匿名 401
	if w := do(r, http.MethodGet, privateRefs, nil, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous private git refs = %d, want 401", w.Code)
	}
	// 契约锁：owner 本人 PAT 200（修复为属主校验后必须保持）
	if w := do(r, http.MethodGet, privateRefs, nil, bearer(ownerTok)); w.Code != http.StatusOK {
		t.Fatalf("owner PAT private git refs = %d, want 200: %s", w.Code, w.Body.String())
	}
	// 先红：他人 PAT 必须拒绝
	if w := do(r, http.MethodGet, privateRefs, nil, bearer(otherTok)); w.Code != http.StatusUnauthorized {
		t.Fatalf("RED[D2] 他人 PAT 读私有 git 库 = %d, want 401（checkToken 未校验 token 属主）: %s",
			w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------- D3 禁用作者 PAT 仍可读私有

// AC2：需有效登录或 PAT，禁用用户拒绝。AdminSetUserDisabled 清会话不清 token；
// loadSkill PAT 兜底与 git 网关只验 token → 禁用账号的 PAT 仍是活凭据。
func TestRedDisabledAuthorPATPrivateAccess(t *testing.T) {
	srv, r := newTestServer(t)
	hash, _ := auth.HashPassword("admin-pass-1")
	rootUser, err := srv.Store.CreateUser("root", hash)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	if err := srv.Store.AdminSetUserRole(rootUser.ID, "admin"); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	ahdr, code := login(t, r, "root", "admin-pass-1")
	if code != http.StatusOK {
		t.Fatalf("admin login = %d", code)
	}
	ohdr := publishPrivateSkill(t, r, "")
	tok := createTokenViaAPI(t, r, ohdr, "keeper")

	ou, err := srv.Store.GetUserByUsername("owner-a")
	if err != nil {
		t.Fatalf("get owner: %v", err)
	}
	if w := doJSON(r, http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/status", ou.ID),
		map[string]bool{"disabled": true}, ahdr); w.Code != http.StatusOK {
		t.Fatalf("disable owner = %d: %s", w.Code, w.Body.String())
	}

	// 契约锁：禁用作者的会话已清 → 匿名同权 404（基线已绿）
	if w := do(r, http.MethodGet, "/api/v1/skills/owner-a/e2e-skill", nil, ohdr); w.Code != http.StatusNotFound {
		t.Fatalf("disabled session private detail = %d, want 404", w.Code)
	}
	// 先红：禁用作者的 PAT 仍能读 API 私有内容（对无权者一律 404）
	for _, path := range []string{
		"/api/v1/skills/owner-a/e2e-skill",
		"/api/v1/skills/owner-a/e2e-skill/latest",
		"/api/v1/skills/owner-a/e2e-skill/versions",
		"/api/v1/skills/owner-a/e2e-skill/download",
	} {
		if w := do(r, http.MethodGet, path, nil, bearer(tok)); w.Code != http.StatusNotFound {
			t.Errorf("RED[D3] 禁用作者 PAT GET %s = %d, want 404（PAT 兜底未查 disabled）: %s",
				path, w.Code, w.Body.String())
		}
	}
	// 先红：禁用作者的 PAT 仍能过 git 网关（失败一律 401）
	if w := do(r, http.MethodGet, privateRefs, nil, bearer(tok)); w.Code != http.StatusUnauthorized {
		t.Errorf("RED[D3] 禁用作者 PAT 过 git 网关 = %d, want 401: %s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------- D4 私有标签泄露公共字典

// AC2：私有化立即从公共数据移除展示。GET /api/v1/tags 是首页/搜索的公共标签字典，
// 只挂在私有技能上的标签不得出现（暴露私有技能元数据=存在性+画像泄露）。
func TestRedPrivateTagInPublicDictionary(t *testing.T) {
	_, r := newTestServer(t)
	// 契约锁：公开技能标签必须照常可见（防止修复时误伤正常字典）
	phdr, _ := register(t, r, "pub-c", "password-123")
	if w := publish(t, r, phdr, makeSkillZip(t), map[string]string{
		"name": "pub-skill", "version": "1.0.0", "visibility": "public", "tags": "public-tag-ok",
	}); w.Code != http.StatusOK {
		t.Fatalf("publish public = %d: %s", w.Code, w.Body.String())
	}
	// 私有技能：独占标签 + 与公开技能共享的标签
	publishPrivateSkill(t, r, "secret-alpha,public-tag-ok")

	names := publicTagNames(t, r)
	if !hasString(names, "public-tag-ok") {
		t.Fatalf("公开技能标签丢失（契约锁）: %v", names)
	}
	if hasString(names, "secret-alpha") {
		t.Fatalf("RED[D4] 私有技能独占标签泄露进公共字典 /api/v1/tags: %v", names)
	}
}

// ---------------------------------------------------------------- D5 转私/软删后标签残留

// AC2「立即移除」：技能转私有后，若无公开技能再用该标签，必须立即从公共字典消失。
func TestRedTagStaysInDictionaryAfterPrivateFlip(t *testing.T) {
	_, r := newTestServer(t)
	ahdr, _ := register(t, r, "owner-a", "password-123")
	if w := publish(t, r, ahdr, makeSkillZip(t), map[string]string{
		"name": "flip-skill", "version": "1.0.0", "visibility": "public", "tags": "flip-tag",
	}); w.Code != http.StatusOK {
		t.Fatalf("publish = %d: %s", w.Code, w.Body.String())
	}
	if names := publicTagNames(t, r); !hasString(names, "flip-tag") {
		t.Fatalf("前置失败：公开标签应在字典中: %v", names)
	}
	w := doJSON(r, http.MethodPut, "/api/v1/skills/owner-a/flip-skill/metadata",
		map[string]any{"visibility": "private", "tags": []string{"flip-tag"}}, ahdr)
	if w.Code != http.StatusOK {
		t.Fatalf("flip to private = %d: %s", w.Code, w.Body.String())
	}
	// 显式保留 tags：断言翻转后作者侧仍持有 flip-tag，杜绝借助「清空 tags」副作用误绿
	var flipped struct {
		Tags []string `json:"tags"`
	}
	decode(t, w, &flipped)
	if !hasString(flipped.Tags, "flip-tag") {
		t.Fatalf("转私后作者侧 flip-tag 应保留（验证未借助清空 tags 副作用）, got %v", flipped.Tags)
	}
	if names := publicTagNames(t, r); hasString(names, "flip-tag") {
		t.Fatalf("RED[D5] 技能转私有后标签仍留在公共字典: %v", names)
	}
}

// 软删后独占标签应从公共字典消失（公共数据只反映公开未删除技能）。
func TestRedTagStaysInDictionaryAfterDelete(t *testing.T) {
	_, r := newTestServer(t)
	ahdr, _ := register(t, r, "owner-a", "password-123")
	if w := publish(t, r, ahdr, makeSkillZip(t), map[string]string{
		"name": "gone-skill", "version": "1.0.0", "visibility": "public", "tags": "gone-tag",
	}); w.Code != http.StatusOK {
		t.Fatalf("publish = %d: %s", w.Code, w.Body.String())
	}
	if names := publicTagNames(t, r); !hasString(names, "gone-tag") {
		t.Fatalf("前置失败：公开标签应在字典中: %v", names)
	}
	if w := doJSON(r, http.MethodDelete, "/api/v1/skills/owner-a/gone-skill", nil, ahdr); w.Code != http.StatusOK {
		t.Fatalf("delete skill = %d: %s", w.Code, w.Body.String())
	}
	if names := publicTagNames(t, r); hasString(names, "gone-tag") {
		t.Fatalf("RED[D5] 技能软删后独占标签仍留在公共字典: %v", names)
	}
}

// ---------------------------------------------------------------- D6 私有内容进匿名 hub.git

// docs/03 §4.3 / router.repoACL 注释：hub.git 全库只含公开技能、匿名可读。
// 先红：私有技能发布后被无条件 Mirror.UpdateHub，匿名 clone hub.git 即可得其全文。
func TestRedHubGitContainsPrivateSkill(t *testing.T) {
	srv, r := newTestServer(t)
	publishPrivateSkill(t, r, "")
	phdr, _ := register(t, r, "pub-c", "password-123")
	if w := publish(t, r, phdr, makeSkillZip(t), map[string]string{
		"name": "pub-skill", "version": "1.0.0", "visibility": "public",
	}); w.Code != http.StatusOK {
		t.Fatalf("publish public = %d: %s", w.Code, w.Body.String())
	}

	// 契约锁：hub.git 匿名 fetch 保持可用（公开全库语义不变）
	if w := do(r, http.MethodGet, "/git/hub.git/info/refs?service=git-upload-pack", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("anonymous hub refs = %d, want 200", w.Code)
	}
	files := gitHubTree(t, filepath.Join(srv.ReposDir, "hub.git"))
	// 契约锁：公开技能必须在库
	if !hasPrefixStr(files, "skills/pub-c/pub-skill/") {
		t.Fatalf("hub.git 缺公开技能（契约锁）: %v", files)
	}
	// 先红：私有技能文件不得出现在 hub.git
	if leaked := filterPrefix(files, "skills/owner-a/e2e-skill/"); len(leaked) > 0 {
		t.Fatalf("RED[D6] 私有技能内容泄露进匿名可读 hub.git（%d 个文件）: %v", len(leaked), leaked)
	}
}
