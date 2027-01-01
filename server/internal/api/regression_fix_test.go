package api

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"skillhub/internal/auth"
)

func regSkillZip(t *testing.T, name, bodyMarker string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	md := fmt.Sprintf("---\nname: %s\ndescription: 回归测试专用技能描述\n---\n\n# %s\n\n%s\n", name, name, bodyMarker)
	if _, err := w.Write([]byte(md)); err != nil {
		t.Fatal(err)
	}
	w2, err := zw.Create("notes/marker.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w2.Write([]byte("marker-file:" + bodyMarker)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func regPublishSkill(t *testing.T, r http.Handler, hdr map[string]string, ownerUser, name, vis, cat, tags, marker string) int64 {
	t.Helper()
	fields := map[string]string{"name": name, "version": "1.0.0", "visibility": vis}
	if cat != "" {
		fields["category"] = cat
	}
	if tags != "" {
		fields["tags"] = tags
	}
	w := publish(t, r, hdr, regSkillZip(t, name, marker), fields)
	if w.Code != http.StatusOK {
		t.Fatalf("publish %s = %d: %s", name, w.Code, w.Body.String())
	}
	var resp struct {
		Skill struct {
			ID int64 `json:"id"`
		} `json:"skill"`
	}
	decode(t, w, &resp)
	if resp.Skill.ID <= 0 {
		t.Fatalf("publish %s missing skill id: %s", name, w.Body.String())
	}
	return resp.Skill.ID
}

func regCreateAdmin(t *testing.T, s *Server, r http.Handler) map[string]string {
	t.Helper()
	hash, err := auth.HashPassword("admin-pass-1")
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.Store.CreateUser("rootadmin", hash)
	if err != nil {
		t.Fatalf("create admin user: %v", err)
	}
	// 注册不再自动授予管理员：显式提权以验证管理路径
	if err := s.Store.AdminSetUserRole(u.ID, "admin"); err != nil {
		t.Fatalf("promote admin user: %v", err)
	}
	hdr, code := login(t, r, "rootadmin", "admin-pass-1")
	if code != http.StatusOK || hdr == nil {
		t.Fatalf("admin login code=%d", code)
	}
	return hdr
}

func regGetHubZip(t *testing.T, r http.Handler) map[string]string {
	t.Helper()
	w := do(r, http.MethodGet, "/api/v1/hub/download", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("anonymous GET /api/v1/hub/download = %d: %s", w.Code, w.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatalf("hub.zip response is not valid zip: %v", err)
	}
	files := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open zip entry %s: %v", f.Name, err)
		}
		var sb strings.Builder
		buf := make([]byte, 4096)
		for {
			n, rerr := rc.Read(buf)
			sb.Write(buf[:n])
			if rerr != nil {
				break
			}
		}
		_ = rc.Close()
		files[f.Name] = sb.String()
	}
	return files
}

func regHubZipFileInfo(t *testing.T, s *Server) os.FileInfo {
	t.Helper()
	fi, err := os.Stat(filepath.Join(s.DataDir, "hub.zip"))
	if err != nil {
		t.Fatalf("stat hub.zip cache file: %v", err)
	}
	return fi
}

func regAssertHubZipHasSkill(t *testing.T, files map[string]string, owner, skill, marker string) {
	t.Helper()
	key := "skills/" + owner + "/" + skill + "/SKILL.md"
	content, ok := files[key]
	if !ok {
		t.Fatalf("hub.zip missing expected public skill entry %s (entries=%d)", key, len(files))
	}
	if marker != "" && !strings.Contains(content, marker) {
		t.Fatalf("hub.zip entry %s missing expected marker %q", key, marker)
	}
}

func regAssertHubZipNoSkill(t *testing.T, files map[string]string, owner, skill, secretMarker string) {
	t.Helper()
	prefix := "skills/" + owner + "/" + skill + "/"
	for name, content := range files {
		if strings.HasPrefix(name, prefix) {
			t.Fatalf("hub.zip leaked non-public skill file %s after removal", name)
		}
		if secretMarker != "" && strings.Contains(content, secretMarker) {
			t.Fatalf("hub.zip leaked secret content of %s/%s inside %s", owner, skill, name)
		}
	}
}

func TestRegHubZipCacheInvalidation(t *testing.T) {
	t.Run("owner_flip_private_after_cache_hit", func(t *testing.T) {
		srv, r := newTestServer(t)
		ahdr, _ := register(t, r, "b1owner", "password-123")
		regPublishSkill(t, r, ahdr, "b1owner", "keep-skill", "public", "dev", "ktag", "KEEP_MARKER")
		regPublishSkill(t, r, ahdr, "b1owner", "flip-skill", "public", "dev", "ftag", "FLIP_SECRET_MARKER")

		files1 := regGetHubZip(t, r)
		regAssertHubZipHasSkill(t, files1, "b1owner", "flip-skill", "FLIP_SECRET_MARKER")
		past := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
		zipPath := filepath.Join(srv.DataDir, "hub.zip")
		if err := os.Chtimes(zipPath, past, past); err != nil {
			t.Fatal(err)
		}
		// 第二次下载必须命中缓存（zip mtime 不变），确保后续断言针对缓存失效而非每次重打包
		files2 := regGetHubZip(t, r)
		if got := regHubZipFileInfo(t, srv).ModTime(); !got.Equal(past) {
			t.Fatalf("expected warm hub.zip cache hit (mtime unchanged), got %v want %v", got, past)
		}
		regAssertHubZipHasSkill(t, files2, "b1owner", "flip-skill", "FLIP_SECRET_MARKER")

		w := doJSON(r, http.MethodPut, "/api/v1/skills/b1owner/flip-skill/metadata", map[string]any{
			"visibility": "private", "tags": []string{"ftag"}, "category": "dev",
		}, ahdr)
		if w.Code != http.StatusOK {
			t.Fatalf("flip metadata = %d: %s", w.Code, w.Body.String())
		}
		after := regGetHubZip(t, r)
		regAssertHubZipHasSkill(t, after, "b1owner", "keep-skill", "KEEP_MARKER")
		regAssertHubZipNoSkill(t, after, "b1owner", "flip-skill", "FLIP_SECRET_MARKER")
	})

	t.Run("owner_soft_delete_after_cache_hit", func(t *testing.T) {
		_, r := newTestServer(t)
		ahdr, _ := register(t, r, "b1owner", "password-123")
		regPublishSkill(t, r, ahdr, "b1owner", "keep-skill", "public", "dev", "", "KEEP_MARKER")
		regPublishSkill(t, r, ahdr, "b1owner", "del-skill", "public", "dev", "", "DEL_SECRET_MARKER")

		before := regGetHubZip(t, r)
		regAssertHubZipHasSkill(t, before, "b1owner", "del-skill", "DEL_SECRET_MARKER")

		if w := do(r, http.MethodDelete, "/api/v1/skills/b1owner/del-skill", nil, ahdr); w.Code != http.StatusOK {
			t.Fatalf("owner soft delete = %d: %s", w.Code, w.Body.String())
		}
		after := regGetHubZip(t, r)
		regAssertHubZipHasSkill(t, after, "b1owner", "keep-skill", "KEEP_MARKER")
		regAssertHubZipNoSkill(t, after, "b1owner", "del-skill", "DEL_SECRET_MARKER")
	})

	t.Run("admin_flip_private_after_cache_hit", func(t *testing.T) {
		srv, r := newTestServer(t)
		adminHdr := regCreateAdmin(t, srv, r)
		ahdr, _ := register(t, r, "b1author", "password-123")
		regPublishSkill(t, r, ahdr, "b1author", "stay-skill", "public", "dev", "", "STAY_MARKER")
		targetID := regPublishSkill(t, r, ahdr, "b1author", "admflip-skill", "public", "dev", "", "ADMFLIP_SECRET")

		before := regGetHubZip(t, r)
		regAssertHubZipHasSkill(t, before, "b1author", "admflip-skill", "ADMFLIP_SECRET")

		w := doJSON(r, http.MethodPost, fmt.Sprintf("/api/v1/admin/skills/%d/visibility", targetID),
			map[string]string{"visibility": "private"}, adminHdr)
		if w.Code != http.StatusOK {
			t.Fatalf("admin set visibility private = %d: %s", w.Code, w.Body.String())
		}
		after := regGetHubZip(t, r)
		regAssertHubZipHasSkill(t, after, "b1author", "stay-skill", "STAY_MARKER")
		regAssertHubZipNoSkill(t, after, "b1author", "admflip-skill", "ADMFLIP_SECRET")
	})

	t.Run("admin_soft_delete_skill_after_cache_hit", func(t *testing.T) {
		srv, r := newTestServer(t)
		adminHdr := regCreateAdmin(t, srv, r)
		ahdr, _ := register(t, r, "b1author", "password-123")
		regPublishSkill(t, r, ahdr, "b1author", "stay-skill", "public", "dev", "", "STAY_MARKER")
		targetID := regPublishSkill(t, r, ahdr, "b1author", "admdel-skill", "public", "dev", "", "ADMDEL_SECRET")

		before := regGetHubZip(t, r)
		regAssertHubZipHasSkill(t, before, "b1author", "admdel-skill", "ADMDEL_SECRET")

		if w := do(r, http.MethodDelete, fmt.Sprintf("/api/v1/admin/skills/%d", targetID), nil, adminHdr); w.Code != http.StatusOK {
			t.Fatalf("admin delete skill = %d: %s", w.Code, w.Body.String())
		}
		after := regGetHubZip(t, r)
		regAssertHubZipHasSkill(t, after, "b1author", "stay-skill", "STAY_MARKER")
		regAssertHubZipNoSkill(t, after, "b1author", "admdel-skill", "ADMDEL_SECRET")
	})

	t.Run("admin_delete_user_after_cache_hit", func(t *testing.T) {
		srv, r := newTestServer(t)
		adminHdr := regCreateAdmin(t, srv, r)
		vhdr, _ := register(t, r, "b1victim", "password-123")
		ohdr, _ := register(t, r, "b1other", "password-123")
		regPublishSkill(t, r, vhdr, "b1victim", "victim-one", "public", "dev", "", "VICTIM_ONE_SECRET")
		regPublishSkill(t, r, vhdr, "b1victim", "victim-two", "public", "dev", "", "VICTIM_TWO_SECRET")
		regPublishSkill(t, r, ohdr, "b1other", "other-keep", "public", "dev", "", "OTHER_KEEP_MARKER")

		victim, err := srv.Store.GetUserByUsername("b1victim")
		if err != nil {
			t.Fatal(err)
		}
		before := regGetHubZip(t, r)
		regAssertHubZipHasSkill(t, before, "b1victim", "victim-one", "VICTIM_ONE_SECRET")
		regAssertHubZipHasSkill(t, before, "b1victim", "victim-two", "VICTIM_TWO_SECRET")

		w := doJSON(r, http.MethodDelete, fmt.Sprintf("/api/v1/admin/users/%d", victim.ID),
			map[string]string{"confirm": "b1victim"}, adminHdr)
		if w.Code != http.StatusOK {
			t.Fatalf("admin delete user = %d: %s", w.Code, w.Body.String())
		}
		after := regGetHubZip(t, r)
		regAssertHubZipHasSkill(t, after, "b1other", "other-keep", "OTHER_KEEP_MARKER")
		regAssertHubZipNoSkill(t, after, "b1victim", "victim-one", "VICTIM_ONE_SECRET")
		regAssertHubZipNoSkill(t, after, "b1victim", "victim-two", "VICTIM_TWO_SECRET")
	})
}

// ---------------------------------------------------------------- B-2 hub.git 全历史零泄露

func regGitOutput(t *testing.T, gitDir string, args ...string) string {
	t.Helper()
	full := append([]string{"--git-dir=" + gitDir}, args...)
	cmd := exec.Command("git", full...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return string(out)
}

func regAssertHubGitHistoryContains(t *testing.T, s *Server, relPath, secretMarker string) {
	t.Helper()
	gitDir := filepath.Join(s.ReposDir, "hub.git")
	logAll := regGitOutput(t, gitDir, "log", "--all", "-p")
	if !strings.Contains(logAll, secretMarker) {
		t.Fatalf("前置失败：hub.git 全历史应包含已公开过的 marker %q（测试夹具需真实写入过该秘文）", secretMarker)
	}
	objs := regGitOutput(t, gitDir, "rev-list", "--all", "--objects")
	if !strings.Contains(objs, relPath) {
		t.Fatalf("前置失败：rev-list --all --objects 应包含 %s", relPath)
	}
}

func regAssertHubGitHistoryClean(t *testing.T, s *Server, owner, skill, secretMarker string) {
	t.Helper()
	gitDir := filepath.Join(s.ReposDir, "hub.git")
	prefix := "skills/" + owner + "/" + skill + "/"

	objs := regGitOutput(t, gitDir, "rev-list", "--all", "--objects")
	for _, line := range strings.Split(objs, "\n") {
		if strings.Contains(line, prefix) {
			t.Fatalf("hub.git rev-list --all --objects 仍残留已移除技能对象: %s", line)
		}
	}

	logAll := regGitOutput(t, gitDir, "log", "--all", "-p")
	if strings.Contains(logAll, secretMarker) {
		t.Fatalf("hub.git git log --all -p 仍残留私有/已删技能秘文 %q", secretMarker)
	}
	if strings.Contains(logAll, prefix) || strings.Contains(logAll, prefix+"SKILL.md") {
		t.Fatalf("hub.git git log --all -p 仍残留私有/已删技能路径 %s", prefix)
	}

	headTree := gitHubTree(t, gitDir)
	if filterPrefix(headTree, prefix) != nil && len(filterPrefix(headTree, prefix)) > 0 {
		t.Fatalf("hub.git HEAD 仍含已移除技能文件: %v", filterPrefix(headTree, prefix))
	}
}

func regAssertAnonHubRefsOK(t *testing.T, r http.Handler) {
	t.Helper()
	w := do(r, http.MethodGet, "/git/hub.git/info/refs?service=git-upload-pack", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("anonymous hub.git info/refs = %d, want 200: %s", w.Code, w.Body.String())
	}
}

func TestRegHubGitFullHistoryZeroLeak(t *testing.T) {
	t.Run("owner_flip_private_purges_all_history", func(t *testing.T) {
		srv, r := newTestServer(t)
		ahdr, _ := register(t, r, "b2owner", "password-123")
		regPublishSkill(t, r, ahdr, "b2owner", "pub-stay", "public", "dev", "", "PUB_STAY_OK")
		regPublishSkill(t, r, ahdr, "b2owner", "flipgit", "public", "dev", "", "TOPSECRET_FLIP_GIT_7788")
		regAssertHubGitHistoryContains(t, srv, "skills/b2owner/flipgit/SKILL.md", "TOPSECRET_FLIP_GIT_7788")

		w := doJSON(r, http.MethodPut, "/api/v1/skills/b2owner/flipgit/metadata", map[string]any{
			"visibility": "private", "tags": []string{}, "category": "dev",
		}, ahdr)
		if w.Code != http.StatusOK {
			t.Fatalf("flip private = %d: %s", w.Code, w.Body.String())
		}
		regAssertAnonHubRefsOK(t, r)
		regAssertHubGitHistoryClean(t, srv, "b2owner", "flipgit", "TOPSECRET_FLIP_GIT_7788")
		files := gitHubTree(t, filepath.Join(srv.ReposDir, "hub.git"))
		if !hasString(files, "skills/b2owner/pub-stay/SKILL.md") {
			t.Fatalf("hub.git 不应误删仍公开技能: %v", files)
		}
	})

	t.Run("owner_soft_delete_purges_all_history", func(t *testing.T) {
		srv, r := newTestServer(t)
		ahdr, _ := register(t, r, "b2owner", "password-123")
		regPublishSkill(t, r, ahdr, "b2owner", "pub-stay", "public", "dev", "", "PUB_STAY_OK")
		regPublishSkill(t, r, ahdr, "b2owner", "delgit", "public", "dev", "", "TOPSECRET_DEL_GIT_9988")
		regAssertHubGitHistoryContains(t, srv, "skills/b2owner/delgit/SKILL.md", "TOPSECRET_DEL_GIT_9988")

		if w := do(r, http.MethodDelete, "/api/v1/skills/b2owner/delgit", nil, ahdr); w.Code != http.StatusOK {
			t.Fatalf("soft delete = %d: %s", w.Code, w.Body.String())
		}
		regAssertAnonHubRefsOK(t, r)
		regAssertHubGitHistoryClean(t, srv, "b2owner", "delgit", "TOPSECRET_DEL_GIT_9988")
		files := gitHubTree(t, filepath.Join(srv.ReposDir, "hub.git"))
		if !hasString(files, "skills/b2owner/pub-stay/SKILL.md") {
			t.Fatalf("hub.git 不应误删仍公开技能: %v", files)
		}
	})

	t.Run("prune_hub_purges_legacy_private_history", func(t *testing.T) {
		srv, r := newTestServer(t)
		ahdr, _ := register(t, r, "b2owner", "password-123")
		regPublishSkill(t, r, ahdr, "b2owner", "pub-stay", "public", "dev", "", "PUB_STAY_OK")
		privID := regPublishSkill(t, r, ahdr, "b2owner", "legacypriv", "private", "dev", "", "TOPSECRET_PRUNE_5566")
		sk, err := srv.Store.GetSkillByID(privID)
		if err != nil {
			t.Fatal(err)
		}
		latest, err := srv.Store.GetVersion(sk.ID, sk.LatestVersion)
		if err != nil {
			t.Fatal(err)
		}
		// 模拟基线 D6：私有技能曾被误入 hub.git，且随后以删除提交移除但历史残留
		if err := srv.Mirror.UpdateHub("b2owner", "legacypriv", "1.0.0", latest.TreePath); err != nil {
			t.Fatal(err)
		}
		if err := srv.Mirror.RemoveFromHub("b2owner", "legacypriv"); err != nil {
			t.Fatal(err)
		}
		// 再造一次历史残留（直接写入已提交但 staging 删除路径外的孤儿对象场景由 PruneHub 清理）
		if err := srv.Mirror.UpdateHub("b2owner", "legacypriv", "1.0.0", latest.TreePath); err != nil {
			t.Fatal(err)
		}
		regAssertHubGitHistoryContains(t, srv, "skills/b2owner/legacypriv/SKILL.md", "TOPSECRET_PRUNE_5566")

		changed, err := srv.Mirror.PruneHub(map[string]bool{"b2owner/pub-stay": true})
		if err != nil {
			t.Fatalf("PruneHub: %v", err)
		}
		if !changed {
			t.Fatal("PruneHub 应报告发生清理")
		}
		regAssertHubGitHistoryClean(t, srv, "b2owner", "legacypriv", "TOPSECRET_PRUNE_5566")
	})

	t.Run("http_reconcile_purges_legacy_private_history", func(t *testing.T) {
		srv, r := newTestServer(t)
		ahdr, _ := register(t, r, "b2owner", "password-123")
		regPublishSkill(t, r, ahdr, "b2owner", "pub-stay", "public", "dev", "", "PUB_STAY_OK")
		privID := regPublishSkill(t, r, ahdr, "b2owner", "httplegacy", "private", "dev", "", "TOPSECRET_HTTP_RECONCILE_3344")
		sk, _ := srv.Store.GetSkillByID(privID)
		latest, err := srv.Store.GetVersion(sk.ID, sk.LatestVersion)
		if err != nil {
			t.Fatal(err)
		}
		if err := srv.Mirror.UpdateHub("b2owner", "httplegacy", "1.0.0", latest.TreePath); err != nil {
			t.Fatal(err)
		}
		regAssertHubGitHistoryContains(t, srv, "skills/b2owner/httplegacy/SKILL.md", "TOPSECRET_HTTP_RECONCILE_3344")

		// 首次匿名读 hub.git 触发 reconcileHub → pruneHubResidue 对账并重建孤儿快照
		regAssertAnonHubRefsOK(t, r)
		regAssertHubGitHistoryClean(t, srv, "b2owner", "httplegacy", "TOPSECRET_HTTP_RECONCILE_3344")
	})

	t.Run("admin_delete_user_purges_hub_git_history", func(t *testing.T) {
		srv, r := newTestServer(t)
		adminHdr := regCreateAdmin(t, srv, r)
		vhdr, _ := register(t, r, "b2victim", "password-123")
		regPublishSkill(t, r, vhdr, "b2victim", "victimpub", "public", "dev", "", "TOPSECRET_DELUSER_1122")
		regPublishSkill(t, r, adminHdr, "rootadmin", "adminpub", "public", "dev", "", "ADMIN_PUB_OK")
		regAssertHubGitHistoryContains(t, srv, "skills/b2victim/victimpub/SKILL.md", "TOPSECRET_DELUSER_1122")

		victim, err := srv.Store.GetUserByUsername("b2victim")
		if err != nil {
			t.Fatal(err)
		}
		w := doJSON(r, http.MethodDelete, fmt.Sprintf("/api/v1/admin/users/%d", victim.ID),
			map[string]string{"confirm": "b2victim"}, adminHdr)
		if w.Code != http.StatusOK {
			t.Fatalf("admin delete user = %d: %s", w.Code, w.Body.String())
		}
		regAssertAnonHubRefsOK(t, r)
		regAssertHubGitHistoryClean(t, srv, "b2victim", "victimpub", "TOPSECRET_DELUSER_1122")
		files := gitHubTree(t, filepath.Join(srv.ReposDir, "hub.git"))
		if !hasString(files, "skills/rootadmin/adminpub/SKILL.md") {
			t.Fatalf("删用户后 hub.git 不应误删其他公开技能: %v", files)
		}
	})
}

// ---------------------------------------------------------------- H-1 git 网关（经完整 Router）

func TestRegGitGatewayPushAndTraversalRejected(t *testing.T) {
	_, r := newTestServer(t)
	for _, tc := range []struct {
		method string
		target string
		want   int
	}{
		{http.MethodGet, "/git/hub.git/info/refs?service=git-receive-pack", http.StatusForbidden},
		{http.MethodPost, "/git/hub.git/git-receive-pack", http.StatusForbidden},
		{http.MethodGet, "/git/alice/repo.git/info/refs?service=git-receive-pack", http.StatusForbidden},
		{http.MethodGet, "/git/hub.git/git-receive-pack", http.StatusForbidden},
	} {
		w := do(r, tc.method, tc.target, nil, nil)
		if w.Code != tc.want {
			t.Fatalf("%s %s = %d, want %d (%s)", tc.method, tc.target, w.Code, tc.want, w.Body.String())
		}
	}
	// .git/ 之后 .. 穿越（含未编码与 %2e%2e 编码）：不得落到后端执行
	for _, target := range []string{
		"/git/hub.git/../alice/priv.git/info/refs?service=git-upload-pack",
		"/git/hub.git/%2e%2e/alice/priv.git/info/refs?service=git-upload-pack",
		"/git/hub.git/info/../../alice/priv.git/HEAD",
		"/git/hub.git/sub\\..\\HEAD",
	} {
		reqTarget := target
		w := do(r, http.MethodGet, reqTarget, nil, nil)
		if w.Code < 400 || w.Code >= 500 {
			t.Fatalf("traversal target %q returned %d, want 4xx rejection", target, w.Code)
		}
	}
}

// ---------------------------------------------------------------- M7 metadata FTS 同步 + visibility 保留

func TestRegMetadataUpdateFTSAndVisibilityPreserved(t *testing.T) {
	_, r := newTestServer(t)
	ahdr, _ := register(t, r, "m7owner", "password-123")
	pubID := regPublishSkill(t, r, ahdr, "m7owner", "m7pub", "public", "dev", "oldtagxyz", "ORIGINAL_BODY_WORD")
	privID := regPublishSkill(t, r, ahdr, "m7owner", "m7priv", "private", "dev", "ptagxyz", "PRIV_BODY_WORD")

	searchIDs := func(q string) []int64 {
		t.Helper()
		w := do(r, http.MethodGet, "/api/v1/skills?q="+q, nil, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /skills?q=%s = %d", q, w.Code)
		}
		var env struct {
			Items []struct {
				ID int64 `json:"id"`
			} `json:"items"`
		}
		decode(t, w, &env)
		ids := make([]int64, len(env.Items))
		for i, it := range env.Items {
			ids[i] = it.ID
		}
		return ids
	}

	// 未传 visibility：公开技能保持公开，私有技能绝不翻回公开；新展示名/简介/标签同步入 FTS
	w := doJSON(r, http.MethodPut, "/api/v1/skills/m7owner/m7pub/metadata", map[string]any{
		"display_name": "Zephyrm64etaName",
		"description":  "Quixoticm64desc detail text",
		"category":     "dev",
		"tags":         []string{"newtagm64token"},
	}, ahdr)
	if w.Code != http.StatusOK {
		t.Fatalf("update public metadata = %d: %s", w.Code, w.Body.String())
	}
	var pubSk struct {
		Visibility string `json:"visibility"`
	}
	decode(t, w, &pubSk)
	if pubSk.Visibility != "public" {
		t.Fatalf("public skill omitted visibility flipped to %q, want public", pubSk.Visibility)
	}
	for _, q := range []string{"Zephyrm64etaName", "Quixoticm64desc", "newtagm64token"} {
		if ids := searchIDs(q); !hasInt64(ids, pubID) {
			t.Fatalf("metadata update not indexed in FTS: q=%q ids=%v want contains %d", q, ids, pubID)
		}
	}

	w = doJSON(r, http.MethodPut, "/api/v1/skills/m7owner/m7priv/metadata", map[string]any{
		"display_name": "Privrenamem64word",
		"category":     "dev",
		"tags":         []string{"ptagxyz"},
	}, ahdr)
	if w.Code != http.StatusOK {
		t.Fatalf("update private metadata = %d: %s", w.Code, w.Body.String())
	}
	var privSk struct {
		Visibility string `json:"visibility"`
	}
	decode(t, w, &privSk)
	if privSk.Visibility != "private" {
		t.Fatalf("CRITICAL: private skill omitted visibility flipped to %q, want private", privSk.Visibility)
	}
	if w := do(r, http.MethodGet, "/api/v1/skills/m7owner/m7priv", nil, nil); w.Code != http.StatusNotFound {
		t.Fatalf("private skill after metadata update must stay anonymous-inaccessible, got %d", w.Code)
	}
	// 私有技能新名字不应出现在公共搜索
	if ids := searchIDs("Privrenamem64word"); hasInt64(ids, privID) {
		t.Fatalf("private skill appeared in public search after metadata update: %v", ids)
	}
}

func hasInt64(ids []int64, want int64) bool {
	for _, v := range ids {
		if v == want {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- POST /api/v1/auth/password

// regTempPassword 动态生成本次测试专用的临时口令（满足 ≥8 位校验，避免固定口令字面量
// 被密钥扫描误报为凭据）；每次调用生成独立随机值。
func regTempPassword(t *testing.T, tag string) string {
	t.Helper()
	buf := make([]byte, 9)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("generate temp password: %v", err)
	}
	return tag + "-" + hex.EncodeToString(buf)
}

func TestRegChangePasswordEndpoint(t *testing.T) {
	t.Run("unauthenticated_rejected", func(t *testing.T) {
		_, r := newTestServer(t)
		w := doJSON(r, http.MethodPost, "/api/v1/auth/password",
			map[string]string{"old_password": regTempPassword(t, "old"), "new_password": regTempPassword(t, "new")}, nil)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous change password = %d, want 401", w.Code)
		}
	})

	t.Run("wrong_old_and_weak_password_keep_old_state", func(t *testing.T) {
		_, r := newTestServer(t)
		basePw := regTempPassword(t, "base")
		wrongOld := regTempPassword(t, "wrong")
		newPw := regTempPassword(t, "new")
		hdr, _ := register(t, r, "pwduser", basePw)

		w := doJSON(r, http.MethodPost, "/api/v1/auth/password",
			map[string]string{"old_password": wrongOld, "new_password": newPw}, hdr)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("wrong old password = %d, want 400: %s", w.Code, w.Body.String())
		}
		var errBody struct {
			Code string `json:"code"`
		}
		decode(t, w, &errBody)
		if errBody.Code != "wrong_old_password" {
			t.Fatalf("wrong old password code = %q, want wrong_old_password", errBody.Code)
		}
		// 失败后原会话不被误清，原密码仍可登录
		if w := do(r, http.MethodGet, "/api/v1/auth/me", nil, hdr); w.Code != http.StatusOK {
			t.Fatalf("session after failed change = %d, want 200", w.Code)
		}

		w = doJSON(r, http.MethodPost, "/api/v1/auth/password",
			map[string]string{"old_password": basePw, "new_password": "short"}, hdr)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("weak password = %d, want 400", w.Code)
		}
		decode(t, w, &errBody)
		if errBody.Code != "weak_password" {
			t.Fatalf("weak password code = %q, want weak_password", errBody.Code)
		}
		if _, code := login(t, r, "pwduser", basePw); code != http.StatusOK {
			t.Fatalf("old password must still work after rejected attempts, got %d", code)
		}
	})

	t.Run("success_revokes_all_old_sessions_keeps_pat", func(t *testing.T) {
		_, r := newTestServer(t)
		basePw := regTempPassword(t, "base")
		newPw := regTempPassword(t, "new")
		thirdPw := regTempPassword(t, "third")
		hdr1, _ := register(t, r, "pwduser", basePw)
		hdr2, code := login(t, r, "pwduser", basePw)
		if code != http.StatusOK || hdr2 == nil {
			t.Fatalf("second session login failed: %d", code)
		}
		pat := createTokenViaAPI(t, r, hdr1, "keep-me-token")

		w := doJSON(r, http.MethodPost, "/api/v1/auth/password",
			map[string]string{"old_password": basePw, "new_password": newPw}, hdr1)
		if w.Code != http.StatusOK {
			t.Fatalf("valid change password = %d: %s", w.Code, w.Body.String())
		}
		// 两处旧会话（含发起改密的本会话）全部 401
		for i, h := range []map[string]string{hdr1, hdr2} {
			if w := do(r, http.MethodGet, "/api/v1/auth/me", nil, h); w.Code != http.StatusUnauthorized {
				t.Fatalf("old session #%d after password change = %d, want 401", i+1, w.Code)
			}
		}
		// 旧密码登录 401，新密码登录 200
		if _, code := login(t, r, "pwduser", basePw); code != http.StatusUnauthorized {
			t.Fatalf("login with old password after change = %d, want 401", code)
		}
		if _, code := login(t, r, "pwduser", newPw); code != http.StatusOK {
			t.Fatalf("login with new password after change = %d, want 200", code)
		}
		// PAT 保留且仍可通过 authAny 鉴权（互动/个人接口可用）
		w = do(r, http.MethodGet, "/api/v1/my/favorites", nil, bearer(pat))
		if w.Code != http.StatusOK {
			t.Fatalf("PAT after password change GET /my/favorites = %d, want 200: %s", w.Code, w.Body.String())
		}
		// 同时验证带 PAT 调改密接口（旧密码为新密码）可走通 PAT 分支
		w = doJSON(r, http.MethodPost, "/api/v1/auth/password",
			map[string]string{"old_password": newPw, "new_password": thirdPw}, bearer(pat))
		if w.Code != http.StatusOK {
			t.Fatalf("change password via PAT = %d: %s", w.Code, w.Body.String())
		}
	})

	t.Run("disabled_account_never_reenabled", func(t *testing.T) {
		srv, r := newTestServer(t)
		basePw := regTempPassword(t, "base")
		newPw := regTempPassword(t, "new")
		anotherPw := regTempPassword(t, "another")
		hdr, _ := register(t, r, "pwduser", basePw)
		u, err := srv.Store.GetUserByUsername("pwduser")
		if err != nil {
			t.Fatal(err)
		}
		staleUser := *u // 模拟改密请求已通过 authAny 后、落库前被管理员禁用的竞态快照
		if err := srv.Store.AdminSetUserDisabled(u.ID, true); err != nil {
			t.Fatal(err)
		}

		gin.SetMode(gin.TestMode)
		eng := gin.New()
		eng.POST("/race-pwd", func(c *gin.Context) {
			c.Set("user", &staleUser)
			c.Set("auth_via", "session")
			c.Next()
		}, srv.handleChangePassword)

		w := doJSON(eng, http.MethodPost, "/race-pwd",
			map[string]string{"old_password": basePw, "new_password": newPw}, hdr)
		if w.Code != http.StatusOK {
			t.Fatalf("race-window password update = %d: %s", w.Code, w.Body.String())
		}
		got, err := srv.Store.GetUserByUsername("pwduser")
		if err != nil {
			t.Fatal(err)
		}
		if !got.Disabled {
			t.Fatal("UpdatePasswordHash must NOT reset disabled flag (self-unban race)")
		}
		// 新密码登录仍被拒（403 account_disabled）
		if _, code := login(t, r, "pwduser", newPw); code != http.StatusForbidden {
			t.Fatalf("disabled user login with new password = %d, want 403", code)
		}
		// 已被禁用的账号直接以会话/PAT 调用正式路由亦被 authAny 拒绝且不会自解禁
		w = doJSON(r, http.MethodPost, "/api/v1/auth/password",
			map[string]string{"old_password": newPw, "new_password": anotherPw}, hdr)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("disabled user normal route change password = %d, want 401", w.Code)
		}
	})

	t.Run("rate_limited_after_burst", func(t *testing.T) {
		srv, r := newTestServerWithLimiter(t, 1, 2)
		basePw := regTempPassword(t, "base")
		wrongOld := regTempPassword(t, "wrong")
		newPw := regTempPassword(t, "new")
		hash, _ := auth.HashPassword(basePw)
		u, err := srv.Store.CreateUser("pwdlimit", hash)
		if err != nil {
			t.Fatal(err)
		}
		sid := "reg-test-session-sid-limit"
		if err := srv.Store.CreateSession(auth.HashToken(sid), u.ID, time.Hour); err != nil {
			t.Fatal(err)
		}
		hdr := map[string]string{"Cookie": "skillhub_sid=" + sid}

		for i := 0; i < 2; i++ {
			w := doJSON(r, http.MethodPost, "/api/v1/auth/password",
				map[string]string{"old_password": wrongOld, "new_password": newPw}, hdr)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("burst request #%d = %d, want 400 (consume limiter tokens)", i+1, w.Code)
			}
		}
		w := doJSON(r, http.MethodPost, "/api/v1/auth/password",
			map[string]string{"old_password": basePw, "new_password": newPw}, hdr)
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("change password over burst = %d, want 429: %s", w.Code, w.Body.String())
		}
		var eb struct {
			Code string `json:"code"`
		}
		decode(t, w, &eb)
		if eb.Code != "rate_limited" {
			t.Fatalf("429 code = %q, want rate_limited", eb.Code)
		}
	})
}

// ---------------------------------------------------------------- M-2 admin PAT 读他人私有技能

func TestRegAdminPATReadsPrivateSkill(t *testing.T) {
	srv, r := newTestServer(t)
	adminHdr := regCreateAdmin(t, srv, r)
	adminPAT := createTokenViaAPI(t, r, adminHdr, "admin-pat")

	ahdr, _ := register(t, r, "privowner", "password-123")
	regPublishSkill(t, r, ahdr, "privowner", "secretbox", "private", "dev", "", "ADMIN_PAT_SECRET_BODY")
	ohdr, _ := register(t, r, "stranger1", "password-123")
	strangerPAT := createTokenViaAPI(t, r, ohdr, "stranger-pat")

	adminPaths := []string{
		"/api/v1/skills/privowner/secretbox",
		"/api/v1/skills/privowner/secretbox/latest",
		"/api/v1/skills/privowner/secretbox/versions",
		"/api/v1/skills/privowner/secretbox/files",
		"/api/v1/skills/privowner/secretbox/raw/SKILL.md",
		"/api/v1/skills/privowner/secretbox/download",
	}
	for _, p := range adminPaths {
		w := do(r, http.MethodGet, p, nil, bearer(adminPAT))
		if w.Code != http.StatusOK {
			t.Fatalf("admin PAT GET %s = %d, want 200: %s", p, w.Code, w.Body.String())
		}
		if w := do(r, http.MethodGet, p, nil, bearer(strangerPAT)); w.Code != http.StatusNotFound {
			t.Fatalf("stranger PAT GET %s = %d, want 404", p, w.Code)
		}
		if w := do(r, http.MethodGet, p, nil, nil); w.Code != http.StatusNotFound {
			t.Fatalf("anonymous GET %s = %d, want 404", p, w.Code)
		}
	}
	// raw 内容确实为私有 SKILL.md
	w := do(r, http.MethodGet, "/api/v1/skills/privowner/secretbox/raw/SKILL.md", nil, bearer(adminPAT))
	if !strings.Contains(w.Body.String(), "ADMIN_PAT_SECRET_BODY") {
		t.Fatalf("admin PAT raw SKILL.md content mismatch: %s", w.Body.String())
	}
	// Git 私有库 ACL 一致性：admin PAT 200，他人 PAT / 匿名 401
	gitRefs := "/git/privowner/secretbox.git/info/refs?service=git-upload-pack"
	if w := do(r, http.MethodGet, gitRefs, nil, bearer(adminPAT)); w.Code != http.StatusOK {
		t.Fatalf("admin PAT private git refs = %d, want 200: %s", w.Code, w.Body.String())
	}
	if w := do(r, http.MethodGet, gitRefs, nil, bearer(strangerPAT)); w.Code != http.StatusUnauthorized {
		t.Fatalf("stranger PAT private git refs = %d, want 401", w.Code)
	}
}
