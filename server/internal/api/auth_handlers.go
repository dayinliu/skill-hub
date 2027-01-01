package api

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/gin-gonic/gin"

	"skillhub/internal/auth"
	"skillhub/internal/model"
)

var usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{2,31}$`)

const sessionCookie = "skillhub_sid"
const sessionTTL = 12 * time.Hour

// rememberTTL「记住我」：30 天绝对会话。GetSession 的滑动续期只延长不缩短，
// 因此 30 天会话不会被默认 12h 窗口缩水（见 store.GetSession）。
const rememberTTL = 30 * 24 * time.Hour

// ---------------------------------------------------------------- 会话中间件

func (s *Server) startSession(c *gin.Context, userID int64, ttl time.Duration) error {
	sid, err := auth.NewSessionID()
	if err != nil {
		return err
	}
	if err := s.Store.CreateSession(auth.HashToken(sid), userID, ttl); err != nil {
		return err
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     sessionCookie,
		Value:    sid,
		Path:     "/",
		MaxAge:   int(ttl / time.Second),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

func (s *Server) optionalSession() gin.HandlerFunc {
	return func(c *gin.Context) {
		if sid, err := c.Cookie(sessionCookie); err == nil && sid != "" {
			if uid, err := s.Store.GetSession(auth.HashToken(sid), sessionTTL); err == nil {
				if u, err := s.Store.GetUserByID(uid); err == nil && !u.Disabled {
					c.Set("user", u)
				}
			}
		}
		c.Next()
	}
}

// optionalAuth 可选鉴权（个人化只读端点用）：PAT 优先、会话兜底，任一命中且账号
// 未禁用则注入 user；凭据无效或缺失一律匿名放行，不拦截请求。
func (s *Server) optionalAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		// PAT 优先（CLI 场景）
		if h := c.GetHeader("Authorization"); len(h) > 7 && h[:7] == "Bearer " {
			if uid, err := s.Store.VerifyToken(h[7:]); err == nil {
				if u, err := s.Store.GetUserByID(uid); err == nil && !u.Disabled {
					c.Set("user", u)
					c.Next()
					return
				}
			}
		}
		if sid, err := c.Cookie(sessionCookie); err == nil && sid != "" {
			if uid, err := s.Store.GetSession(auth.HashToken(sid), sessionTTL); err == nil {
				if u, err := s.Store.GetUserByID(uid); err == nil && !u.Disabled {
					c.Set("user", u)
				}
			}
		}
		c.Next()
	}
}

// authAny 会话 Cookie 或 Bearer PAT 任一命中即可（写操作入口）。禁用账号一律拒绝。
func (s *Server) authAny() gin.HandlerFunc {
	return func(c *gin.Context) {
		// PAT 优先（CLI 场景）
		if h := c.GetHeader("Authorization"); len(h) > 7 && h[:7] == "Bearer " {
			if uid, err := s.Store.VerifyToken(h[7:]); err == nil {
				if u, err := s.Store.GetUserByID(uid); err == nil && !u.Disabled {
					c.Set("user", u)
					c.Set("auth_via", "token")
					c.Next()
					return
				}
			}
		}
		if sid, err := c.Cookie(sessionCookie); err == nil && sid != "" {
			if uid, err := s.Store.GetSession(auth.HashToken(sid), sessionTTL); err == nil {
				if u, err := s.Store.GetUserByID(uid); err == nil && !u.Disabled {
					c.Set("user", u)
					c.Set("auth_via", "session")
					c.Next()
					return
				}
			}
		}
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "请先登录或携带访问令牌"})
	}
}

func currentUser(c *gin.Context) *model.User {
	v, ok := c.Get("user")
	if !ok {
		return nil
	}
	u, _ := v.(*model.User)
	return u
}

func isAdmin(u *model.User) bool { return u != nil && u.Role == "admin" }

// ---------------------------------------------------------------- 注册/登录/登出/我

type credsReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Remember bool   `json:"remember"` // 勾选后会话延长至 30 天
}

func (s *Server) handleRegister(c *gin.Context) {
	if !s.LimitLogin.Allow(c.ClientIP()) {
		c.JSON(http.StatusTooManyRequests, gin.H{"code": "rate_limited", "message": "请求过于频繁，稍后再试"})
		return
	}
	var req credsReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "参数错误"})
		return
	}
	if !usernameRe.MatchString(req.Username) {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_username", "message": "用户名须为 3–32 位小写字母/数字/下划线/连字符，字母或数字开头"})
		return
	}
	if len(req.Password) < 8 {
		c.JSON(http.StatusBadRequest, gin.H{"code": "weak_password", "message": "密码至少 8 位"})
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	u, err := s.Store.CreateUser(req.Username, hash)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"code": "username_taken", "message": "用户名已存在"})
		return
	}
	_ = s.startSession(c, u.ID, sessionTTL)
	c.JSON(http.StatusOK, gin.H{"id": u.ID, "username": u.Username, "role": u.Role})
}

func (s *Server) handleLogin(c *gin.Context) {
	if !s.LimitLogin.Allow(c.ClientIP()) {
		c.JSON(http.StatusTooManyRequests, gin.H{"code": "rate_limited", "message": "请求过于频繁，稍后再试"})
		return
	}
	var req credsReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "参数错误"})
		return
	}
	u, err := s.Store.GetUserByUsername(req.Username)
	if err != nil {
		// 统一提示，不泄露存在性（03-架构设计 §安全清单）
		c.JSON(http.StatusUnauthorized, gin.H{"code": "bad_credentials", "message": "用户名或密码错误"})
		return
	}
	ok, err := auth.VerifyPassword(req.Password, u.PasswordHash)
	if err != nil || !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "bad_credentials", "message": "用户名或密码错误"})
		return
	}
	if u.Disabled {
		c.JSON(http.StatusForbidden, gin.H{"code": "account_disabled", "message": "账号已被管理员禁用"})
		return
	}
	ttl := sessionTTL
	if req.Remember {
		ttl = rememberTTL
	}
	_ = s.startSession(c, u.ID, ttl)
	c.JSON(http.StatusOK, gin.H{"id": u.ID, "username": u.Username, "role": u.Role})
}

func (s *Server) handleLogout(c *gin.Context) {
	if sid, err := c.Cookie(sessionCookie); err == nil {
		_ = s.Store.DeleteSession(auth.HashToken(sid))
	}
	c.SetCookie(sessionCookie, "", -1, "/", "", false, true)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// handleChangePassword 用户自助修改密码：验旧密码 → 换新哈希 → 清空该用户全部会话。
// 会话全清意味着当前浏览器也要用新密码重登，旧 Cookie 一律作废（改密的标配语义）。
// M-1：走独立 UpdatePasswordHash（只改 password_hash，不复位 disabled，避免与
// 管理员禁用并发竞态时自解禁），并接入 LimitLogin 防已获会话下暴力枚举旧密码。
func (s *Server) handleChangePassword(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	if !s.LimitLogin.Allow(c.ClientIP()) {
		c.JSON(http.StatusTooManyRequests, gin.H{"code": "rate_limited", "message": "请求过于频繁，稍后再试"})
		return
	}
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "参数错误"})
		return
	}
	if len(req.NewPassword) < 8 {
		c.JSON(http.StatusBadRequest, gin.H{"code": "weak_password", "message": "新密码至少 8 位"})
		return
	}
	ok, err := auth.VerifyPassword(req.OldPassword, u.PasswordHash)
	if err != nil || !ok {
		c.JSON(http.StatusBadRequest, gin.H{"code": "wrong_old_password", "message": "原密码不正确"})
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	if err := s.Store.UpdatePasswordHash(u.ID, hash); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "message": "密码已修改，请重新登录"})
}

func (s *Server) handleMe(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": u.ID, "username": u.Username, "role": u.Role})
}

// ---------------------------------------------------------------- 访问令牌（PAT）

func (s *Server) handleCreateToken(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Name == "" {
		req.Name = "cli-token"
	}
	if len(req.Name) > 40 {
		req.Name = req.Name[:40]
	}
	plain, err := auth.RandomToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	t, err := s.Store.CreateToken(u.ID, req.Name, auth.HashToken(plain))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": t.ID, "name": t.Name, "created_at": t.CreatedAt, "token": plain})
}

func (s *Server) handleListTokens(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	ts, err := s.Store.ListTokensByUser(u.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	if ts == nil {
		ts = []*model.Token{}
	}
	c.JSON(http.StatusOK, ts)
}

func (s *Server) handleRevokeToken(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	var id int64
	if _, err := fmt.Sscanf(c.Param("id"), "%d", &id); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "参数错误"})
		return
	}
	if err := s.Store.RevokeToken(id, u.ID); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "令牌不存在"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// hashIP 下载统计用的 IP 哈希（salt 存 data 目录，不入库明文）。
func hashIP(salt, ip string) string {
	sum := sha256.Sum256([]byte(salt + "|" + ip))
	return hex.EncodeToString(sum[:])
}
