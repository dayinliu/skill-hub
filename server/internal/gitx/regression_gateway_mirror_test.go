package gitx

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestRegSafeGitSubPathAndGatewayTraversalAndPush(t *testing.T) {
	for _, sub := range []string{
		"../alice/priv.git/HEAD",
		"..",
		"info/../../HEAD",
		"a/../b",
		"info\\refs",
		"objects/../config",
		"info//refs",
		"./HEAD",
	} {
		if safeGitSubPath(sub) {
			t.Fatalf("safeGitSubPath(%q) = true, want false", sub)
		}
	}
	for _, sub := range []string{"", "info/refs", "HEAD", "git-upload-pack", "objects/pack/pack-abc.idx"} {
		if !safeGitSubPath(sub) {
			t.Fatalf("safeGitSubPath(%q) = false, want true", sub)
		}
	}

	reposDir := t.TempDir()
	m, err := NewMirror(reposDir)
	if err != nil {
		t.Fatal(err)
	}
	tree := t.TempDir()
	if err := os.WriteFile(filepath.Join(tree, "SKILL.md"), []byte("public skill"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.UpdateHub("alice", "pubskill", "1.0.0", tree); err != nil {
		t.Fatal(err)
	}

	var aclCalls atomic.Int32
	gw := Gateway(reposDir, func(repoRel string, userID int64) (bool, error) {
		aclCalls.Add(1)
		return true, nil
	}, nil)

	// ?service=git-receive-pack → 403，且不得进入 ACL/后端
	for _, target := range []string{
		"/git/hub.git/info/refs?service=git-receive-pack",
		"/git/alice/pubskill.git/info/refs?service=git-receive-pack",
		"/git/hub.git/git-receive-pack",
	} {
		aclBefore := aclCalls.Load()
		w := httptest.NewRecorder()
		gw.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		if w.Code != http.StatusForbidden {
			t.Fatalf("GET %s = %d, want 403: %s", target, w.Code, w.Body.String())
		}
		if aclCalls.Load() != aclBefore {
			t.Fatalf("gateway must reject push before ACL/backend for %s", target)
		}
	}

	// .git/ 之后 .. 穿越：拒绝（4xx）且不调用 ACL、不进 git http-backend
	for _, target := range []string{
		"/git/hub.git/../alice/pubskill.git/HEAD",
		"/git/hub.git/%2e%2e/alice/pubskill.git/HEAD",
		"/git/hub.git/info/%2e%2e/%2e%2e/alice/pubskill.git/HEAD",
		"/git/hub.git/..%5calice%5cpubskill.git/HEAD",
	} {
		aclBefore := aclCalls.Load()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		w := httptest.NewRecorder()
		gw.ServeHTTP(w, req)
		if w.Code < 400 || w.Code >= 500 {
			t.Fatalf("GET %s (URL.Path=%q) = %d, want 4xx rejection", target, req.URL.Path, w.Code)
		}
		if aclCalls.Load() != aclBefore {
			t.Fatalf("gateway must reject traversal before ACL for %s", target)
		}
	}

	// 正向契约锁：合法只读 smart HTTP 请求照常进入后端并返回 200
	w := httptest.NewRecorder()
	gw.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/git/hub.git/info/refs?service=git-upload-pack", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "refs/heads/main") {
		t.Fatalf("legitimate hub.git info/refs failed: code=%d body=%q", w.Code, w.Body.String())
	}
}

func regMirrorGit(t *testing.T, gitDir string, args ...string) string {
	t.Helper()
	full := append([]string{"--git-dir=" + gitDir}, args...)
	cmd := exec.Command("git", full...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestRegMirrorConcurrentUpdateRemovePruneNoLockErrors(t *testing.T) {
	reposDir := t.TempDir()
	m, err := NewMirror(reposDir)
	if err != nil {
		t.Fatal(err)
	}

	// 预造多个独立技能树目录（内容持续可读，不参与并发写）
	const skillCount = 8
	trees := make([]string, skillCount)
	for i := 0; i < skillCount; i++ {
		dir := filepath.Join(t.TempDir(), fmt.Sprintf("tree%d", i))
		if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(fmt.Sprintf("skill-%d v1\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "docs", "note.txt"), []byte(fmt.Sprintf("note-%d\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
		trees[i] = dir
	}

	// 先在并发开始前建立 hub.git 初始快照：并发读网关断言的是「库存在且完好」，
	// 避免读者抢在首个 UpdateHub 之前访问尚不存在的 hub.git 得到 404（测试时序竞态）。
	if err := m.UpdateHub("owner0", "skill0", "0.0.0", trees[0]); err != nil {
		t.Fatalf("initial UpdateHub: %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 512)

	// 并发 UpdateHub（含同名技能竞争同一 _staging 子目录）+ UpdateSkillRepo（共享 hubMu）
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for it := 0; it < 6; it++ {
				idx := (g + it) % skillCount
				owner := fmt.Sprintf("owner%d", idx%3)
				name := fmt.Sprintf("skill%d", idx)
				if err := m.UpdateHub(owner, name, fmt.Sprintf("1.0.%d", it), trees[idx]); err != nil {
					errCh <- fmt.Errorf("UpdateHub(%s/%s): %w", owner, name, err)
					return
				}
			}
		}(g)
	}

	// 并发 RemoveFromHub
	for g := 0; g < 3; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for it := 0; it < 4; it++ {
				idx := (g*2 + it) % skillCount
				owner := fmt.Sprintf("owner%d", idx%3)
				name := fmt.Sprintf("skill%d", idx)
				if err := m.RemoveFromHub(owner, name); err != nil {
					errCh <- fmt.Errorf("RemoveFromHub(%s/%s): %w", owner, name, err)
					return
				}
			}
		}(g)
	}

	// 并发 PruneHub：保留奇数技能，清理偶数技能
	keep := map[string]bool{}
	for i := 1; i < skillCount; i += 2 {
		keep[fmt.Sprintf("owner%d/skill%d", i%3, i)] = true
	}
	for g := 0; g < 3; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := 0; it < 3; it++ {
				if _, err := m.PruneHub(keep); err != nil {
					errCh <- fmt.Errorf("PruneHub: %w", err)
					return
				}
			}
		}()
	}

	// 并发网关匿名读（Gateway 内部走 hubMu.RLock）：不得 clone 到半成品库或锁死
	for g := 0; g < 3; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			gw := Gateway(reposDir, func(repoRel string, _ int64) (bool, error) { return true, nil }, nil)
			for i := 0; i < 20; i++ {
				w := httptest.NewRecorder()
				gw.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/git/hub.git/info/refs?service=git-upload-pack", nil))
				if w.Code != http.StatusOK {
					errCh <- fmt.Errorf("concurrent hub.git info/refs status=%d body=%s", w.Code, w.Body.String())
					return
				}
			}
		}()
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrent mirror op error: %v", err)
	}

	hubGit := m.HubRepoPath()
	fsck := regMirrorGit(t, hubGit, "fsck", "--full")
	if strings.Contains(fsck, "error:") {
		t.Fatalf("hub.git fsck reported errors:\n%s", fsck)
	}
	// RemoveFromHub 与 PruneHub 并发交错时最终 HEAD 子集取决于线性化顺序，
	// 因此断言库结构完好（rev-parse/fsck/ls-tree 均成功）且所有提交树路径规范，而非特定子集。
	regMirrorGit(t, hubGit, "rev-parse", "--verify", "HEAD")
	head := regMirrorGit(t, hubGit, "ls-tree", "-r", "--name-only", "HEAD")
	if strings.TrimSpace(head) == "" {
		t.Error("expected non-empty hub.git HEAD tree after concurrent updates")
	}
	for _, line := range strings.Split(head, "\n") {
		if !strings.HasPrefix(line, "skills/") || strings.Contains(line, "..") {
			t.Errorf("unexpected path in hub.git HEAD tree: %q", line)
		}
	}
}
