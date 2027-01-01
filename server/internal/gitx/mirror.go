// Package gitx 维护只读 git 裸库（单包库 + 全库汇总库），并提供 git http-backend CGI 鉴权网关。
package gitx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
)

// hubMu 串行化 hub.git/_staging/_hub_meta.json 的全部读写（M1）：镜像写操作取写锁，
// git http-backend 匿名读（gateway.serveBackend）取读锁，防止并发提交/重建/清理
// 竞争 .git/index.lock 或 clone 到半成品库。单机单 Mirror 场景下包级锁足够。
var hubMu sync.RWMutex

type Mirror struct {
	ReposDir  string // …/data/repos
	Staging   string // …/data/repos/_staging（hub.git 的工作树）
	gcCounter int
}

func NewMirror(reposDir string) (*Mirror, error) {
	staging := filepath.Join(reposDir, "_staging")
	for _, d := range []string{reposDir, staging} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	return &Mirror{ReposDir: reposDir, Staging: staging}, nil
}

// SkillRepoPath 单技能包裸库路径 repos/{owner}/{skill}.git
func (m *Mirror) SkillRepoPath(owner, skill string) string {
	return filepath.Join(m.ReposDir, owner, skill+".git")
}

func (m *Mirror) HubRepoPath() string { return filepath.Join(m.ReposDir, "hub.git") }

func gitEnv() []string {
	return append(os.Environ(),
		"GIT_AUTHOR_NAME=skill-hub", "GIT_AUTHOR_EMAIL=skill-hub@local",
		"GIT_COMMITTER_NAME=skill-hub", "GIT_COMMITTER_EMAIL=skill-hub@local",
		"GIT_TERMINAL_PROMPT=0",
	)
}

// run 执行 git 子进程；dirs: [工作目录, git-dir, work-tree]（后两者可为空串）。
func (m *Mirror) run(dir, gitDir, workTree string, args ...string) ([]byte, error) {
	full := []string{}
	if gitDir != "" {
		full = append(full, "--git-dir="+gitDir)
	}
	if workTree != "" {
		full = append(full, "--work-tree="+workTree)
	}
	full = append(full, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	cmd.Env = gitEnv()
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("git %v: %w: %s", args, err, out.String())
	}
	return out.Bytes(), nil
}

// initBareAt 在 repoPath 初始化只读裸库配置（ensureBare 与 hub.git 重建共用）。
func (m *Mirror) initBareAt(repoPath string) error {
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		return err
	}
	if _, err := m.run("", repoPath, "", "init", "--bare", "--initial-branch=main"); err != nil {
		return err
	}
	// 半裸库惯例：目录结构 bare，但 core.bare=false 以允许 --work-tree 直提交
	// （git http-backend 服务 clone/fetch 不受影响；03-架构设计 §4.3）
	_, _ = m.run("", repoPath, "", "config", "core.bare", "false")
	_, _ = m.run("", repoPath, "", "config", "receive.denyNonFastForwards", "false")
	_, _ = m.run("", repoPath, "", "config", "http.receivepack", "false") // 只读
	return nil
}

func (m *Mirror) ensureBare(repoPath string) error {
	if _, err := os.Stat(filepath.Join(repoPath, "HEAD")); err == nil {
		return nil
	}
	return m.initBareAt(repoPath)
}

// UpdateSkillRepo 把 treeDir 内容以一个 commit + tag 落入单包裸库。
func (m *Mirror) UpdateSkillRepo(owner, skill, version, treeDir string) error {
	hubMu.Lock()
	defer hubMu.Unlock()
	return m.updateSkillRepo(owner, skill, version, treeDir)
}

func (m *Mirror) updateSkillRepo(owner, skill, version, treeDir string) error {
	repo := m.SkillRepoPath(owner, skill)
	if err := m.ensureBare(repo); err != nil {
		return err
	}
	if _, err := m.run("", repo, treeDir, "add", "-A"); err != nil {
		return err
	}
	msg := fmt.Sprintf("%s v%s", skill, version)
	if _, err := m.run("", repo, treeDir, "commit", "--allow-empty", "-m", msg); err != nil {
		return err
	}
	_, _ = m.run("", repo, treeDir, "tag", "-f", "v"+version) // 失败不致命（旧 git 可能无 tag 能力差异）
	_, _ = m.run("", repo, "", "update-server-info")
	return nil
}

type hubMeta struct {
	Commits int `json:"commits"`
}

// UpdateHub 把技能树同步进全库汇总库 staging（skills/{owner}/{skill}/…）并提交。
func (m *Mirror) UpdateHub(owner, skill, version, treeDir string) error {
	hubMu.Lock()
	defer hubMu.Unlock()
	return m.updateHub(owner, skill, version, treeDir)
}

func (m *Mirror) updateHub(owner, skill, version, treeDir string) error {
	if err := m.ensureBare(m.HubRepoPath()); err != nil {
		return err
	}
	sub := filepath.Join(m.Staging, "skills", owner, skill)
	if err := os.RemoveAll(sub); err != nil {
		return err
	}
	if err := copyTreeSync(treeDir, sub); err != nil {
		return err
	}
	if _, err := m.run("", m.HubRepoPath(), m.Staging, "add", "-A", filepath.ToSlash(filepath.Join("skills", owner, skill))); err != nil {
		return err
	}
	msg := fmt.Sprintf("skill/%s/%s v%s", owner, skill, version)
	if _, err := m.run("", m.HubRepoPath(), m.Staging, "commit", "--allow-empty", "-m", msg); err != nil {
		return err
	}
	_, _ = m.run("", m.HubRepoPath(), "", "update-server-info")
	return m.maybeGC()
}

// RemoveFromHub 把技能子树从全库汇总库移除（技能转私有/软删后的「立即移除」，
// AC2/D6：匿名可读的 hub.git 只含公开技能）。
// B-2：发生移除后不再追加删除提交（历史对象会永久保留泄露内容），而是基于清理后
// 的 _staging 重建干净孤儿单提交裸库并原子替换，确保 git rev-list --all --objects
// 与 git log --all -p 零已移除内容残留。子树或 hub.git 不存在时为幂等 no-op。
func (m *Mirror) RemoveFromHub(owner, skill string) error {
	hubMu.Lock()
	defer hubMu.Unlock()
	return m.removeFromHub(owner, skill)
}

func (m *Mirror) removeFromHub(owner, skill string) error {
	sub := filepath.Join(m.Staging, "skills", owner, skill)
	if _, err := os.Stat(sub); err != nil {
		if os.IsNotExist(err) {
			return nil // 不在库中：无需清理
		}
		return err
	}
	if err := os.RemoveAll(sub); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(m.HubRepoPath(), "HEAD")); err != nil {
		if os.IsNotExist(err) {
			return nil // hub.git 尚未建立：无历史可清
		}
		return err
	}
	return m.rebuildHubFromStaging()
}

// PruneHub 对账清理 hub.git：staging 中不在 keep 集合（公开技能 owner/name 键）内的
// 技能子树逐一从工作树移除；任一移除发生则整库重建为单提交快照
// （B-2：一次性清除全部历史对象，用于清除历史版本遗留/存量私有内容）。
// 返回是否发生了清理；staging 未初始化视为无存量。
func (m *Mirror) PruneHub(keep map[string]bool) (bool, error) {
	hubMu.Lock()
	defer hubMu.Unlock()
	return m.pruneHub(keep)
}

func (m *Mirror) pruneHub(keep map[string]bool) (bool, error) {
	root := filepath.Join(m.Staging, "skills")
	ownerDirs, err := os.ReadDir(root)
	if err != nil {
		return false, nil
	}
	changed := false
	for _, od := range ownerDirs {
		if !od.IsDir() {
			continue
		}
		skillDirs, err := os.ReadDir(filepath.Join(root, od.Name()))
		if err != nil {
			continue
		}
		for _, sd := range skillDirs {
			if !sd.IsDir() || keep[od.Name()+"/"+sd.Name()] {
				continue
			}
			if err := os.RemoveAll(filepath.Join(root, od.Name(), sd.Name())); err != nil {
				return changed, err
			}
			changed = true
		}
	}
	if !changed {
		return false, nil
	}
	if _, err := os.Stat(filepath.Join(m.HubRepoPath(), "HEAD")); err != nil {
		if os.IsNotExist(err) {
			return true, nil // hub.git 尚未建立：staging 已清，无历史可重建
		}
		return true, err
	}
	return true, m.rebuildHubFromStaging()
}

// rebuildHubFromStaging 基于当前 _staging 重建 hub.git 为孤儿单提交裸库并原子替换
// （B-2）：新库只含一次「当前公开技能快照」提交，旧库全部历史对象（含曾误入的
// 私有/已删技能内容）随之不可达并整体丢弃。调用方须已持有 hubMu 写锁。
func (m *Mirror) rebuildHubFromStaging() error {
	tmp := m.HubRepoPath() + ".rebuild"
	_ = os.RemoveAll(tmp)
	if err := m.initBareAt(tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if _, err := m.run("", tmp, m.Staging, "add", "-A"); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if _, err := m.run("", tmp, m.Staging, "commit", "--allow-empty", "-m", "hub public snapshot"); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	_, _ = m.run("", tmp, "", "update-server-info")
	old := m.HubRepoPath() + ".old"
	_ = os.RemoveAll(old)
	if err := os.Rename(m.HubRepoPath(), old); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if err := os.Rename(tmp, m.HubRepoPath()); err != nil {
		_ = os.Rename(old, m.HubRepoPath()) // 换入失败则回滚旧库
		return err
	}
	_ = os.RemoveAll(old)
	return m.maybeGC()
}

func copyTreeSync(src, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// maybeGC 每 50 次 hub 提交做一次垃圾回收（03-架构设计 §4.3）。
// 仅在持有 hubMu 写锁的镜像写路径内调用。
func (m *Mirror) maybeGC() error {
	metaPath := filepath.Join(m.ReposDir, "_hub_meta.json")
	var meta hubMeta
	if b, err := os.ReadFile(metaPath); err == nil {
		_ = json.Unmarshal(b, &meta)
	}
	meta.Commits++
	b, _ := json.Marshal(meta)
	if err := os.WriteFile(metaPath, b, 0o644); err != nil {
		return err
	}
	if meta.Commits%50 == 0 {
		_, err := m.run("", m.HubRepoPath(), "", "gc", "--prune=now", "--quiet")
		return err
	}
	return nil
}
