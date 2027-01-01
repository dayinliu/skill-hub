// 收藏/评分/榜单/推荐处理器（AC2 契约）。
//
// 前端契约（均在 /api/v1 下）：
//
//	PUT    /skills/{owner}/{name}/favorite    需登录或 PAT；仅公开未删除技能 → 200 {ok,favorited,favorite_count}
//	DELETE /skills/{owner}/{name}/favorite    同上；幂等（未收藏也 200）
//	PUT    /skills/{owner}/{name}/rating      body {"score":1..5} 整数；自评 403 self_rating_forbidden
//	GET    /skills/{owner}/{name}/interaction 匿名放行 → {favorited:false,rating:null}
//	GET    /my/favorites?page=&size=          → {items,total,page,size}（仅公开未删除）
//	GET    /rankings?metric=downloads|rating&period=7d|30d|all&limit= → {metric,period,from,to,items}
//	GET    /recommendations?skill_id=&page=&size= → {items,total,page,size}
//
// Skill 对象公共响应新增 favorite_count / rating_count / rating_avg（零票 null）。
package api

import (
	"math"
	"net/http"

	"github.com/gin-gonic/gin"

	"skillhub/internal/model"
	"skillhub/internal/store"
)

// interactableSkill 互动前提：公开且未删除的技能。私有/软删/不存在一律 404，
// 不区分原因（不暴露存在性）。作者也不得与自己的私有技能互动（AC2「仅公开未删除技能可互动」）。
func (s *Server) interactableSkill(c *gin.Context) (*model.Skill, bool) {
	sk, err := s.Store.GetSkillByOwnerName(c.Param("owner"), c.Param("name"), false)
	if err != nil || sk.Visibility != "public" {
		c.JSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "技能不存在"})
		return nil, false
	}
	return sk, true
}

// ---------------------------------------------------------------- 收藏

func (s *Server) handleFavoritePut(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	sk, ok := s.interactableSkill(c)
	if !ok {
		return
	}
	if err := s.Store.AddFavorite(u.ID, sk.ID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	cnt, _ := s.Store.CountFavorites(sk.ID)
	c.JSON(http.StatusOK, gin.H{"ok": true, "favorited": true, "favorite_count": cnt})
}

func (s *Server) handleFavoriteDelete(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	sk, ok := s.interactableSkill(c)
	if !ok {
		return
	}
	if err := s.Store.RemoveFavorite(u.ID, sk.ID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	cnt, _ := s.Store.CountFavorites(sk.ID)
	c.JSON(http.StatusOK, gin.H{"ok": true, "favorited": false, "favorite_count": cnt})
}

// handleMyFavorites 个人中心收藏分页。
func (s *Server) handleMyFavorites(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	page := atoiOr(c.Query("page"), 1)
	size := atoiOr(c.Query("size"), 20)
	if size < 1 || size > 100 {
		size = 20
	}
	items, total, err := s.Store.ListFavorites(u.ID, page, size)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total, "page": page, "size": size})
}

// ---------------------------------------------------------------- 评分

func (s *Server) handleRatingPut(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"code": "unauthorized", "message": "未登录"})
		return
	}
	sk, ok := s.interactableSkill(c)
	if !ok {
		return
	}
	// 禁止自评（AC2）
	if sk.OwnerID == u.ID {
		c.JSON(http.StatusForbidden, gin.H{"code": "self_rating_forbidden", "message": "不能给自己的技能评分"})
		return
	}
	var req struct {
		Score *float64 `json:"score"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Score == nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_request", "message": "缺少 score"})
		return
	}
	score := *req.Score
	if score != math.Trunc(score) || score < 1 || score > 5 {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_score", "message": "score 须为 1 至 5 的整数"})
		return
	}
	if err := s.Store.SetRating(u.ID, sk.ID, int(score)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	resp := gin.H{"ok": true, "score": int(score)}
	if avg, n, err := s.Store.SkillRatingAggregate(sk.ID); err == nil {
		resp["rating_count"] = n
		if avg == nil {
			resp["rating_avg"] = nil
		} else {
			resp["rating_avg"] = *avg
		}
	}
	c.JSON(http.StatusOK, resp)
}

// ---------------------------------------------------------------- 个人互动状态

func (s *Server) handleGetInteraction(c *gin.Context) {
	sk, ok := s.interactableSkill(c)
	if !ok {
		return
	}
	resp := gin.H{"favorited": false, "rating": nil}
	if u := currentUser(c); u != nil {
		if fav, err := s.Store.HasFavorite(u.ID, sk.ID); err == nil && fav {
			resp["favorited"] = true
		}
		if score, has, err := s.Store.GetRating(u.ID, sk.ID); err == nil && has {
			resp["rating"] = score
		}
	}
	c.JSON(http.StatusOK, resp)
}

// ---------------------------------------------------------------- 榜单

// handleRankings GET /rankings?metric=downloads|rating&period=7d|30d|all&limit=
func (s *Server) handleRankings(c *gin.Context) {
	metric := c.Query("metric")
	if metric != "downloads" && metric != "rating" {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_metric", "message": "metric 须为 downloads 或 rating"})
		return
	}
	period := c.Query("period")
	if period != "7d" && period != "30d" && period != "all" {
		c.JSON(http.StatusBadRequest, gin.H{"code": "bad_period", "message": "period 须为 7d、30d 或 all"})
		return
	}
	limit := atoiOr(c.Query("limit"), 10)
	items, from, to, err := s.Store.ListRankings(metric, period, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	if items == nil {
		items = []*store.RankingItem{}
	}
	c.JSON(http.StatusOK, gin.H{
		"metric": metric,
		"period": period,
		"from":   from, // all 榜为 null；滚动窗口为 UTC ISO 时间（左闭）
		"to":     to,   // 窗口右开边界
		"items":  items,
	})
}

// ---------------------------------------------------------------- 推荐

// handleRecommendations GET /recommendations?skill_id=&page=&size=
// skill_id 非公开/不存在时降级为冷启动热门（详情页私有技能也可展示推荐）。
// 路由层已挂 s.optionalAuth()，此处不再重复调用（每次重复验签并多写一次 last_used_at）。
func (s *Server) handleRecommendations(c *gin.Context) {
	u := currentUser(c)
	var uid int64
	if u != nil {
		uid = u.ID
	}
	baseID := int64(atoiOr(c.Query("skill_id"), 0))
	if baseID > 0 {
		base, err := s.Store.GetSkillByID(baseID)
		if err != nil || base.Visibility != "public" || base.DeletedAt != nil {
			baseID = 0 // 降级冷启动
		}
	}
	page := atoiOr(c.Query("page"), 1)
	size := atoiOr(c.Query("size"), 10)
	if size < 1 || size > 50 {
		size = 10
	}
	items, total, err := s.Store.ListRecommendations(baseID, uid, page, size)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "内部错误"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total, "page": page, "size": size})
}
