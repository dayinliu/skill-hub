// skill-hub 服务入口。
package main

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/gin-gonic/gin"

	"skillhub/internal/api"
	"skillhub/internal/auth"
	"skillhub/internal/gitx"
	"skillhub/internal/store"
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// loadOrCreateIPSalt 下载统计 IP 哈希盐（存 data 目录，不入库）。
func loadOrCreateIPSalt(dataDir string) string {
	p := filepath.Join(dataDir, "ip_salt")
	if b, err := os.ReadFile(p); err == nil && len(b) >= 32 {
		return string(b)
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		log.Fatalf("generate ip salt: %v", err)
	}
	salt := hex.EncodeToString(buf)
	if err := os.WriteFile(p, []byte(salt), 0o600); err != nil {
		log.Fatalf("save ip salt: %v", err)
	}
	return salt
}

func main() {
	port := envOr("PORT", "8080")
	dataDir := envOr("DATA_DIR", "./data")
	staticDir := os.Getenv("STATIC_DIR")
	if m := os.Getenv("GIN_MODE"); m != "" {
		gin.SetMode(m)
	} else if os.Getenv("SKILLHUB_DEV") == "" {
		gin.SetMode(gin.ReleaseMode)
	}

	st, err := store.Open(dataDir)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	// 唯一环境管理员：必须在开始监听前完成收敛（AC1/AC2）——同步先于任何注册请求，
	// 配置的管理员用户名不可能被抢注；未配置口令时跳过同步，注册一律普通用户。
	// 失败（含旧库同名普通用户冲突 ErrBootstrapAdminConflict）即拒绝启动：
	// 错误信息含处理指引，且绝不携带明文口令。
	bootstrapUser := envOr("BOOTSTRAP_ADMIN_USERNAME", "admin")
	bootstrapPass := os.Getenv("BOOTSTRAP_ADMIN_PASSWORD")
	if bootstrapPass == "" {
		bootstrapPass = os.Getenv("ADMIN_PASSWORD")
	}
	if act, berr := st.EnsureBootstrapAdmin(bootstrapUser, bootstrapPass, auth.HashPassword, auth.VerifyPassword); berr != nil {
		log.Fatalf("bootstrap admin: %v", berr)
	} else if act != "skipped" {
		log.Printf("bootstrap admin: username=%s action=%s", bootstrapUser, act)
	}
	reposDir := filepath.Join(dataDir, "repos")
	mirror, err := gitx.NewMirror(reposDir)
	if err != nil {
		log.Fatalf("init git mirror: %v", err)
	}

	srv := &api.Server{
		Store:      st,
		Mirror:     mirror,
		ReposDir:   reposDir,
		DataDir:    dataDir,
		StaticDir:  staticDir,
		IPSalt:     loadOrCreateIPSalt(dataDir),
		LimitLogin: api.NewLimiter(30, 10),
	}

	r := srv.Router()
	addr := ":" + port
	log.Printf("skill-hub listening on %s (data=%s)", addr, dataDir)
	if err := http.ListenAndServe(addr, r); err != nil {
		log.Fatal(err)
	}
}
