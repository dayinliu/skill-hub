// Package api：REST 路由与处理器（契约见 docs/03-架构设计.md §6）。
package api

import (
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/gin-gonic/gin"

	"skillhub/internal/gitx"
	"skillhub/internal/store"
)

type Server struct {
	Store      *store.Store
	Mirror     *gitx.Mirror
	ReposDir   string
	DataDir    string
	StaticDir  string // 可选：本地开发直接托管前端 dist
	IPSalt     string
	LimitLogin *Limiter

	hubZipMu     sync.Mutex  // hub.zip 构建互斥：防并发下载触发并行重建损坏包体（B-1）
	hubPruneOnce sync.Once   // hub.git 存量对账只做一次（等效启动对账，M1）
	hubDirty     atomic.Bool // hub.git 脏标记：公开集合写操作后置位，读前按需对账（M1）
}

func (s *Server) Router() *gin.Engine {
	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())
	r.MaxMultipartMemory = 32 << 20

	api := r.Group("/api/v1")
	// ---- 认证
	api.POST("/auth/register", s.handleRegister)
	api.POST("/auth/login", s.handleLogin)
	api.POST("/auth/logout", s.handleLogout)
	api.GET("/auth/me", s.optionalSession(), s.handleMe)
	// 用户自助修改密码（会话或 PAT 任一命中即可）
	authedPwd := api.Group("", s.authAny())
	authedPwd.POST("/auth/password", s.handleChangePassword)
	// ---- 目录/字典
	api.GET("/skills", s.handleListSkills)
	api.GET("/tags", s.handleTags)
	api.GET("/categories", s.handleCategories)
	api.GET("/healthz", s.handleHealth)
	// ---- 技能
	api.GET("/skills/:owner/:name", s.handleGetSkill)
	api.GET("/skills/:owner/:name/versions", s.handleVersions)
	api.GET("/skills/:owner/:name/files", s.handleFiles)
	api.GET("/skills/:owner/:name/raw/*path", s.handleRaw)
	api.GET("/skills/:owner/:name/download", s.handleDownload)
	api.GET("/skills/:owner/:name/latest", s.handleLatest)
	api.GET("/skills/:owner/:name/stats", s.handleStats)
	api.GET("/skills/:owner/:name/interaction", s.optionalAuth(), s.handleGetInteraction)
	// ---- 写操作（会话或 PAT）
	authed := api.Group("", s.authAny())
	authed.POST("/skills", s.handlePublish)
	authed.PUT("/skills/:owner/:name/metadata", s.handleUpdateMeta)
	authed.POST("/skills/:owner/:name/versions", s.handleSaveEdit)
	authed.POST("/skills/:owner/:name/rollback/:version", s.handleRollback)
	authed.DELETE("/skills/:owner/:name", s.handleDeleteSkill)
	// ---- 互动：收藏/评分（AC2；仅公开未删除技能，禁用账号已被 authAny 拒绝）
	authed.PUT("/skills/:owner/:name/favorite", s.handleFavoritePut)
	authed.DELETE("/skills/:owner/:name/favorite", s.handleFavoriteDelete)
	authed.PUT("/skills/:owner/:name/rating", s.handleRatingPut)
	authed.GET("/my/skills", s.handleMySkills)
	authed.GET("/my/favorites", s.handleMyFavorites)
	authed.POST("/tokens", s.handleCreateToken)
	authed.GET("/tokens", s.handleListTokens)
	authed.DELETE("/tokens/:id", s.handleRevokeToken)
	// ---- 榜单/推荐（AC2）
	api.GET("/rankings", s.handleRankings)
	api.GET("/recommendations", s.optionalAuth(), s.handleRecommendations)
	// ---- 管理后台（须 role=admin）
	admin := authed.Group("/admin", s.requireAdmin())
	admin.GET("/stats", s.handleAdminStats)
	admin.GET("/users", s.handleAdminUsers)
	admin.POST("/users/:id/role", s.handleAdminSetRole)
	admin.POST("/users/:id/status", s.handleAdminSetStatus)
	admin.POST("/users/:id/password", s.handleAdminResetPassword)
	admin.DELETE("/users/:id", s.handleAdminDeleteUser)
	admin.GET("/skills", s.handleAdminSkills)
	admin.POST("/skills/:id/visibility", s.handleAdminSetVisibility)
	admin.DELETE("/skills/:id", s.handleAdminDeleteSkill)
	// ---- 全库
	api.GET("/hub/download", s.handleHubDownload)

	// ---- git 只读网关（smart HTTP）
	gw := gitx.Gateway(s.ReposDir, s.repoACL, s.verifyTokenForGit)
	r.Any("/git/*path", gin.WrapH(gw))

	// ---- 可选静态托管（本地无 nginx 场景）
	if s.StaticDir != "" {
		r.Static("/assets", s.StaticDir+"/assets")
		r.StaticFile("/favicon.ico", s.StaticDir+"/favicon.ico")
		r.NoRoute(func(c *gin.Context) {
			if c.Request.URL.Path == "/" || !hasExt(c.Request.URL.Path) {
				c.File(s.StaticDir + "/index.html")
				return
			}
			c.File(s.StaticDir + c.Request.URL.Path)
		})
	}
	return r
}

func hasExt(p string) bool {
	for i := len(p) - 1; i >= 0 && i >= len(p)-10; i-- {
		if p[i] == '.' {
			return true
		}
	}
	return false
}

// repoACL git 网关库级鉴权。userID 为请求者 PAT 身份（0=匿名/无效）。
// hub.git 全库只含公开技能、匿名可读（对账时机见 reconcileHub：首次访问一次 +
// 写操作置脏后按需，避免每次匿名 HTTP 读都写盘，M1）；
// 私有库：作者本人 PAT 或 admin PAT（与 API 层 canRead 权限矩阵一致，03 §4.6/§5）。
func (s *Server) repoACL(repoRel string, userID int64) (bool, error) {
	if repoRel == "hub.git" {
		s.reconcileHub()
		return true, nil
	}
	owner, skill, ok := splitRepoRel(repoRel)
	if !ok {
		return false, store.ErrNotFound
	}
	sk, err := s.Store.GetSkillByOwnerName(owner, skill, false)
	if err != nil {
		return false, err
	}
	if sk.Visibility == "public" {
		return true, nil
	}
	if userID != 0 {
		if userID == sk.OwnerID {
			return true, nil
		}
		if u, err := s.Store.GetUserByID(userID); err == nil && isAdmin(u) {
			return true, nil
		}
	}
	return false, nil
}

// reconcileHub hub.git 对账调度（M1）：首次访问做一次存量自愈（等效启动对账，
// 清理历史版本误入的私有/已删内容），之后仅在写操作置脏时按需执行——
// 避免每次匿名 HTTP 读都触发全盘扫描与写盘。
func (s *Server) reconcileHub() {
	s.hubPruneOnce.Do(func() { s.pruneHubResidue() })
	if s.hubDirty.CompareAndSwap(true, false) {
		s.pruneHubResidue()
	}
}

// markHubDirty 公开技能集合可能变化的写操作后置脏（M1），
// 下次 hub.git 匿名读前由 reconcileHub 按需对账。
func (s *Server) markHubDirty() { s.hubDirty.Store(true) }

// pruneHubResidue 存量自愈：按当前公开技能集合对账，
// 清理历史上误入全库的私有/已删内容（AC2/D6）。失败不阻塞匿名 fetch。
func (s *Server) pruneHubResidue() {
	entries, err := s.Store.ListPublicLatestTrees()
	if err != nil {
		return
	}
	keep := make(map[string]bool, len(entries))
	for _, e := range entries {
		keep[e.Owner+"/"+e.Name] = true
	}
	_, _ = s.Mirror.PruneHub(keep)
}

func splitRepoRel(rel string) (owner, skill string, ok bool) {
	rel = trimSuffix(rel, ".git")
	i := indexOf(rel, "/")
	if i < 0 {
		return "", "", false
	}
	return rel[:i], rel[i+1:], true
}

func trimSuffix(s, suf string) string {
	if len(s) >= len(suf) && s[len(s)-len(suf):] == suf {
		return s[:len(s)-len(suf)]
	}
	return s
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func (s *Server) verifyTokenForGit(token string) (int64, error) {
	return s.Store.VerifyToken(token)
}

// ---------------------------------------------------------------- 健康检查

func (s *Server) handleHealth(c *gin.Context) {
	if err := s.Store.DB.Ping(); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "db-down"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
