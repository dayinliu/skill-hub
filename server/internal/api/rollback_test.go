// Package api：回滚流程集成测试（POST /skills/:owner/:name/rollback/:version）。
// 覆盖版本历史 JSON 的 is_rollback_of / rollback_of_version / changelog 字段、
// 链式回滚（回滚版本再被回滚）与非作者 403 权限。
package api

import (
	"fmt"
	"net/http"
	"testing"
)

// versionJSON 是 GET /skills/:owner/:name/versions 单个元素的形状（关心回滚相关字段）。
type versionJSON struct {
	Version           string `json:"version"`
	Changelog         string `json:"changelog"`
	ID                int64  `json:"id"`
	IsRollbackOf      *int64 `json:"is_rollback_of"`
	RollbackOfVersion string `json:"rollback_of_version"`
}

func getVersions(t *testing.T, r http.Handler, owner, name string) []versionJSON {
	t.Helper()
	w := do(r, http.MethodGet, fmt.Sprintf("/api/v1/skills/%s/%s/versions", owner, name), nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET versions = %d: %s", w.Code, w.Body.String())
	}
	var vs []versionJSON
	decode(t, w, &vs)
	return vs
}

func findVersion(t *testing.T, vs []versionJSON, version string) versionJSON {
	t.Helper()
	for _, v := range vs {
		if v.Version == version {
			return v
		}
	}
	t.Fatalf("version %s not found in %+v", version, vs)
	return versionJSON{}
}

// rollback 执行回滚并断言 200，返回新版本号。
func rollback(t *testing.T, r http.Handler, hdr map[string]string, owner, name, version string) string {
	t.Helper()
	w := do(r, http.MethodPost,
		fmt.Sprintf("/api/v1/skills/%s/%s/rollback/%s", owner, name, version), nil, hdr)
	if w.Code != http.StatusOK {
		t.Fatalf("rollback to %s = %d: %s", version, w.Code, w.Body.String())
	}
	var resp struct {
		Version string `json:"version"`
	}
	decode(t, w, &resp)
	if resp.Version == "" {
		t.Fatalf("rollback response missing version: %s", w.Body.String())
	}
	return resp.Version
}

// publishRollbackSkill 注册作者并发布 rb-skill 的 v1.0.0、v1.1.0，返回作者会话头与 v1.0.0 行 ID。
func publishRollbackSkill(t *testing.T, r http.Handler) (hdr map[string]string, v1ID int64) {
	t.Helper()
	hdr, _ = register(t, r, "rb-author", "password-123")
	for _, ver := range []string{"1.0.0", "1.1.0"} {
		if w := publish(t, r, hdr, makeSkillZip(t), map[string]string{
			"name": "rb-skill", "version": ver,
		}); w.Code != http.StatusOK {
			t.Fatalf("publish %s = %d: %s", ver, w.Code, w.Body.String())
		}
	}
	v1ID = findVersion(t, getVersions(t, r, "rb-author", "rb-skill"), "1.0.0").ID
	if v1ID == 0 {
		t.Fatal("v1.0.0 row id is 0")
	}
	return hdr, v1ID
}

// B.1 回滚后版本历史：新版本 JSON 携带 is_rollback_of 行 ID、rollback_of_version
// 版本号与「rollback → v目标」changelog；目标及普通版本 rollback_of_version 留空。
func TestRollbackVersionHistoryFields(t *testing.T) {
	_, r := newTestServer(t)
	hdr, v1ID := publishRollbackSkill(t, r)

	newVer := rollback(t, r, hdr, "rb-author", "rb-skill", "1.0.0")
	if newVer != "1.1.1" {
		t.Fatalf("rollback new version = %q, want 1.1.1 (bumpPatch of latest 1.1.0)", newVer)
	}

	vs := getVersions(t, r, "rb-author", "rb-skill")
	if len(vs) != 3 {
		t.Fatalf("versions len = %d, want 3", len(vs))
	}
	rb := findVersion(t, vs, "1.1.1")
	if rb.IsRollbackOf == nil || *rb.IsRollbackOf != v1ID {
		t.Fatalf("1.1.1 is_rollback_of = %v, want %d", rb.IsRollbackOf, v1ID)
	}
	if rb.RollbackOfVersion != "1.0.0" {
		t.Fatalf("1.1.1 rollback_of_version = %q, want %q", rb.RollbackOfVersion, "1.0.0")
	}
	if rb.Changelog != "rollback → v1.0.0" {
		t.Fatalf("1.1.1 changelog = %q, want %q", rb.Changelog, "rollback → v1.0.0")
	}
	// 目标版本与普通版本的回滚字段必须留空（不显示内部行 ID）
	for _, ver := range []string{"1.0.0", "1.1.0"} {
		v := findVersion(t, vs, ver)
		if v.IsRollbackOf != nil || v.RollbackOfVersion != "" {
			t.Fatalf("%s rollback fields = %v, %q; want empty", ver, v.IsRollbackOf, v.RollbackOfVersion)
		}
	}
}

// B.2 链式回滚：对回滚产生的 1.1.1 再次回滚，新版本解析出 rollback_of_version == "1.1.1"。
func TestRollbackChain(t *testing.T) {
	_, r := newTestServer(t)
	hdr, _ := publishRollbackSkill(t, r)

	first := rollback(t, r, hdr, "rb-author", "rb-skill", "1.0.0")
	if first != "1.1.1" {
		t.Fatalf("first rollback version = %q, want 1.1.1", first)
	}
	second := rollback(t, r, hdr, "rb-author", "rb-skill", "1.1.1")
	if second != "1.1.2" {
		t.Fatalf("second rollback version = %q, want 1.1.2", second)
	}

	vs := getVersions(t, r, "rb-author", "rb-skill")
	rb2 := findVersion(t, vs, "1.1.2")
	if rb2.RollbackOfVersion != "1.1.1" {
		t.Fatalf("1.1.2 rollback_of_version = %q, want %q", rb2.RollbackOfVersion, "1.1.1")
	}
	v111 := findVersion(t, vs, "1.1.1")
	if rb2.IsRollbackOf == nil || v111.ID == 0 || *rb2.IsRollbackOf != v111.ID {
		t.Fatalf("1.1.2 is_rollback_of = %v, want row id of 1.1.1 (%d)", rb2.IsRollbackOf, v111.ID)
	}
	if rb2.Changelog != "rollback → v1.1.1" {
		t.Fatalf("1.1.2 changelog = %q, want %q", rb2.Changelog, "rollback → v1.1.1")
	}
	// 第一层回滚字段不受影响
	if v111.RollbackOfVersion != "1.0.0" {
		t.Fatalf("1.1.1 rollback_of_version = %q, want %q", v111.RollbackOfVersion, "1.0.0")
	}
}

// B.3 权限：非作者回滚 → 403。
func TestRollbackForbiddenForNonOwner(t *testing.T) {
	_, r := newTestServer(t)
	_, _ = publishRollbackSkill(t, r)
	_, _ = register(t, r, "rb-other", "password-123")
	ohdr, _ := login(t, r, "rb-other", "password-123")

	w := do(r, http.MethodPost, "/api/v1/skills/rb-author/rb-skill/rollback/1.0.0", nil, ohdr)
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-owner rollback = %d, want 403: %s", w.Code, w.Body.String())
	}
	// 未登录 → 401
	if w = do(r, http.MethodPost, "/api/v1/skills/rb-author/rb-skill/rollback/1.0.0", nil, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous rollback = %d, want 401", w.Code)
	}
}
