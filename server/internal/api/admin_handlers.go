package api

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"

	"skillhub/internal/auth"
	"skillhub/internal/store"
)

// ---------------------------------------------------------------- 中间件

// requireAdmin 须挂在 authAny 之后：非管理员一律 403（文档：管理后台仅 role=admin）。
func (s *Server) requireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		u := currentUser(c)
		if u == nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "请先登录"})
			return
		}
		if !isAdmin(u) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"code": "forbidden", "message": "需要管理员权限"})
			return
		}
		c.Next()
	}
}

func parseIDParam(c *gin.Context, name string) (int64, bool) {
	var id int64
	if _, err := fmt.Sscanf(c.Param(name), "%d", &id); err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "参数错误"})
		return 0, false
	}
	return id, true
}

// ---------------------------------------------------------------- 概览

func (s *Server) handleAdminStats(c *gin.Context) {
	st, err := s.Store.AdminStats()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	c.JSON(http.StatusOK, st)
}

// ---------------------------------------------------------------- 用户

func (s *Server) handleAdminUsers(c *gin.Context) {
	// AC1 后台分页筛选：带 page/size/q 参数时返回 {items,total,page,size} 信封；
	// 不带参数保持旧契约（裸数组全量），旧调用方不受影响。
	q := c.Query("q")
	if q == "" && c.Query("page") == "" && c.Query("size") == "" {
		rows, err := s.Store.ListUsersAdmin()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
			return
		}
		c.JSON(http.StatusOK, rows)
		return
	}
	page := atoiOr(c.Query("page"), 1)
	size := atoiOr(c.Query("size"), 20)
	rows, total, err := s.Store.ListUsersAdminFiltered(q, page, size)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

// handleAdminSetRole 升降级。保护：不能改自己、不能撤掉最后一个管理员。
func (s *Server) handleAdminSetRole(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Role string `json:"role"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (req.Role != "user" && req.Role != "admin") {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "role 须为 user 或 admin"})
		return
	}
	me := currentUser(c)
	if me.ID == id {
		c.JSON(http.StatusBadRequest, gin.H{"code": "cannot_modify_self", "message": "不能修改自己的角色"})
		return
	}
	target, err := s.Store.GetUserByID(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "用户不存在"})
		return
	}
	if target.Role == "admin" && req.Role != "admin" {
		if n, err := s.Store.CountAdmins(); err == nil && n <= 1 {
			c.JSON(http.StatusBadRequest, gin.H{"code": "last_admin", "message": "至少保留一个管理员"})
			return
		}
	}
	if err := s.Store.AdminSetUserRole(id, req.Role); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// handleAdminSetStatus 禁用/启用账号。禁用立即踢下线。
func (s *Server) handleAdminSetStatus(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Disabled bool `json:"disabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "参数错误"})
		return
	}
	me := currentUser(c)
	if me.ID == id {
		c.JSON(http.StatusBadRequest, gin.H{"code": "cannot_modify_self", "message": "不能禁用自己的账号"})
		return
	}
	if req.Disabled {
		target, err := s.Store.GetUserByID(id)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "用户不存在"})
			return
		}
		if target.Role == "admin" {
			if n, err := s.Store.CountAdmins(); err == nil && n <= 1 {
				c.JSON(http.StatusBadRequest, gin.H{"code": "last_admin", "message": "至少保留一个可用管理员"})
				return
			}
		}
	}
	if err := s.Store.AdminSetUserDisabled(id, req.Disabled); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// handleAdminResetPassword 重置密码：请求未带 password 则随机生成，一次性回显。
func (s *Server) handleAdminResetPassword(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	_ = c.ShouldBindJSON(&req)
	plain := req.Password
	generated := false
	if plain == "" {
		plain = randomPassword(14)
		generated = true
	} else if len(plain) < 8 {
		c.JSON(http.StatusBadRequest, gin.H{"code": "weak_password", "message": "密码至少 8 位"})
		return
	}
	hash, err := auth.HashPassword(plain)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	if err := s.Store.AdminResetPassword(id, hash); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "用户不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	resp := gin.H{"ok": true, "generated": generated}
	if generated {
		// 明文仅此一次回显，不入日志
		resp["password"] = plain
	}
	c.JSON(http.StatusOK, resp)
}

// handleAdminDeleteUser 硬删用户（连带其技能）。需在 body 里回填用户名确认。
func (s *Server) handleAdminDeleteUser(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	me := currentUser(c)
	if me.ID == id {
		c.JSON(http.StatusBadRequest, gin.H{"code": "cannot_modify_self", "message": "不能删除自己的账号"})
		return
	}
	target, err := s.Store.GetUserByID(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "用户不存在"})
		return
	}
	var req struct {
		Confirm string `json:"confirm"`
	}
	_ = c.ShouldBindJSON(&req)
	if req.Confirm != target.Username {
		c.JSON(http.StatusBadRequest, gin.H{"code": "confirm_required", "message": "请回填用户名以确认删除"})
		return
	}
	if target.Role == "admin" {
		if n, err := s.Store.CountAdmins(); err == nil && n <= 1 {
			c.JSON(http.StatusBadRequest, gin.H{"code": "last_admin", "message": "至少保留一个管理员"})
			return
		}
	}
	if err := s.Store.AdminDeleteUser(id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	// 尽力清理该用户的 git 裸库目录（包体保留，便于追溯）
	s.removeUserRepos(target.Username)
	// 硬删用户后同步清理其技能于 hub.git（B-2/M-3）：按当前公开集合对账，
	// 被删用户的技能子树（无论此前公开与否）与其它残留一并清除并重建单提交快照；
	// 同时失效全库 ZIP 缓存（B-1）
	s.pruneHubResidue()
	s.invalidateHubZipCache()
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// ---------------------------------------------------------------- 技能

func (s *Server) handleAdminSkills(c *gin.Context) {
	// AC1 后台分页筛选（分页与筛选相互独立）：带 page/size/q/visibility 参数时返回
	// {items,total,page,size} 信封；不带参数保持旧契约（{items,total} 全量）。
	q := c.Query("q")
	visibility := c.Query("visibility")
	if visibility != "public" && visibility != "private" {
		visibility = ""
	}
	if q == "" && visibility == "" && c.Query("page") == "" && c.Query("size") == "" {
		skills, err := s.Store.AdminListSkills()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"items": skills, "total": len(skills)})
		return
	}
	page := atoiOr(c.Query("page"), 1)
	size := atoiOr(c.Query("size"), 20)
	skills, total, err := s.Store.AdminListSkillsFiltered(q, visibility, page, size)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": skills, "total": total, "page": page, "size": size})
}

func (s *Server) handleAdminSetVisibility(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Visibility string `json:"visibility"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (req.Visibility != "public" && req.Visibility != "private") {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "visibility 须为 public 或 private"})
		return
	}
	sk, err := s.Store.GetSkillByID(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "技能不存在"})
		return
	}
	if err := s.Store.UpdateSkillMeta(id, sk.DisplayName, sk.Description, sk.CategorySlug, req.Visibility); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	// 可见性翻转 → 立即同步公共镜像（AC2/D6），置脏 hub.git 对账（M1）
	if req.Visibility != sk.Visibility {
		s.syncHubAfterVisibilityFlip(sk, req.Visibility)
	}
	// 主动失效全库 ZIP 缓存（B-1）
	s.invalidateHubZipCache()
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) handleAdminDeleteSkill(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	sk, err := s.Store.GetSkillByID(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "技能不存在"})
		return
	}
	if err := s.Store.AdminDeleteSkill(id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	// 软删后立即退出匿名可读的公共镜像（AC2/D6），置脏 hub.git 对账（M1），
	// 并主动失效全库 ZIP 缓存（B-1）
	if sk.Visibility == "public" {
		_ = s.Mirror.RemoveFromHub(sk.Owner, sk.Name)
		s.markHubDirty()
	}
	s.invalidateHubZipCache()
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// ---------------------------------------------------------------- 辅助

const pwdAlphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// randomPassword 生成免混淆口令（去除 0/O/1/l/I 等易混字符）。
func randomPassword(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "skillhub-Temp-2026"
	}
	for i := range buf {
		buf[i] = pwdAlphabet[int(buf[i])%len(pwdAlphabet)]
	}
	return string(buf)
}

// removeUserRepos 尽力清理用户 git 裸库目录（<repos>/<username>）；失败不影响主流程。
func (s *Server) removeUserRepos(username string) {
	if s.ReposDir == "" || username == "" || strings.ContainsAny(username, "/\\.") {
		return
	}
	_ = os.RemoveAll(filepath.Join(s.ReposDir, username))
}
