package api

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"skillhub/internal/model"
	"skillhub/internal/pkg"
	"skillhub/internal/store"
)

// ---------------------------------------------------------------- 列表/详情/搜索

func (s *Server) handleListSkills(c *gin.Context) {
	// AC1：搜索条件 q/category/tags/sort/page 随 URL 恢复；保留旧参数名 query 兼容。
	query := c.Query("q")
	if query == "" {
		query = c.Query("query")
	}
	f := store.SkillFilter{
		Query:    query,
		Category: c.Query("category"),
		Sort:     c.Query("sort"),
		Page:     atoiOr(c.Query("page"), 1),
		Size:     atoiOr(c.Query("size"), 20),
	}
	if t := c.Query("tags"); t != "" {
		f.Tags = strings.Split(t, ",")
	}
	items, total, err := s.Store.ListSkills(f)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total, "page": f.Page, "size": f.Size})
}

func (s *Server) handleMySkills(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	f := store.SkillFilter{
		Query: c.Query("query"),
		Sort:  c.Query("sort"),
		Page:  atoiOr(c.Query("page"), 1),
		Size:  atoiOr(c.Query("size"), 50),
	}
	items, total, err := s.Store.ListMySkills(u.ID, f)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total, "page": f.Page, "size": f.Size})
}

// canRead 私有技能可见性判定（非作者一律 404，不暴露存在性）。
func (s *Server) canRead(c *gin.Context, sk *model.Skill) bool {
	if sk.Visibility == "public" {
		return true
	}
	u := currentUser(c)
	return u != nil && (u.ID == sk.OwnerID || isAdmin(u))
}

func (s *Server) loadSkill(c *gin.Context) (*model.Skill, bool) {
	sk, err := s.Store.GetSkillByOwnerName(c.Param("owner"), c.Param("name"), false)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "技能不存在"})
		return nil, false
	}
	// PAT 可读私有包（owner 本人令牌；admin PAT 与 canRead/repoACL 矩阵一致放行，M-2）
	if sk.Visibility != "public" && currentUser(c) == nil {
		if h := c.GetHeader("Authorization"); len(h) > 7 && h[:7] == "Bearer " {
			if uid, err := s.Store.VerifyToken(h[7:]); err == nil {
				if uid == sk.OwnerID {
					c.Set("user", &model.User{ID: uid})
				} else if au, aerr := s.Store.GetUserByID(uid); aerr == nil && isAdmin(au) {
					c.Set("user", au)
				}
			}
		}
	}
	if !s.canRead(c, sk) {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "技能不存在"})
		return nil, false
	}
	return sk, true
}

func (s *Server) handleGetSkill(c *gin.Context) {
	s.optionalSession()(c)
	if c.IsAborted() {
		return
	}
	sk, ok := s.loadSkill(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, sk)
}

func (s *Server) handleVersions(c *gin.Context) {
	s.optionalSession()(c)
	if c.IsAborted() {
		return
	}
	sk, ok := s.loadSkill(c)
	if !ok {
		return
	}
	vs, err := s.Store.ListVersions(sk.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	c.JSON(http.StatusOK, vs)
}

func (s *Server) handleFiles(c *gin.Context) {
	s.optionalSession()(c)
	if c.IsAborted() {
		return
	}
	sk, ok := s.loadSkill(c)
	if !ok {
		return
	}
	ver := c.Query("version")
	v, err := s.resolveVersion(sk, ver)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "版本不存在"})
		return
	}
	files, err := pkg.ListTree(v.TreePath)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	c.JSON(http.StatusOK, files)
}

func (s *Server) handleRaw(c *gin.Context) {
	s.optionalSession()(c)
	if c.IsAborted() {
		return
	}
	sk, ok := s.loadSkill(c)
	if !ok {
		return
	}
	v, err := s.resolveVersion(sk, c.Query("version"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "版本不存在"})
		return
	}
	rel := strings.TrimPrefix(c.Param("path"), "/")
	data, err := pkg.ReadTreeFile(v.TreePath, rel)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "文件不存在"})
		return
	}
	if len(data) > 2<<20 {
		data = data[:2<<20]
	}
	c.Data(http.StatusOK, "text/plain; charset=utf-8", data)
}

func (s *Server) resolveVersion(sk *model.Skill, version string) (*model.SkillVersion, error) {
	if version == "" {
		if sk.LatestVersion == "" {
			return nil, store.ErrNotFound
		}
		return s.Store.GetVersion(sk.ID, sk.LatestVersion)
	}
	return s.Store.GetVersion(sk.ID, version)
}

// ---------------------------------------------------------------- 下载/统计/latest

func (s *Server) handleDownload(c *gin.Context) {
	s.optionalSession()(c)
	if c.IsAborted() {
		return
	}
	sk, ok := s.loadSkill(c)
	if !ok {
		return
	}
	format := c.Query("format")
	if format == "" {
		format = "zip"
	}
	v, err := s.resolveVersion(sk, c.Query("version"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "版本不存在"})
		return
	}
	// 计数（同 IP+技能 1h 去重；03 §4.5）
	var uid *int64
	if u := currentUser(c); u != nil {
		uid = &u.ID
	}
	source := c.Query("src")
	if source != "cli" && source != "api" && source != "hub" {
		source = "web"
	}
	if _, err := s.Store.RecordDownload(sk.ID, v.ID, uid, hashIP(s.IPSalt, c.ClientIP()), source); err != nil {
		_ = err // 统计失败不阻塞下载
	}
	base := sk.Owner + "-" + sk.Name + "-" + v.Version
	switch format {
	case "tgz", "tar.gz":
		c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.tar.gz"`, base))
		c.Header("Content-Type", "application/gzip")
		if err := pkg.BuildTarGzFromTree(v.TreePath, c.Writer); err != nil {
			return
		}
	default:
		data, err := os.ReadFile(v.PkgPath)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
			return
		}
		c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, base))
		c.Data(http.StatusOK, "application/zip", data)
	}
}

func (s *Server) handleLatest(c *gin.Context) {
	// D1 修复：/latest 与详情一致走 optionalSession——作者会话 Cookie 可读自己的私有技能
	// （此前 Cookie 身份进不了 loadSkill 的 canRead，PAT 路径经兜底却正常）。
	s.optionalSession()(c)
	if c.IsAborted() {
		return
	}
	sk, ok := s.loadSkill(c)
	if !ok {
		return
	}
	v, err := s.resolveVersion(sk, "")
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "无版本"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"version": v.Version, "sha256": v.SHA256, "size_bytes": v.SizeBytes, "created_at": v.CreatedAt})
}

func (s *Server) handleStats(c *gin.Context) {
	s.optionalSession()(c)
	if c.IsAborted() {
		return
	}
	sk, ok := s.loadSkill(c)
	if !ok {
		return
	}
	total, last30, byVersion, err := s.Store.StatsFor(sk.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	if last30 == nil {
		last30 = []store.DayCount{}
	}
	if byVersion == nil {
		byVersion = []store.VersionCount{}
	}
	c.JSON(http.StatusOK, gin.H{"total": total, "last30": last30, "by_version": byVersion})
}

// ---------------------------------------------------------------- 发布/编辑/回滚/删除/元数据

func (s *Server) handlePublish(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	file, err := c.FormFile("package")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "缺少 package 文件"})
		return
	}
	if file.Size > pkg.MaxPackageSize {
		c.JSON(http.StatusBadRequest, gin.H{"code": "too_large", "message": "包体超过 20MB 上限"})
		return
	}
	f, err := file.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "文件读取失败"})
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, pkg.MaxPackageSize+1))
	if err != nil || len(data) > pkg.MaxPackageSize {
		c.JSON(http.StatusBadRequest, gin.H{"code": "too_large", "message": "包体超过 20MB 上限"})
		return
	}
	parsed, err := pkg.Ingest(data, file.Filename)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_package", "message": err.Error()})
		return
	}
	name := strings.TrimSpace(c.PostForm("name"))
	if name == "" {
		name = parsed.Name
	}
	if err := pkg.ValidateName(name); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_name", "message": err.Error()})
		return
	}
	version := strings.TrimSpace(c.PostForm("version"))
	if version == "" {
		version = "0.1.0"
	}
	if err := pkg.ValidateVersion(version); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_version", "message": err.Error()})
		return
	}
	displayName := c.PostForm("display_name")
	description := c.PostForm("description")
	if description == "" {
		description = parsed.Description
	}
	if displayName == "" {
		displayName = name
	}
	visibility := c.PostForm("visibility")
	if visibility != "private" {
		visibility = "public"
	}
	changelog := c.PostForm("changelog")
	if changelog == "" {
		changelog = "首次发布"
	}
	var tagNames []string
	if t := c.PostForm("tags"); t != "" {
		tagNames = strings.Split(t, ",")
	}
	category := c.PostForm("category")

	// 已存在则校验归属并追加版本；否则新建
	sk, err := s.Store.GetSkillByOwnerName(u.Username, name, false)
	if err == nil {
		if sk.OwnerID != u.ID && !isAdmin(u) {
			c.JSON(http.StatusConflict, gin.H{"code": "name_taken", "message": "同类名技能已存在且不属于你"})
			return
		}
	} else {
		id, err := s.Store.CreateSkill(u.ID, name, displayName, description, category, visibility)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
			return
		}
		sk, err = s.Store.GetSkillByID(id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
			return
		}
	}
	if _, err := s.Store.GetVersion(sk.ID, version); err == nil {
		c.JSON(http.StatusConflict, gin.H{"code": "version_exists", "message": "该版本号已存在"})
		return
	}
	v, perr := s.persistVersion(sk, u, version, changelog, data, parsed, tagNames)
	if perr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "版本落盘失败: " + perr.Error()})
		return
	}
	// git 双库镜像（失败仅告警，数据已在卷内；hub 按可见性过滤，D6）
	var warnings []string
	if err := s.Mirror.UpdateSkillRepo(sk.Owner, sk.Name, version, v.TreePath); err != nil {
		warnings = append(warnings, "git 单包库更新失败: "+err.Error())
	}
	if err := s.syncHub(sk, version, v.TreePath); err != nil {
		warnings = append(warnings, "git 全库更新失败: "+err.Error())
	}
	if warnings == nil {
		warnings = []string{}
	}
	fresh, _ := s.Store.GetSkillByID(sk.ID)
	c.JSON(http.StatusOK, gin.H{"skill": fresh, "warnings": warnings})
}

// syncHub 按可见性同步全库汇总库（D6）：公开技能进 hub.git；私有技能绝不入库，
// 且若历史版本曾将其镜像进 hub（转私残留）则立即清除（AC2「私有化立即从公共数据移除」）。
// 写操作后置脏 hub.git 对账标记（M1）。
func (s *Server) syncHub(sk *model.Skill, version, treePath string) error {
	s.markHubDirty()
	if sk.Visibility != "public" {
		return s.Mirror.RemoveFromHub(sk.Owner, sk.Name)
	}
	return s.Mirror.UpdateHub(sk.Owner, sk.Name, version, treePath)
}

// syncHubAfterVisibilityFlip 可见性翻转后的公共镜像同步：转私立即移除，转公开补入最新树。
func (s *Server) syncHubAfterVisibilityFlip(sk *model.Skill, newVisibility string) {
	s.markHubDirty()
	if newVisibility == "public" {
		if latest, err := s.Store.GetVersion(sk.ID, sk.LatestVersion); err == nil && latest != nil {
			_ = s.Mirror.UpdateHub(sk.Owner, sk.Name, latest.Version, latest.TreePath)
		}
		return
	}
	_ = s.Mirror.RemoveFromHub(sk.Owner, sk.Name)
}

// persistVersion 落盘版本目录（pkg.zip + tree/）并写 DB。
func (s *Server) persistVersion(sk *model.Skill, u *model.User, version, changelog string, pkgData []byte, parsed *pkg.Parsed, tagNames []string) (*model.SkillVersion, error) {
	base := filepath.Join(s.DataDir, "packages", sk.Owner, sk.Name, version)
	treeDir := filepath.Join(base, "tree")
	if err := os.MkdirAll(treeDir, 0o755); err != nil {
		return nil, err
	}
	if err := parsed.SaveTree(treeDir, pkgData); err != nil {
		return nil, fmt.Errorf("解压失败: %w", err)
	}
	pkgPath := filepath.Join(base, "pkg.zip")
	if err := os.WriteFile(pkgPath, pkgData, 0o644); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(pkgData)
	v := &model.SkillVersion{
		SkillID:     sk.ID,
		Version:     version,
		Changelog:   changelog,
		SizeBytes:   int64(len(pkgData)),
		SHA256:      hex.EncodeToString(sum[:]),
		PkgPath:     pkgPath,
		TreePath:    treeDir,
		Flags:       parsed.Flags,
		Frontmatter: parsed.Frontmatter,
		CreatedBy:   u.ID,
	}
	vid, err := s.Store.CreateVersion(v, parsed.Body, tagNames)
	if err != nil {
		return nil, err
	}
	v.ID = vid
	return v, nil
}

func (s *Server) handleSaveEdit(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	sk, err := s.Store.GetSkillByOwnerName(c.Param("owner"), c.Param("name"), false)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "技能不存在"})
		return
	}
	if sk.OwnerID != u.ID && !isAdmin(u) {
		c.JSON(http.StatusForbidden, gin.H{"code": "forbidden", "message": "只有作者可编辑"})
		return
	}
	var req struct {
		Version   string `json:"version"`
		Changelog string `json:"changelog"`
		SkillMD   string `json:"skill_md"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "参数错误"})
		return
	}
	if err := pkg.ValidateVersion(req.Version); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_version", "message": err.Error()})
		return
	}
	if _, err := s.Store.GetVersion(sk.ID, req.Version); err == nil {
		c.JSON(http.StatusConflict, gin.H{"code": "version_exists", "message": "该版本号已存在"})
		return
	}
	// 校验新 SKILL.md frontmatter
	fm, body, err := pkg.ParseFrontmatter([]byte(req.SkillMD))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_skill_md", "message": err.Error()})
		return
	}
	fmName, _, err := pkg.ValidateFrontmatter(fm)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_skill_md", "message": err.Error()})
		return
	}
	if fmName != sk.Name {
		c.JSON(http.StatusBadRequest, gin.H{"code": "name_mismatch", "message": fmt.Sprintf("frontmatter.name=%s 与技能名 %s 不一致", fmName, sk.Name)})
		return
	}
	// 基于最新版本树复制并覆盖 SKILL.md
	latest, err := s.resolveVersion(sk, "")
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"code": "no_version", "message": "无历史版本"})
		return
	}
	newTree := filepath.Join(s.DataDir, "packages", sk.Owner, sk.Name, req.Version, "tree")
	if err := pkg.CopyTree(latest.TreePath, newTree); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	if err := os.WriteFile(filepath.Join(newTree, "SKILL.md"), []byte(req.SkillMD), 0o644); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	zipData, err := pkg.BuildZipFromTree(newTree)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	flags, _ := pkg.ScanFlags(newTree)
	changelog := req.Changelog
	if changelog == "" {
		changelog = "在线编辑更新"
	}
	v := &model.SkillVersion{
		SkillID: sk.ID, Version: req.Version, Changelog: changelog,
		SizeBytes: int64(len(zipData)), SHA256: sha256Hex(zipData),
		PkgPath:  filepath.Join(s.DataDir, "packages", sk.Owner, sk.Name, req.Version, "pkg.zip"),
		TreePath: newTree, Flags: flags, Frontmatter: fm, CreatedBy: u.ID,
	}
	if err := os.WriteFile(v.PkgPath, zipData, 0o644); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	// 继承现有标签
	if _, err := s.Store.CreateVersion(v, body, sk.Tags); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "版本写入失败: " + err.Error()})
		return
	}
	if err := s.Mirror.UpdateSkillRepo(sk.Owner, sk.Name, req.Version, newTree); err != nil {
		_ = err
	}
	_ = s.syncHub(sk, req.Version, newTree) // hub 按可见性过滤（D6）
	c.JSON(http.StatusOK, gin.H{"version": req.Version})
}

func (s *Server) handleRollback(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	sk, err := s.Store.GetSkillByOwnerName(c.Param("owner"), c.Param("name"), false)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "技能不存在"})
		return
	}
	if sk.OwnerID != u.ID && !isAdmin(u) {
		c.JSON(http.StatusForbidden, gin.H{"code": "forbidden", "message": "只有作者可回滚"})
		return
	}
	target, err := s.Store.GetVersion(sk.ID, c.Param("version"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "目标版本不存在"})
		return
	}
	// 新版本号：请求指定或 patch+1（02-原型设计 F6）
	var newVer string
	var req struct {
		Version string `json:"version"`
	}
	_ = c.ShouldBindJSON(&req)
	if req.Version != "" {
		newVer = req.Version
	} else {
		newVer = bumpPatch(sk.LatestVersion)
	}
	if err := pkg.ValidateVersion(newVer); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_version", "message": err.Error()})
		return
	}
	if _, err := s.Store.GetVersion(sk.ID, newVer); err == nil {
		c.JSON(http.StatusConflict, gin.H{"code": "version_exists", "message": "该版本号已存在"})
		return
	}
	base := filepath.Join(s.DataDir, "packages", sk.Owner, sk.Name, newVer)
	treeDir := filepath.Join(base, "tree")
	if err := pkg.CopyTree(target.TreePath, treeDir); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	pkgPath := filepath.Join(base, "pkg.zip")
	data, err := os.ReadFile(target.PkgPath)
	if err != nil {
		// 老包缺失则由树重建
		if data, err = pkg.BuildZipFromTree(treeDir); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
			return
		}
	}
	if err := os.WriteFile(pkgPath, data, 0o644); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	flags, _ := pkg.ScanFlags(treeDir)
	rid := target.ID
	v := &model.SkillVersion{
		SkillID: sk.ID, Version: newVer,
		Changelog: "rollback → v" + target.Version,
		SizeBytes: int64(len(data)), SHA256: sha256Hex(data),
		PkgPath: pkgPath, TreePath: treeDir, Flags: flags,
		Frontmatter: target.Frontmatter, IsRollbackOf: &rid, CreatedBy: u.ID,
	}
	if _, err := s.Store.CreateVersion(v, "", sk.Tags); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "回滚失败: " + err.Error()})
		return
	}
	_ = s.Mirror.UpdateSkillRepo(sk.Owner, sk.Name, newVer, treeDir)
	_ = s.syncHub(sk, newVer, treeDir) // hub 按可见性过滤（D6）
	c.JSON(http.StatusOK, gin.H{"version": newVer})
}

func (s *Server) handleUpdateMeta(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	sk, err := s.Store.GetSkillByOwnerName(c.Param("owner"), c.Param("name"), false)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "技能不存在"})
		return
	}
	if sk.OwnerID != u.ID && !isAdmin(u) {
		c.JSON(http.StatusForbidden, gin.H{"code": "forbidden", "message": "只有作者可修改"})
		return
	}
	var req struct {
		DisplayName string   `json:"display_name"`
		Description string   `json:"description"`
		Category    string   `json:"category"`
		Tags        []string `json:"tags"`
		Visibility  string   `json:"visibility"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "参数错误"})
		return
	}
	// visibility 缺省时保留原值（M7：此前缺省会把私有技能静默翻回公开）
	visibility := sk.Visibility
	if req.Visibility == "public" || req.Visibility == "private" {
		visibility = req.Visibility
	}
	desc := req.Description
	if desc == "" {
		desc = sk.Description
	}
	dn := req.DisplayName
	if dn == "" {
		dn = sk.DisplayName
	}
	if err := s.Store.UpdateSkillMeta(sk.ID, dn, desc, req.Category, visibility); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	if err := s.Store.SetSkillTags(sk.ID, req.Tags); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "标签写入失败"})
		return
	}
	// 元数据/标签变更同步刷新 FTS 索引（M7：此前 display_name/description/tags 修改后全文检索结果陈旧）
	if err := s.Store.RefreshSkillFTS(sk.ID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	// 主动失效全库 ZIP 缓存（B-1）
	s.invalidateHubZipCache()
	// 可见性翻转 → 立即同步公共镜像（AC2/D6：转私移出 hub.git，转公开补入最新树）
	if visibility != sk.Visibility {
		s.syncHubAfterVisibilityFlip(sk, visibility)
	}
	fresh, _ := s.Store.GetSkillByID(sk.ID)
	c.JSON(http.StatusOK, fresh)
}

func (s *Server) handleDeleteSkill(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	sk, err := s.Store.GetSkillByOwnerName(c.Param("owner"), c.Param("name"), false)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "技能不存在"})
		return
	}
	if sk.OwnerID != u.ID && !isAdmin(u) {
		c.JSON(http.StatusForbidden, gin.H{"code": "forbidden", "message": "只有作者或管理员可删除"})
		return
	}
	if err := s.Store.SoftDeleteSkill(sk.ID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	// 软删后立即退出匿名可读的公共镜像（AC2/D5/D6），并失效全库 ZIP 缓存（B-1）
	if sk.Visibility == "public" {
		_ = s.Mirror.RemoveFromHub(sk.Owner, sk.Name)
		s.markHubDirty()
	}
	s.invalidateHubZipCache()
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// ---------------------------------------------------------------- 全库/字典/工具

func (s *Server) handleHubDownload(c *gin.Context) {
	// 缓存键（B-1）：当前公开最新树集合 (owner,name,version) 序列的 SHA-256 签名。
	// 可见性翻转/软删/硬删用户都会改变集合 → 签名变化 → 重建；写路径另主动删 meta 双保险。
	// 构建全程持锁，防止并发下载触发并行重建损坏包体（B-1）。
	entries, err := s.Store.ListPublicLatestTrees()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	sig := hubEntriesSignature(entries)
	cachePath := filepath.Join(s.DataDir, "hub.zip")
	metaPath := cachePath + ".meta"
	s.hubZipMu.Lock()
	meta, _ := os.ReadFile(metaPath)
	if strings.TrimSpace(string(meta)) != sig || len(entries) == 0 {
		if err := buildHubZip(entries, cachePath); err != nil {
			s.hubZipMu.Unlock()
			c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "全库打包失败"})
			return
		}
		_ = os.WriteFile(metaPath, []byte(sig), 0o644)
		if len(entries) > 0 {
			var uid *int64
			_, _ = s.Store.RecordDownload(0, 0, uid, hashIP(s.IPSalt, c.ClientIP()), "hub")
		}
	}
	s.hubZipMu.Unlock()
	data, err := os.ReadFile(cachePath)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "全库包不可用"})
		return
	}
	c.Header("Content-Disposition", `attachment; filename="hub.zip"`)
	c.Data(http.StatusOK, "application/zip", data)
}

// hubEntriesSignature 对公开技能集合 (owner,name,version) 序列计算 SHA-256 签名（B-1）。
// \x00 分隔字段、\x1e 分隔条目：任一技能新增/移除/版本变化都会改变签名。
func hubEntriesSignature(entries []store.HubEntry) string {
	h := sha256.New()
	for _, e := range entries {
		_, _ = io.WriteString(h, e.Owner+"\x00"+e.Name+"\x00"+e.Version+"\x1e")
	}
	return hex.EncodeToString(h.Sum(nil))
}

// invalidateHubZipCache 主动失效全库 ZIP 缓存（B-1）：仅删 meta 文件，
// 下次下载按当前公开集合签名重建。可见性翻转/软删/硬删用户后调用。
func (s *Server) invalidateHubZipCache() {
	if s.DataDir == "" {
		return
	}
	s.hubZipMu.Lock()
	_ = os.Remove(filepath.Join(s.DataDir, "hub.zip.meta"))
	s.hubZipMu.Unlock()
}

func buildHubZip(entries []store.HubEntry, cachePath string) error {
	tmp := cachePath + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer os.Remove(tmp) // 成功后 Rename 会使其失效
	zw := zip.NewWriter(f)
	for _, e := range entries {
		prefix := "skills/" + e.Owner + "/" + e.Name + "/"
		err := filepath.WalkDir(e.TreePath, func(p string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if d.IsDir() {
				return nil
			}
			rel, rerr := filepath.Rel(e.TreePath, p)
			if rerr != nil {
				return rerr
			}
			w, zerr := zw.Create(prefix + filepath.ToSlash(rel))
			if zerr != nil {
				return zerr
			}
			content, rerr := os.ReadFile(p)
			if rerr != nil {
				return rerr
			}
			_, werr = w.Write(content)
			return werr
		})
		if err != nil {
			zw.Close()
			f.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, cachePath)
}

func (s *Server) handleTags(c *gin.Context) {
	// 公共标签字典：仅公开未删除技能使用过的标签（AC2/D4/D5——私有技能独占标签不得暴露）
	tags, err := s.Store.ListPublicTags()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	c.JSON(http.StatusOK, tags)
}

func (s *Server) handleCategories(c *gin.Context) {
	cats, err := s.Store.ListCategories()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	c.JSON(http.StatusOK, cats)
}

func atoiOr(s string, def int) int {
	if v, err := strconv.Atoi(s); err == nil && v > 0 {
		return v
	}
	return def
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func bumpPatch(v string) string {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return "0.0.1"
	}
	n, err := strconv.Atoi(parts[2])
	if err != nil {
		return v
	}
	parts[2] = strconv.Itoa(n + 1)
	return strings.Join(parts, ".")
}
