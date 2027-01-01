// Package api 的集成/e2e 测试：httptest 起完整 Router()，覆盖认证、PAT、
// 技能发布→列表→详情→下载全流程、可见性、管理后台权限与限流。
// 另含 router.go 纯函数 hasExt/splitRepoRel 的表驱动测试。
package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"skillhub/internal/auth"
	"skillhub/internal/gitx"
	"skillhub/internal/store"
)

const sessionCookieName = "skillhub_sid"
const goodSKILLMD = `---
name: e2e-skill
description: e2e 测试技能包，用于发布下载全流程
---

# E2E Skill

正文。
`

// ---------------------------------------------------------------- 测试环境搭建

func newTestServer(t *testing.T) (*Server, *gin.Engine) {
	t.Helper()
	return newTestServerWithLimiter(t, 1000000, 1000000)
}

func newTestServerWithLimiter(t *testing.T, perMinute float64, burst int) (*Server, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dataDir := filepath.Join(t.TempDir(), "data")
	s, err := store.Open(dataDir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	mirror, err := gitx.NewMirror(filepath.Join(dataDir, "repos"))
	if err != nil {
		t.Fatalf("gitx.NewMirror: %v", err)
	}
	srv := &Server{
		Store:      s,
		Mirror:     mirror,
		ReposDir:   filepath.Join(dataDir, "repos"),
		DataDir:    dataDir,
		IPSalt:     "test-ipsalt",
		LimitLogin: NewLimiter(perMinute, burst),
	}
	return srv, srv.Router()
}

func do(r http.Handler, method, path string, body io.Reader, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func doJSON(r http.Handler, method, path string, payload any, hdr map[string]string) *httptest.ResponseRecorder {
	var body io.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		body = bytes.NewReader(b)
	}
	// 克隆调用方 map：此前直接引用会话头 map 并写入 "Content-Type"，
	// 会污染调用方复用的 map，导致后续 multipart 上传被 JSON Content-Type 覆盖。
	h := map[string]string{}
	for k, v := range hdr {
		h[k] = v
	}
	if _, ok := h["Content-Type"]; !ok && payload != nil {
		h["Content-Type"] = "application/json"
	}
	return do(r, method, path, body, h)
}

func sessionHdr(w *httptest.ResponseRecorder) map[string]string {
	for _, ck := range w.Result().Cookies() {
		if ck.Name == sessionCookieName && ck.Value != "" {
			return map[string]string{"Cookie": ck.Name + "=" + ck.Value}
		}
	}
	return nil
}

// register 注册并返回会话头。
func register(t *testing.T, r http.Handler, username, password string) (map[string]string, int) {
	t.Helper()
	w := doJSON(r, http.MethodPost, "/api/v1/auth/register",
		map[string]string{"username": username, "password": password}, nil)
	if w.Code != http.StatusOK {
		return nil, w.Code
	}
	return sessionHdr(w), w.Code
}

func login(t *testing.T, r http.Handler, username, password string) (map[string]string, int) {
	t.Helper()
	w := doJSON(r, http.MethodPost, "/api/v1/auth/login",
		map[string]string{"username": username, "password": password}, nil)
	return sessionHdr(w), w.Code
}

func createTokenViaAPI(t *testing.T, r http.Handler, hdr map[string]string, name string) string {
	t.Helper()
	w := doJSON(r, http.MethodPost, "/api/v1/tokens", map[string]string{"name": name}, hdr)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /tokens = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Token == "" {
		t.Fatalf("token response bad: %q err=%v", w.Body.String(), err)
	}
	return resp.Token
}

func bearer(tok string) map[string]string { return map[string]string{"Authorization": "Bearer " + tok} }

// makeSkillZip 构造合法技能 zip。
func makeSkillZip(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(goodSKILLMD)); err != nil {
		t.Fatal(err)
	}
	w2, _ := zw.Create("scripts/run.sh")
	w2.Write([]byte("#!/bin/sh\necho e2e\n"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// publish 通过 multipart 上传发布技能，返回响应 recorder。
func publish(t *testing.T, r http.Handler, hdr map[string]string, zipBytes []byte, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("package", "skill.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(zipBytes); err != nil {
		t.Fatal(err)
	}
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	h := map[string]string{"Content-Type": mw.FormDataContentType()}
	for k, v := range hdr {
		h[k] = v
	}
	return do(r, http.MethodPost, "/api/v1/skills", &buf, h)
}

func decode(t *testing.T, w *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
		t.Fatalf("bad JSON %q: %v", w.Body.String(), err)
	}
}

// ---------------------------------------------------------------- 基础

func TestHealthz(t *testing.T) {
	_, r := newTestServer(t)
	w := do(r, http.MethodGet, "/api/v1/healthz", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("healthz = %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]string
	decode(t, w, &resp)
	if resp["status"] != "ok" {
		t.Fatalf("status = %q, want ok", resp["status"])
	}
}

// ---------------------------------------------------------------- 认证流程

func TestRegisterLoginMeFlow(t *testing.T) {
	_, r := newTestServer(t)

	// 注册校验：坏用户名 / 弱密码
	w := doJSON(r, http.MethodPost, "/api/v1/auth/register",
		map[string]string{"username": "Bad Name!", "password": "longenough1"}, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad username = %d, want 400: %s", w.Code, w.Body.String())
	}
	w = doJSON(r, http.MethodPost, "/api/v1/auth/register",
		map[string]string{"username": "alice", "password": "short"}, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("weak password = %d, want 400", w.Code)
	}

	_, code := register(t, r, "alice", "password-123")
	if code != http.StatusOK {
		t.Fatalf("register = %d: %s", code, w.Body.String())
	}
	// 重复注册 409
	if _, code := register(t, r, "alice", "password-456"); code != http.StatusConflict {
		t.Fatalf("duplicate register = %d, want 409", code)
	}

	// 错误密码 401，且响应与「用户不存在」一致（不泄露存在性）
	w = doJSON(r, http.MethodPost, "/api/v1/auth/login",
		map[string]string{"username": "alice", "password": "wrong-password"}, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password login = %d, want 401", w.Code)
	}
	bodyWrong := w.Body.String()
	w = doJSON(r, http.MethodPost, "/api/v1/auth/login",
		map[string]string{"username": "ghost-user", "password": "whatever-123"}, nil)
	if w.Code != http.StatusUnauthorized || w.Body.String() != bodyWrong {
		t.Fatalf("unknown user login = %d %q, want same 401 body %q", w.Code, w.Body.String(), bodyWrong)
	}

	// 正确登录 → cookie → /auth/me
	lhdr, code := login(t, r, "alice", "password-123")
	if code != http.StatusOK || lhdr == nil {
		t.Fatalf("login = %d, cookie=%v", code, lhdr)
	}
	w = do(r, http.MethodGet, "/api/v1/auth/me", nil, lhdr)
	if w.Code != http.StatusOK {
		t.Fatalf("me = %d: %s", w.Code, w.Body.String())
	}
	var me struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	decode(t, w, &me)
	// 注册一律普通 user：空库首个注册用户也不再自动成为 admin（AC1）
	if me.Username != "alice" || me.Role != "user" || me.ID == 0 {
		t.Fatalf("me mismatch: %+v", me)
	}
	// 未配置环境管理员的空库：首注册用户访问管理接口必须 403
	if w := do(r, http.MethodGet, "/api/v1/admin/stats", nil, lhdr); w.Code != http.StatusForbidden {
		t.Fatalf("first registered user admin/stats = %d, want 403: %s", w.Code, w.Body.String())
	}

	// 无凭据 /auth/me → 401
	if w = do(r, http.MethodGet, "/api/v1/auth/me", nil, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("me without auth = %d, want 401", w.Code)
	}

	// 登出后会话失效
	if w = doJSON(r, http.MethodPost, "/api/v1/auth/logout", nil, lhdr); w.Code != http.StatusOK {
		t.Fatalf("logout = %d", w.Code)
	}
	if w = do(r, http.MethodGet, "/api/v1/auth/me", nil, lhdr); w.Code != http.StatusUnauthorized {
		t.Fatalf("me after logout = %d, want 401", w.Code)
	}
}

// 写接口无凭据一律 401。
func TestWriteEndpointsRequireAuth(t *testing.T) {
	_, r := newTestServer(t)
	cases := []struct {
		method, path string
		body         io.Reader
	}{
		{http.MethodPost, "/api/v1/skills", strings.NewReader("x")},
		{http.MethodPut, "/api/v1/skills/a/b/metadata", strings.NewReader("{}")},
		{http.MethodPost, "/api/v1/skills/a/b/versions", strings.NewReader("x")},
		{http.MethodDelete, "/api/v1/skills/a/b", nil},
		{http.MethodGet, "/api/v1/my/skills", nil},
		{http.MethodPost, "/api/v1/tokens", strings.NewReader("{}")},
		{http.MethodGet, "/api/v1/tokens", nil},
		{http.MethodDelete, "/api/v1/tokens/1", nil},
		{http.MethodGet, "/api/v1/admin/stats", nil},
	}
	for _, tc := range cases {
		w := do(r, tc.method, tc.path, tc.body, nil)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without auth = %d, want 401: %s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
}

// PAT 流程：登录→建令牌→Bearer 调鉴权接口→吊销→失效。
func TestPATAuthFlow(t *testing.T) {
	_, r := newTestServer(t)
	hdr, _ := register(t, r, "patuser", "password-123")

	tok := createTokenViaAPI(t, r, hdr, "ci")

	// Bearer PAT 访问鉴权接口
	w := do(r, http.MethodGet, "/api/v1/my/skills", nil, bearer(tok))
	if w.Code != http.StatusOK {
		t.Fatalf("my/skills with PAT = %d: %s", w.Code, w.Body.String())
	}

	// 令牌列表
	w = do(r, http.MethodGet, "/api/v1/tokens", nil, bearer(tok))
	var toks []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	decode(t, w, &toks)
	if len(toks) != 1 || toks[0].Name != "ci" {
		t.Fatalf("tokens = %+v", toks)
	}

	// 吊销后再用 Bearer → 401
	w = do(r, http.MethodDelete, fmt.Sprintf("/api/v1/tokens/%d", toks[0].ID), nil, bearer(tok))
	if w.Code != http.StatusOK {
		t.Fatalf("revoke = %d: %s", w.Code, w.Body.String())
	}
	if w = do(r, http.MethodGet, "/api/v1/my/skills", nil, bearer(tok)); w.Code != http.StatusUnauthorized {
		t.Fatalf("my/skills with revoked PAT = %d, want 401", w.Code)
	}
}

// ---------------------------------------------------------------- 发布→列表→详情→下载 全流程

func TestPublishListDetailDownloadFlow(t *testing.T) {
	_, r := newTestServer(t)
	hdr, _ := register(t, r, "publisher", "password-123")
	zipBytes := makeSkillZip(t)

	// 发布
	w := publish(t, r, hdr, zipBytes, map[string]string{
		"name": "e2e-skill", "version": "1.0.0", "visibility": "public",
		"tags": "Go,E2E", "category": "dev", "changelog": "first!",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("publish = %d: %s", w.Code, w.Body.String())
	}
	var pub struct {
		Skill struct {
			Name          string   `json:"name"`
			Owner         string   `json:"owner"`
			LatestVersion string   `json:"latest_version"`
			CategorySlug  string   `json:"category_slug"`
			Tags          []string `json:"tags"`
		} `json:"skill"`
		Warnings []string `json:"warnings"`
	}
	decode(t, w, &pub)
	if pub.Skill.Name != "e2e-skill" || pub.Skill.Owner != "publisher" || pub.Skill.LatestVersion != "1.0.0" {
		t.Fatalf("published skill mismatch: %+v", pub.Skill)
	}
	if pub.Skill.CategorySlug != "dev" || len(pub.Skill.Tags) != 2 {
		t.Fatalf("category/tags mismatch: %+v", pub.Skill)
	}
	if len(pub.Warnings) > 0 {
		t.Logf("publish warnings (git mirror): %v", pub.Warnings) // git 缺失时仅告警
	}

	// 列表可见
	w = do(r, http.MethodGet, "/api/v1/skills?query=e2e", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list = %d", w.Code)
	}
	var list struct {
		Items []struct {
			Name  string `json:"name"`
			Owner string `json:"owner"`
		} `json:"items"`
		Total int64 `json:"total"`
	}
	decode(t, w, &list)
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].Name != "e2e-skill" {
		t.Fatalf("list mismatch: total=%d items=%+v", list.Total, list.Items)
	}

	// 详情
	w = do(r, http.MethodGet, "/api/v1/skills/publisher/e2e-skill", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("detail = %d: %s", w.Code, w.Body.String())
	}
	var detail map[string]any
	decode(t, w, &detail)
	if detail["latest_version"] != "1.0.0" {
		t.Fatalf("detail latest = %v", detail["latest_version"])
	}

	// 版本列表
	w = do(r, http.MethodGet, "/api/v1/skills/publisher/e2e-skill/versions", nil, nil)
	var vers []map[string]any
	decode(t, w, &vers)
	if len(vers) != 1 || vers[0]["version"] != "1.0.0" {
		t.Fatalf("versions = %+v", vers)
	}

	// latest 元信息
	w = do(r, http.MethodGet, "/api/v1/skills/publisher/e2e-skill/latest", nil, nil)
	var latest struct {
		Version string `json:"version"`
		SHA256  string `json:"sha256"`
	}
	decode(t, w, &latest)
	if latest.Version != "1.0.0" || len(latest.SHA256) != 64 {
		t.Fatalf("latest = %+v", latest)
	}

	// 下载 zip：字节与上传内容一致
	w = do(r, http.MethodGet, "/api/v1/skills/publisher/e2e-skill/download", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("download zip = %d: %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/zip" {
		t.Errorf("download zip content-type = %q, want application/zip", ct)
	}
	if !bytes.Equal(w.Body.Bytes(), zipBytes) {
		t.Errorf("downloaded zip differs from uploaded (%d vs %d bytes)", w.Body.Len(), len(zipBytes))
	}

	// 下载 tgz：gzip 魔数
	w = do(r, http.MethodGet, "/api/v1/skills/publisher/e2e-skill/download?format=tgz", nil, nil)
	if w.Code != http.StatusOK || w.Body.Len() < 2 || w.Body.Bytes()[0] != 0x1f || w.Body.Bytes()[1] != 0x8b {
		t.Fatalf("download tgz = %d len=%d, want gzip stream", w.Code, w.Body.Len())
	}

	// 文件列表 + raw
	w = do(r, http.MethodGet, "/api/v1/skills/publisher/e2e-skill/files", nil, nil)
	var files []map[string]any
	decode(t, w, &files)
	if len(files) != 2 {
		t.Fatalf("files = %+v", files)
	}
	w = do(r, http.MethodGet, "/api/v1/skills/publisher/e2e-skill/raw/SKILL.md", nil, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "# E2E Skill") {
		t.Fatalf("raw SKILL.md = %d %q", w.Code, w.Body.String())
	}

	// 统计（下载已计数 1 次：web 来源）
	w = do(r, http.MethodGet, "/api/v1/skills/publisher/e2e-skill/stats", nil, nil)
	var stats struct {
		Total int64 `json:"total"`
	}
	decode(t, w, &stats)
	if stats.Total != 1 {
		t.Fatalf("stats total = %d, want 1", stats.Total)
	}

	// 不存在技能 → 404
	if w = do(r, http.MethodGet, "/api/v1/skills/publisher/no-such", nil, nil); w.Code != http.StatusNotFound {
		t.Fatalf("missing skill = %d, want 404", w.Code)
	}
}

// 追加版本：latest 前移、默认下载新版本、显式版本仍可下旧包。
func TestPublishSecondVersion(t *testing.T) {
	_, r := newTestServer(t)
	hdr, _ := register(t, r, "v2user", "password-123")
	v1 := makeSkillZip(t)
	if w := publish(t, r, hdr, v1, map[string]string{"name": "e2e-skill", "version": "1.0.0"}); w.Code != http.StatusOK {
		t.Fatalf("publish v1 = %d: %s", w.Code, w.Body.String())
	}
	// v2 内容不同（改 SKILL.md 内容）
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fw, _ := zw.Create("SKILL.md")
	fw.Write([]byte(strings.Replace(goodSKILLMD, "# E2E Skill", "# E2E Skill v2", 1)))
	zw.Close()
	v2 := buf.Bytes()
	if w := publish(t, r, hdr, v2, map[string]string{"name": "e2e-skill", "version": "1.1.0"}); w.Code != http.StatusOK {
		t.Fatalf("publish v2 = %d: %s", w.Code, w.Body.String())
	}
	// 版本号重复 → 409
	if w := publish(t, r, hdr, v2, map[string]string{"name": "e2e-skill", "version": "1.1.0"}); w.Code != http.StatusConflict {
		t.Fatalf("duplicate version = %d, want 409", w.Code)
	}

	// 默认下载 = 最新版本（内容等于 v2）
	w := do(r, http.MethodGet, "/api/v1/skills/v2user/e2e-skill/download", nil, nil)
	if !bytes.Equal(w.Body.Bytes(), v2) {
		t.Fatal("default download is not latest version")
	}
	// 指定旧版本
	w = do(r, http.MethodGet, "/api/v1/skills/v2user/e2e-skill/download?version=1.0.0", nil, nil)
	if !bytes.Equal(w.Body.Bytes(), v1) {
		t.Fatal("version=1.0.0 download is not v1 content")
	}
	// 不存在版本 → 404
	if w = do(r, http.MethodGet, "/api/v1/skills/v2user/e2e-skill/download?version=9.9.9", nil, nil); w.Code != http.StatusNotFound {
		t.Fatalf("missing version download = %d, want 404", w.Code)
	}

	// 坏包发布 → 400 invalid_package
	bad := []byte("definitely not a zip")
	if w := publish(t, r, hdr, bad, map[string]string{"name": "badpkg"}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad package publish = %d, want 400", w.Code)
	}
}

// 私有技能：匿名/他人 404，作者（会话或 PAT）可读。
func TestPrivateSkillVisibility(t *testing.T) {
	_, r := newTestServer(t)
	ahdr, _ := register(t, r, "owner-a", "password-123")
	_, _ = register(t, r, "other-b", "password-123")
	if w := publish(t, r, ahdr, makeSkillZip(t), map[string]string{"name": "e2e-skill", "version": "1.0.0", "visibility": "private"}); w.Code != http.StatusOK {
		t.Fatalf("publish private = %d: %s", w.Code, w.Body.String())
	}

	// 匿名
	if w := do(r, http.MethodGet, "/api/v1/skills/owner-a/e2e-skill", nil, nil); w.Code != http.StatusNotFound {
		t.Fatalf("anonymous private detail = %d, want 404", w.Code)
	}
	// 公开目录不可见
	w := do(r, http.MethodGet, "/api/v1/skills", nil, nil)
	var list struct {
		Total int64 `json:"total"`
	}
	decode(t, w, &list)
	if list.Total != 0 {
		t.Fatalf("private skill leaked into public list: total=%d", list.Total)
	}
	// 他人登录
	bhdr, _ := login(t, r, "other-b", "password-123")
	if w = do(r, http.MethodGet, "/api/v1/skills/owner-a/e2e-skill", nil, bhdr); w.Code != http.StatusNotFound {
		t.Fatalf("other user private detail = %d, want 404", w.Code)
	}
	// 作者会话
	if w = do(r, http.MethodGet, "/api/v1/skills/owner-a/e2e-skill", nil, ahdr); w.Code != http.StatusOK {
		t.Fatalf("owner private detail = %d, want 200", w.Code)
	}
	// 作者 PAT
	tok := createTokenViaAPI(t, r, ahdr, "read-private")
	if w = do(r, http.MethodGet, "/api/v1/skills/owner-a/e2e-skill", nil, bearer(tok)); w.Code != http.StatusOK {
		t.Fatalf("owner PAT private detail = %d, want 200", w.Code)
	}
	// 下载同样受限
	if w = do(r, http.MethodGet, "/api/v1/skills/owner-a/e2e-skill/download", nil, nil); w.Code != http.StatusNotFound {
		t.Fatalf("anonymous private download = %d, want 404", w.Code)
	}
}

// ---------------------------------------------------------------- 管理后台

// admin 用 store 直接造并显式授权（注册不再自动 admin），再经登录获取会话。
func TestAdminAccessControl(t *testing.T) {
	srv, r := newTestServer(t)
	hash, _ := auth.HashPassword("admin-pass-1")
	root, err := srv.Store.CreateUser("root", hash)
	if err != nil {
		t.Fatalf("create admin via store: %v", err)
	}
	if err := srv.Store.AdminSetUserRole(root.ID, "admin"); err != nil {
		t.Fatalf("promote root: %v", err)
	}
	uhdr, _ := register(t, r, "plainuser", "password-123")

	// 非 admin 访问 admin 接口 → 403
	for _, path := range []string{"/api/v1/admin/stats", "/api/v1/admin/users", "/api/v1/admin/skills"} {
		if w := do(r, http.MethodGet, path, nil, uhdr); w.Code != http.StatusForbidden {
			t.Errorf("GET %s as user = %d, want 403", path, w.Code)
		}
	}
	// 无凭据 → 401
	if w := do(r, http.MethodGet, "/api/v1/admin/stats", nil, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("admin/stats without auth = %d, want 401", w.Code)
	}

	// admin 登录并访问
	ahdr, code := login(t, r, "root", "admin-pass-1")
	if code != http.StatusOK {
		t.Fatalf("admin login = %d", code)
	}
	w := do(r, http.MethodGet, "/api/v1/admin/stats", nil, ahdr)
	if w.Code != http.StatusOK {
		t.Fatalf("admin stats = %d: %s", w.Code, w.Body.String())
	}
	var stats struct {
		Users  int64 `json:"users"`
		Admins int64 `json:"admins"`
	}
	decode(t, w, &stats)
	if stats.Users != 2 || stats.Admins != 1 {
		t.Fatalf("admin stats = %+v", stats)
	}

	// 用户列表
	w = do(r, http.MethodGet, "/api/v1/admin/users", nil, ahdr)
	var users []map[string]any
	decode(t, w, &users)
	if len(users) != 2 {
		t.Fatalf("admin users = %d, want 2", len(users))
	}

	// 升级 plainuser 为 admin（拿到其 id），再降级；保护逻辑：不能改自己
	var plainID int64
	for _, u := range users {
		if u["username"] == "plainuser" {
			plainID = int64(u["id"].(float64))
		}
	}
	if plainID == 0 {
		t.Fatal("plainuser not found in admin list")
	}
	w = doJSON(r, http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/role", plainID), map[string]string{"role": "admin"}, ahdr)
	if w.Code != http.StatusOK {
		t.Fatalf("set role admin = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(r, http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/role", plainID), map[string]string{"role": "user"}, ahdr)
	if w.Code != http.StatusOK {
		t.Fatalf("set role user = %d", w.Code)
	}
	// 非法 role → 400
	w = doJSON(r, http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/role", plainID), map[string]string{"role": "superuser"}, ahdr)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad role = %d, want 400", w.Code)
	}

	// 禁用 → 会话立即失效、登录 403 account_disabled
	w = doJSON(r, http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/status", plainID), map[string]bool{"disabled": true}, ahdr)
	if w.Code != http.StatusOK {
		t.Fatalf("disable = %d: %s", w.Code, w.Body.String())
	}
	if w = do(r, http.MethodGet, "/api/v1/my/skills", nil, uhdr); w.Code != http.StatusUnauthorized {
		t.Fatalf("session after disable = %d, want 401", w.Code)
	}
	if _, code := login(t, r, "plainuser", "password-123"); code != http.StatusForbidden {
		t.Fatalf("disabled login = %d, want 403", code)
	}
	// 解禁后恢复
	w = doJSON(r, http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/status", plainID), map[string]bool{"disabled": false}, ahdr)
	if w.Code != http.StatusOK {
		t.Fatalf("enable = %d", w.Code)
	}
	if _, code := login(t, r, "plainuser", "password-123"); code != http.StatusOK {
		t.Fatalf("reenabled login = %d, want 200", code)
	}

	// 删除用户（须回填用户名确认）→ 登录变 401（不存在）
	w = doJSON(r, http.MethodDelete, fmt.Sprintf("/api/v1/admin/users/%d", plainID), map[string]string{"confirm": "plainuser"}, ahdr)
	if w.Code != http.StatusOK {
		t.Fatalf("delete user = %d: %s", w.Code, w.Body.String())
	}
	if _, code := login(t, r, "plainuser", "password-123"); code != http.StatusUnauthorized {
		t.Fatalf("deleted user login = %d, want 401", code)
	}
}

// ---------------------------------------------------------------- 限流（登录/注册入口）

func TestLoginRateLimited(t *testing.T) {
	// burst=3：注册 1 次 + 2 次错误登录打满，第 3 次登录必须 429
	_, r := newTestServerWithLimiter(t, 60, 3)
	if _, code := register(t, r, "ratelimit", "password-123"); code != http.StatusOK {
		t.Fatalf("register = %d", code)
	}
	for i := 0; i < 2; i++ {
		w := doJSON(r, http.MethodPost, "/api/v1/auth/login",
			map[string]string{"username": "ratelimit", "password": "wrong-password"}, nil)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("wrong login #%d = %d, want 401", i+1, w.Code)
		}
	}
	w := doJSON(r, http.MethodPost, "/api/v1/auth/login",
		map[string]string{"username": "ratelimit", "password": "password-123"}, nil)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("login after burst = %d, want 429", w.Code)
	}
}

// ---------------------------------------------------------------- router.go 纯函数（表驱动）

func TestHasExt(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/index.html", true},
		{"/assets/app.css", true},
		{"/a/b/c.md", true},
		{"/dot.end/", true},
		{"/", false},
		{"/api/v1/skills", false},
		{"/noext", false},
		{"/1234567890", false}, // 10 个非点字符
		{"/1234567890.x", true},
		{"/a.b2345678901", false}, // 点距末尾超过 10 字符窗口（i >= len-10）
		{"", false},
	}
	for _, tc := range cases {
		if got := hasExt(tc.path); got != tc.want {
			t.Errorf("hasExt(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestSplitRepoRel(t *testing.T) {
	cases := []struct {
		rel          string
		owner, skill string
		ok           bool
	}{
		{"alice/my-skill.git", "alice", "my-skill", true},
		{"alice/skill", "alice", "skill", true}, // 后缀 .git 可省
		{"alice/nested/name.git", "alice", "nested/name", true},
		{"hub.git", "", "", false}, // 无斜杠（repoACL 在外层特判）
		{"noslash", "", "", false},
		{"", "", "", false},
		{".git", "", "", false}, // 剥后缀后为空
	}
	for _, tc := range cases {
		owner, skill, ok := splitRepoRel(tc.rel)
		if owner != tc.owner || skill != tc.skill || ok != tc.ok {
			t.Errorf("splitRepoRel(%q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.rel, owner, skill, ok, tc.owner, tc.skill, tc.ok)
		}
	}
}

// ---------------------------------------------------------------- 唯一环境管理员（AC1/AC2）

// promoteToAdmin 显式提权（测试辅助）：注册路径不再自动授予管理员。
func promoteToAdmin(t *testing.T, srv *Server, username string) {
	t.Helper()
	u, err := srv.Store.GetUserByUsername(username)
	if err != nil {
		t.Fatalf("GetUserByUsername(%s): %v", username, err)
	}
	if err := srv.Store.AdminSetUserRole(u.ID, "admin"); err != nil {
		t.Fatalf("AdminSetUserRole(%s): %v", username, err)
	}
}

// AC1：未配置环境管理员的新库，无论首注册还是并发注册都只产生普通 user；
// 任何注册用户访问管理接口一律 403，库中不存在管理员。
func TestRegisterConcurrentOnlyUsersNoPrivilege(t *testing.T) {
	srv, r := newTestServer(t)

	type regRes struct {
		username string
		code     int
		role     string
		hdr      map[string]string
		err      error
	}
	const n = 8
	results := make(chan regRes, n+1)
	var wg sync.WaitGroup
	names := []string{"admin"}
	for i := 0; i < n; i++ {
		names = append(names, fmt.Sprintf("concur-%02d", i))
	}
	for _, name := range names {
		name := name
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := doJSON(r, http.MethodPost, "/api/v1/auth/register",
				map[string]string{"username": name, "password": "RegPass!123"}, nil)
			res := regRes{username: name, code: w.Code}
			if w.Code == http.StatusOK {
				var body struct {
					Role string `json:"role"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
					res.err = err
				}
				res.role = body.Role
				res.hdr = sessionHdr(w)
			}
			results <- res
		}()
	}
	wg.Wait()
	close(results)

	okCount := 0
	for res := range results {
		if res.err != nil {
			t.Fatalf("decode register %s: %v", res.username, res.err)
		}
		if res.code != http.StatusOK {
			t.Fatalf("register %s = %d, want 200", res.username, res.code)
		}
		if res.role != "user" {
			t.Fatalf("register %s role = %q, want user", res.username, res.role)
		}
		if res.hdr == nil {
			t.Fatalf("register %s missing session cookie", res.username)
		}
		okCount++
	}
	if okCount != n+1 {
		t.Fatalf("registered %d users, want %d", okCount, n+1)
	}
	// 逐个校验：会话身份为 user，管理接口 403
	for _, name := range names {
		hdr, code := login(t, r, name, "RegPass!123")
		if code != http.StatusOK || hdr == nil {
			t.Fatalf("login %s = %d", name, code)
		}
		w := do(r, http.MethodGet, "/api/v1/auth/me", nil, hdr)
		var me struct {
			Role string `json:"role"`
		}
		decode(t, w, &me)
		if me.Role != "user" {
			t.Fatalf("%s /auth/me role = %q, want user", name, me.Role)
		}
		for _, p := range []string{"/api/v1/admin/stats", "/api/v1/admin/users", "/api/v1/admin/skills"} {
			if w := do(r, http.MethodGet, p, nil, hdr); w.Code != http.StatusForbidden {
				t.Fatalf("%s GET %s = %d, want 403", name, p, w.Code)
			}
		}
	}
	var admins, users int64
	if err := srv.Store.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE role='admin'`).Scan(&admins); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE role='user'`).Scan(&users); err != nil {
		t.Fatal(err)
	}
	if admins != 0 || users != n+1 {
		t.Fatalf("DB admins=%d users=%d, want admins=0 users=%d", admins, users, n+1)
	}
}

// AC1/AC2：启动同步在监听前创建指定管理员，配置的用户名不可被注册抢注；
// 真实管理员登录可用管理接口，普通用户 API 403、匿名 401。
func TestBootstrapAdminStartupSyncAndSquatProtection(t *testing.T) {
	srv, r := newTestServer(t)
	// 模拟服务启动（监听前）：按环境收敛唯一管理员
	act, err := srv.Store.EnsureBootstrapAdmin("admin", "RootInit!123", auth.HashPassword, auth.VerifyPassword)
	if err != nil || act != "created" {
		t.Fatalf("EnsureBootstrapAdmin: act=%q err=%v", act, err)
	}
	// 抢注配置管理员用户名必须 409（已被启动同步占用）
	if w := doJSON(r, http.MethodPost, "/api/v1/auth/register",
		map[string]string{"username": "admin", "password": "SquatPass!999"}, nil); w.Code != http.StatusConflict {
		t.Fatalf("register configured admin username = %d, want 409: %s", w.Code, w.Body.String())
	}
	// 普通用户注册成功但仍为 user
	uhdr, code := register(t, r, "alice", "AlicePass!123")
	if code != http.StatusOK || uhdr == nil {
		t.Fatalf("register alice = %d", code)
	}
	w := do(r, http.MethodGet, "/api/v1/auth/me", nil, uhdr)
	var me struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	decode(t, w, &me)
	if me.Role != "user" {
		t.Fatalf("alice role = %q, want user", me.Role)
	}
	if w := do(r, http.MethodGet, "/api/v1/admin/stats", nil, uhdr); w.Code != http.StatusForbidden {
		t.Fatalf("alice admin/stats = %d, want 403", w.Code)
	}
	if w := do(r, http.MethodGet, "/api/v1/admin/stats", nil, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous admin/stats = %d, want 401", w.Code)
	}
	// 环境管理员登录后可访问管理接口
	ahdr, code := login(t, r, "admin", "RootInit!123")
	if code != http.StatusOK || ahdr == nil {
		t.Fatalf("admin login = %d", code)
	}
	w = do(r, http.MethodGet, "/api/v1/admin/stats", nil, ahdr)
	if w.Code != http.StatusOK {
		t.Fatalf("admin stats = %d: %s", w.Code, w.Body.String())
	}
	var stats struct {
		Users  int64 `json:"users"`
		Admins int64 `json:"admins"`
	}
	decode(t, w, &stats)
	if stats.Users != 2 || stats.Admins != 1 {
		t.Fatalf("stats = %+v, want users=2 admins=1", stats)
	}
}

// AC2：重启同步时旧管理员降级且数据保留、其会话与 PAT 失效；指定管理员凭据轮换
// 撤销旧会话与 PAT；再次重启幂等不误撤销；更换环境管理员用户名继续收敛。
func TestBootstrapAdminDemotesOldAdminsRevokesCredentials(t *testing.T) {
	srv, r := newTestServer(t)
	if act, err := srv.Store.EnsureBootstrapAdmin("admin", "RootOne!123", auth.HashPassword, auth.VerifyPassword); err != nil || act != "created" {
		t.Fatalf("initial bootstrap: act=%q err=%v", act, err)
	}
	adminHdr, code := login(t, r, "admin", "RootOne!123")
	if code != http.StatusOK || adminHdr == nil {
		t.Fatalf("admin login = %d", code)
	}
	adminPat := createTokenViaAPI(t, r, adminHdr, "root-pat")
	if w := publish(t, r, adminHdr, makeSkillZip(t), map[string]string{
		"name": "root-skill", "version": "1.0.0", "visibility": "public", "category": "dev",
	}); w.Code != http.StatusOK {
		t.Fatalf("publish root-skill = %d: %s", w.Code, w.Body.String())
	}

	legacyHdr, code := register(t, r, "legacy", "LegacyPass!123")
	if code != http.StatusOK || legacyHdr == nil {
		t.Fatalf("register legacy = %d", code)
	}
	promoteToAdmin(t, srv, "legacy")
	legacyPat := createTokenViaAPI(t, r, legacyHdr, "legacy-pat")
	if w := publish(t, r, legacyHdr, makeSkillZip(t), map[string]string{
		"name": "legacy-skill", "version": "1.0.0", "visibility": "public", "category": "ops",
	}); w.Code != http.StatusOK {
		t.Fatalf("publish legacy-skill = %d: %s", w.Code, w.Body.String())
	}

	// 模拟下一次启动：口令轮换 + 降级旧管理员（同一库，进程重启语义）
	act, err := srv.Store.EnsureBootstrapAdmin("admin", "RootTwo!456", auth.HashPassword, auth.VerifyPassword)
	if err != nil || act != "synced" {
		t.Fatalf("second boot: act=%q err=%v", act, err)
	}
	// 指定管理员旧会话与旧 PAT 失效
	if w := do(r, http.MethodGet, "/api/v1/auth/me", nil, adminHdr); w.Code != http.StatusUnauthorized {
		t.Fatalf("old admin session after rotation = %d, want 401", w.Code)
	}
	if w := do(r, http.MethodGet, "/api/v1/my/skills", nil, bearer(adminPat)); w.Code != http.StatusUnauthorized {
		t.Fatalf("old admin PAT after rotation = %d, want 401", w.Code)
	}
	if _, code := login(t, r, "admin", "RootOne!123"); code != http.StatusUnauthorized {
		t.Fatalf("old admin password login = %d, want 401", code)
	}
	newAdminHdr, code := login(t, r, "admin", "RootTwo!456")
	if code != http.StatusOK || newAdminHdr == nil {
		t.Fatalf("new admin password login = %d", code)
	}
	w := do(r, http.MethodGet, "/api/v1/admin/stats", nil, newAdminHdr)
	var stats struct {
		Users  int64 `json:"users"`
		Admins int64 `json:"admins"`
	}
	decode(t, w, &stats)
	if w.Code != http.StatusOK || stats.Users != 2 || stats.Admins != 1 {
		t.Fatalf("after rotation stats code=%d %+v, want 200 users=2 admins=1", w.Code, stats)
	}
	// 旧管理员失权：会话与 PAT 均 401；重新登录后为 user 且 admin API 403
	if w := do(r, http.MethodGet, "/api/v1/my/skills", nil, legacyHdr); w.Code != http.StatusUnauthorized {
		t.Fatalf("demoted admin old session = %d, want 401", w.Code)
	}
	if w := do(r, http.MethodGet, "/api/v1/my/skills", nil, bearer(legacyPat)); w.Code != http.StatusUnauthorized {
		t.Fatalf("demoted admin old PAT = %d, want 401", w.Code)
	}
	legacyLogin, code := login(t, r, "legacy", "LegacyPass!123")
	if code != http.StatusOK || legacyLogin == nil {
		t.Fatalf("demoted admin login = %d", code)
	}
	if w := do(r, http.MethodGet, "/api/v1/auth/me", nil, legacyLogin); w.Code == http.StatusOK {
		var me struct {
			Role string `json:"role"`
		}
		decode(t, w, &me)
		if me.Role != "user" {
			t.Fatalf("legacy role = %q, want user", me.Role)
		}
	}
	if w := do(r, http.MethodGet, "/api/v1/admin/stats", nil, legacyLogin); w.Code != http.StatusForbidden {
		t.Fatalf("demoted admin admin/stats = %d, want 403", w.Code)
	}
	// 数据保留：两技能公开可读，归属仍为原作者
	for _, p := range []string{"/api/v1/skills/admin/root-skill", "/api/v1/skills/legacy/legacy-skill"} {
		if w := do(r, http.MethodGet, p, nil, nil); w.Code != http.StatusOK {
			t.Fatalf("preserved skill GET %s = %d, want 200", p, w.Code)
		}
	}
	w = do(r, http.MethodGet, "/api/v1/skills/legacy/legacy-skill", nil, nil)
	var sk struct {
		Owner       string `json:"owner"`
		DisplayName string `json:"display_name"`
	}
	decode(t, w, &sk)
	if sk.Owner != "legacy" {
		t.Fatalf("legacy-skill owner = %q, want legacy", sk.Owner)
	}

	// 幂等重启：无变化不撤销新会话/新 PAT
	postHdr, code := login(t, r, "admin", "RootTwo!456")
	if code != http.StatusOK || postHdr == nil {
		t.Fatalf("relogin = %d", code)
	}
	postPat := createTokenViaAPI(t, r, postHdr, "post-restart-pat")
	if act, err := srv.Store.EnsureBootstrapAdmin("admin", "RootTwo!456", auth.HashPassword, auth.VerifyPassword); err != nil || act != "unchanged" {
		t.Fatalf("idempotent restart: act=%q err=%v", act, err)
	}
	if w := do(r, http.MethodGet, "/api/v1/auth/me", nil, postHdr); w.Code != http.StatusOK {
		t.Fatalf("post-restart session = %d, want 200", w.Code)
	}
	if w := do(r, http.MethodGet, "/api/v1/my/skills", nil, bearer(postPat)); w.Code != http.StatusOK {
		t.Fatalf("post-restart PAT = %d, want 200", w.Code)
	}

	// 更换环境管理员用户名：旧指定管理员降级失权，新管理员生效，数据仍在
	// （新用户名不存在 → 动作 created，同时旧管理员被降级并吊销凭据）
	if act, err := srv.Store.EnsureBootstrapAdmin("newroot", "NewRoot!789", auth.HashPassword, auth.VerifyPassword); err != nil || act != "created" {
		t.Fatalf("username change: act=%q err=%v", act, err)
	}
	if w := do(r, http.MethodGet, "/api/v1/auth/me", nil, postHdr); w.Code != http.StatusUnauthorized {
		t.Fatalf("previous admin session after username change = %d, want 401", w.Code)
	}
	if w := do(r, http.MethodGet, "/api/v1/my/skills", nil, bearer(postPat)); w.Code != http.StatusUnauthorized {
		t.Fatalf("previous admin PAT after username change = %d, want 401", w.Code)
	}
	if w := do(r, http.MethodGet, "/api/v1/skills/legacy/legacy-skill", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("legacy skill after username change = %d, want 200", w.Code)
	}
	newRootHdr, code := login(t, r, "newroot", "NewRoot!789")
	if code != http.StatusOK || newRootHdr == nil {
		t.Fatalf("newroot login = %d", code)
	}
	if w := do(r, http.MethodGet, "/api/v1/admin/stats", nil, newRootHdr); w.Code != http.StatusOK {
		t.Fatalf("newroot admin/stats = %d, want 200", w.Code)
	}
	decode(t, w, &stats)
	if stats.Admins != 1 {
		t.Fatalf("after username change admins = %d, want 1", stats.Admins)
	}
}

// AC1：旧库同名普通用户占用管理员用户名时安全拒绝（经启动同步返回冲突错误，不接管），
// 更换用户名后可按正常路径收敛管理员，原普通用户数据与口令保持不变。
func TestBootstrapAdminConflictDoesNotTakeOverAtAPI(t *testing.T) {
	srv, r := newTestServer(t)
	uhdr, code := register(t, r, "admin", "UserOwned!123")
	if code != http.StatusOK || uhdr == nil {
		t.Fatalf("register ordinary admin = %d", code)
	}
	act, err := srv.Store.EnsureBootstrapAdmin("admin", "Takeover!456", auth.HashPassword, auth.VerifyPassword)
	if !errors.Is(err, store.ErrBootstrapAdminConflict) {
		t.Fatalf("expected conflict error, got act=%q err=%v", act, err)
	}
	// 普通账号未被接管：旧口令仍可登录且为 user、无管理权限
	lhdr, code := login(t, r, "admin", "UserOwned!123")
	if code != http.StatusOK || lhdr == nil {
		t.Fatalf("ordinary user login = %d", code)
	}
	if w := do(r, http.MethodGet, "/api/v1/auth/me", nil, lhdr); w.Code == http.StatusOK {
		var me struct {
			Role string `json:"role"`
		}
		decode(t, w, &me)
		if me.Role != "user" {
			t.Fatalf("ordinary user role = %q, want user", me.Role)
		}
	}
	if w := do(r, http.MethodGet, "/api/v1/admin/stats", nil, lhdr); w.Code != http.StatusForbidden {
		t.Fatalf("ordinary user admin/stats = %d, want 403", w.Code)
	}
	if _, code := login(t, r, "admin", "Takeover!456"); code != http.StatusUnauthorized {
		t.Fatalf("takeover password login = %d, want 401", code)
	}
	// 按提示更换管理员名后恢复收敛：新管理员生效，原普通用户保持 user 且旧口令有效
	act, err = srv.Store.EnsureBootstrapAdmin("rootadmin", "RootOk!789", auth.HashPassword, auth.VerifyPassword)
	if err != nil || act != "created" {
		t.Fatalf("recover with new username: act=%q err=%v", act, err)
	}
	if _, code := login(t, r, "admin", "UserOwned!123"); code != http.StatusOK {
		t.Fatalf("ordinary user old password after recovery = %d, want 200", code)
	}
	rhdr, code := login(t, r, "rootadmin", "RootOk!789")
	if code != http.StatusOK || rhdr == nil {
		t.Fatalf("rootadmin login = %d", code)
	}
	if w := do(r, http.MethodGet, "/api/v1/admin/stats", nil, rhdr); w.Code != http.StatusOK {
		t.Fatalf("rootadmin admin/stats = %d, want 200", w.Code)
	}
}
