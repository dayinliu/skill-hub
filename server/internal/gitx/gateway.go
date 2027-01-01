package gitx

import (
	"bufio"
	"compress/gzip"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// RepoACL 判断请求者可否访问单个库；repoRel 形如 "owner/skill.git" 或 "hub.git"。
// userID 为请求者身份（0=匿名或凭据无效），由 Gateway 先行解析后传入，
// 供 ACL 做「私有库仅属主本人（或 admin）」的属主校验（03 §4.6 权限矩阵）。
type RepoACL func(repoRel string, userID int64) (allowed bool, err error)

// TokenVerifier 校验明文 PAT，返回 userID；无效（不存在/已吊销/属主被禁用）返回 error。
type TokenVerifier func(token string) (int64, error)

var repoRelRe = regexp.MustCompile(`^(?:[a-z0-9][a-z0-9_-]{0,31}/)?[a-z0-9][a-z0-9_-]{0,63}\.git$|^hub\.git$`)

// Gateway 返回 http.Handler：/git/{repo}.git/... → git http-backend（smart HTTP 只读）。
// 鉴权：先从 ?token= / Basic password / Bearer 解析请求者身份，再交由 RepoACL 按库
// 可见性与属主判定；公开库匿名可读，私有库非属主一律 401（不暴露存在性差异）。
func Gateway(reposDir string, acl RepoACL, verify TokenVerifier) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 路径形如 /git/alice/bug-fix.git/info/refs 或 /git/hub.git/HEAD
		rest := strings.TrimPrefix(r.URL.Path, "/git/")
		repoRel := rest
		var sub string
		if i := strings.Index(rest, ".git/"); i >= 0 {
			repoRel = rest[:i+len(".git")]
			sub = strings.TrimPrefix(rest[i+len(".git"):], "/") // .git/ 之后子路径（无前导斜杠）
		} else if !strings.HasSuffix(rest, ".git") {
			http.Error(w, "bad repo path", http.StatusNotFound)
			return
		}
		if !repoRelRe.MatchString(repoRel) {
			http.Error(w, "bad repo name", http.StatusBadRequest)
			return
		}
		// push 永久拒绝（只读平台）：URL 路径与 ?service= 双拦截
		// （网关层显式防线，http.receivepack=false 为仓库侧兜底；H-1）
		if strings.Contains(r.URL.Path, "git-receive-pack") || r.URL.Query().Get("service") == "git-receive-pack" {
			http.Error(w, "push is disabled", http.StatusForbidden)
			return
		}
		// 防御纵深（H-1）：.git/ 之后子路径收口至只读 smart HTTP 白名单，
		// 显式拒绝 ..、反斜杠与非规范路径——/git/hub.git/../alice/priv.git/…
		// 这类穿越不再被动依赖外部 git http-backend 自身拒绝
		if !safeGitSubPath(sub) {
			http.Error(w, "bad repo path", http.StatusBadRequest)
			return
		}
		uid := tokenUserID(r, verify)
		allowed, err := acl(repoRel, uid)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if !allowed {
			w.Header().Set("WWW-Authenticate", `Basic realm="skill-hub git"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		// 读锁与镜像写操作（提交/重建/清理）互斥，避免 clone 到半成品库（M1）。
		// 必须在 acl 之后获取：hub.git 的 ACL 对账会取写锁，同 goroutine 先读后写会死锁。
		hubMu.RLock()
		defer hubMu.RUnlock()
		serveBackend(w, r, reposDir, "/"+rest)
	})
}

// safeGitSubPath 只读 smart HTTP 子路径白名单（H-1）：info/refs、HEAD、
// git-upload-pack（fetch 协商端点）与 objects/**（含 dumb 协议包索引）；
// 并显式拒绝 ..、反斜杠与 path.Clean 非规范路径。空串（仅请求 /git/{repo}.git）放行。
func safeGitSubPath(sub string) bool {
	if sub == "" {
		return true
	}
	if strings.Contains(sub, "..") || strings.Contains(sub, "\\") {
		return false
	}
	if path.Clean("/"+sub) != "/"+sub {
		return false
	}
	switch sub {
	case "info/refs", "HEAD", "git-upload-pack":
		return true
	}
	return strings.HasPrefix(sub, "objects/")
}

// tokenUserID 依次尝试 ?token= / Basic password / Bearer，返回首个有效 PAT 的
// userID；全部无效（含属主被禁用的令牌）返回 0（匿名）。
func tokenUserID(r *http.Request, verify TokenVerifier) int64 {
	// 1) ?token=
	if t := r.URL.Query().Get("token"); t != "" {
		if id, err := verify(t); err == nil {
			return id
		}
	}
	// 2) Basic（username 任意，password=token）
	if _, p, ok := r.BasicAuth(); ok && p != "" {
		if id, err := verify(p); err == nil {
			return id
		}
	}
	// 3) Bearer
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		if id, err := verify(strings.TrimPrefix(h, "Bearer ")); err == nil {
			return id
		}
	}
	return 0
}

// serveBackend 以 CGI 方式驱动 git http-backend 并回写响应。
func serveBackend(w http.ResponseWriter, r *http.Request, reposDir, pathInfo string) {
	env := append(os.Environ(),
		"GIT_PROJECT_ROOT="+reposDir,
		"GIT_HTTP_EXPORT_ALL=1",
		"PATH_INFO="+pathInfo,
		"REQUEST_METHOD="+r.Method,
		"QUERY_STRING="+r.URL.RawQuery,
		"REMOTE_ADDR="+r.RemoteAddr,
		"SERVER_PROTOCOL=HTTP/1.1",
	)
	if ct := r.Header.Get("Content-Type"); ct != "" {
		env = append(env, "CONTENT_TYPE="+ct)
	}
	if gp := r.Header.Get("Git-Protocol"); gp != "" {
		env = append(env, "HTTP_GIT_PROTOCOL="+gp)
	}
	cmd := exec.Command("git", "http-backend")
	cmd.Env = env

	var body io.Reader = r.Body
	if r.Header.Get("Content-Encoding") == "gzip" {
		gz, err := gzip.NewReader(r.Body)
		if err == nil {
			body = gz
		}
	}
	// CGI 需要 CONTENT_LENGTH；未知长度时缓冲（fetch 协商体很小）
	clen := r.ContentLength
	if clen < 0 {
		buf, err := io.ReadAll(io.LimitReader(body, 16<<20))
		if err != nil {
			http.Error(w, "read body", http.StatusBadRequest)
			return
		}
		clen = int64(len(buf))
		body = strings.NewReader(string(buf))
	}
	env = append(env, "CONTENT_LENGTH="+strconv.FormatInt(clen, 10))
	cmd.Stdin = body

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		http.Error(w, "backend pipe", http.StatusInternalServerError)
		return
	}
	if err := cmd.Start(); err != nil {
		http.Error(w, "backend start", http.StatusInternalServerError)
		return
	}
	// 解析 CGI 头（Status: 200 OK / Content-Type …），空行后为响应体
	br := bufio.NewReaderSize(stdout, 32*1024)
	status := http.StatusOK
	first := true
	for {
		line, err := br.ReadString('\n')
		if err != nil || line == "\r\n" || line == "\n" {
			break
		}
		line = strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(line, "Status:") {
			fields := strings.SplitN(strings.TrimSpace(strings.TrimPrefix(line, "Status:")), " ", 2)
			if code, err := strconv.Atoi(fields[0]); err == nil {
				status = code
			}
			first = false
			continue
		}
		if i := strings.Index(line, ":"); i > 0 {
			w.Header().Set(strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:]))
		}
		first = false
	}
	_ = first
	w.WriteHeader(status)
	_, _ = io.Copy(w, br)
	_ = cmd.Wait()
}
