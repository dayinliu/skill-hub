// 收藏/评分/榜单/推荐（AC2 互动契约）。V3 迁移建立的 favorites/ratings 表之上实现；
// 仅公开未删除技能可互动（私有化立即从公共数据与收藏移除展示）。
package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"skillhub/internal/model"
)

// ---------------------------------------------------------------- 收藏

// AddFavorite 收藏（幂等：重复收藏不报错不重复计）。
func (s *Store) AddFavorite(userID, skillID int64) error {
	_, err := s.DB.Exec(`INSERT OR IGNORE INTO favorites(user_id, skill_id, created_at) VALUES (?,?,?)`,
		userID, skillID, nowStr())
	return err
}

// RemoveFavorite 取消收藏（幂等：未收藏时为 no-op）。
func (s *Store) RemoveFavorite(userID, skillID int64) error {
	_, err := s.DB.Exec(`DELETE FROM favorites WHERE user_id=? AND skill_id=?`, userID, skillID)
	return err
}

// HasFavorite 是否已收藏。
func (s *Store) HasFavorite(userID, skillID int64) (bool, error) {
	var one int
	err := s.DB.QueryRow(`SELECT 1 FROM favorites WHERE user_id=? AND skill_id=?`, userID, skillID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// CountFavorites 技能收藏总数（互动响应/计数用）。
func (s *Store) CountFavorites(skillID int64) (int64, error) {
	var n int64
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM favorites WHERE skill_id=?`, skillID).Scan(&n)
	return n, err
}

// SkillRatingAggregate 技能评分聚合：未舍入均分（无票为 nil）与票数。
func (s *Store) SkillRatingAggregate(skillID int64) (*float64, int64, error) {
	var avg sql.NullFloat64
	var n int64
	err := s.DB.QueryRow(`SELECT COUNT(score), AVG(score) FROM ratings WHERE skill_id=?`, skillID).Scan(&n, &avg)
	if err != nil {
		return nil, 0, err
	}
	if !avg.Valid {
		return nil, n, nil
	}
	v := avg.Float64
	return &v, n, nil
}

// ListFavorites 我的收藏分页（AC2「私有化立即从收藏移除展示」：仅含公开未删除技能）。
// 按收藏时间倒序。返回 items/total。
func (s *Store) ListFavorites(userID int64, page, size int) ([]*model.Skill, int64, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	var total int64
	if err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM favorites fav JOIN skills sk ON sk.id=fav.skill_id
		WHERE fav.user_id=? AND sk.deleted_at IS NULL AND sk.visibility='public'`, userID).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := skillSelect + ` JOIN favorites fav ON fav.skill_id=sk.id
		WHERE fav.user_id=? AND sk.deleted_at IS NULL AND sk.visibility='public'
		ORDER BY fav.created_at DESC, sk.id DESC LIMIT ? OFFSET ?`
	rows, err := s.DB.Query(q, userID, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out, err := scanSkillRows(rows)
	if err != nil {
		return nil, 0, err
	}
	if err := s.attachTags(out); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func scanSkillRows(rows *sql.Rows) ([]*model.Skill, error) {
	out := []*model.Skill{} // 空结果序列化为 [] 而非 null（契约一致性）
	for rows.Next() {
		sk, err := scanSkill(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sk)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- 评分

// SetRating 打分/改票（每人每技能一票，可改；整数 1–5 由 CHECK 与调用方双重约束）。
func (s *Store) SetRating(userID, skillID int64, score int) error {
	now := nowStr()
	_, err := s.DB.Exec(`
		INSERT INTO ratings(user_id, skill_id, score, created_at, updated_at) VALUES (?,?,?,?,?)
		ON CONFLICT(user_id, skill_id)
		DO UPDATE SET score=excluded.score, updated_at=excluded.updated_at`,
		userID, skillID, score, now, now)
	return err
}

// GetRating 个人当前评分；无票返回 (0, false, nil)。
func (s *Store) GetRating(userID, skillID int64) (int, bool, error) {
	var score int
	err := s.DB.QueryRow(`SELECT score FROM ratings WHERE user_id=? AND skill_id=?`, userID, skillID).Scan(&score)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return score, true, nil
}

// ---------------------------------------------------------------- 榜单

// RankingItem 榜单条目：技能字段平铺 + rank/value/votes/latest_at（AC2「展示时间范围和票数」）。
type RankingItem struct {
	model.Skill
	Rank     int        `json:"rank"`
	Value    float64    `json:"value"`               // downloads 榜=下载次数；rating 榜=未舍入均分
	Votes    int64      `json:"votes"`               // 评分票数（downloads 榜恒 0）
	LatestAt *time.Time `json:"latest_at,omitempty"` // 窗口内最新事件时间
}

// ListRankings 排行榜。metric=downloads|rating，period=7d|30d|all。
// UTC 滚动窗口左闭右开 [now-period, now)；总榜（all）沿用累计值。
// 下载榜按已去重单技能事件计数；评分榜按最新投票时间入窗，未舍入均分、票数降序，
// 无票不入榜；同分同票或同下载数按技能 ID 升序。仅公开未删除技能。
func (s *Store) ListRankings(metric, period string, limit int) ([]*RankingItem, *time.Time, *time.Time, error) {
	if limit < 1 || limit > 50 {
		limit = 10
	}
	var from, to *time.Time
	if period != "all" {
		now := time.Now().UTC().Truncate(time.Second)
		days := 7
		if period == "30d" {
			days = 30
		}
		t := now.AddDate(0, 0, -days)
		// 事件时间按 RFC3339 秒粒度落库（nowStr），右开边界若取当前时刻会排除
		// 与查询同秒的事件（评分后立刻看榜单出现瞬时空窗）；取下一整秒覆盖当前秒。
		u := now.Add(time.Second)
		from, to = &t, &u
	}
	var rows *sql.Rows
	var err error
	switch {
	case metric == "downloads" && from != nil:
		q := skillCols + `, COUNT(d.id), 0, MAX(d.created_at)
			FROM skills sk
			JOIN users u ON u.id = sk.owner_id
			LEFT JOIN categories c ON c.id = sk.category_id
			LEFT JOIN skill_versions lv ON lv.id = sk.latest_version_id
			JOIN downloads d ON d.skill_id=sk.id AND d.created_at >= ? AND d.created_at < ?
			WHERE sk.deleted_at IS NULL AND sk.visibility='public'
			GROUP BY sk.id
			ORDER BY COUNT(d.id) DESC, sk.id ASC LIMIT ?`
		rows, err = s.DB.Query(q, from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339), limit)
	case metric == "downloads":
		q := skillCols + `, sk.download_count, 0, NULL
			FROM skills sk
			JOIN users u ON u.id = sk.owner_id
			LEFT JOIN categories c ON c.id = sk.category_id
			LEFT JOIN skill_versions lv ON lv.id = sk.latest_version_id
			WHERE sk.deleted_at IS NULL AND sk.visibility='public' AND sk.download_count > 0
			ORDER BY sk.download_count DESC, sk.id ASC LIMIT ?`
		rows, err = s.DB.Query(q, limit)
	case from != nil:
		// 评分榜：按技能最新投票时间（updated_at）入窗
		q := skillCols + `, AVG(r.score), COUNT(r.score), MAX(r.updated_at)
			FROM skills sk
			JOIN users u ON u.id = sk.owner_id
			LEFT JOIN categories c ON c.id = sk.category_id
			LEFT JOIN skill_versions lv ON lv.id = sk.latest_version_id
			JOIN ratings r ON r.skill_id=sk.id
			WHERE sk.deleted_at IS NULL AND sk.visibility='public'
			GROUP BY sk.id
			HAVING MAX(r.updated_at) >= ? AND MAX(r.updated_at) < ?
			ORDER BY AVG(r.score) DESC, COUNT(r.score) DESC, sk.id ASC LIMIT ?`
		rows, err = s.DB.Query(q, from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339), limit)
	default:
		q := skillCols + `, AVG(r.score), COUNT(r.score), MAX(r.updated_at)
			FROM skills sk
			JOIN users u ON u.id = sk.owner_id
			LEFT JOIN categories c ON c.id = sk.category_id
			LEFT JOIN skill_versions lv ON lv.id = sk.latest_version_id
			JOIN ratings r ON r.skill_id=sk.id
			WHERE sk.deleted_at IS NULL AND sk.visibility='public'
			GROUP BY sk.id
			ORDER BY AVG(r.score) DESC, COUNT(r.score) DESC, sk.id ASC LIMIT ?`
		rows, err = s.DB.Query(q, limit)
	}
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	out := []*RankingItem{} // 空结果序列化为 [] 而非 null
	rank := 0
	for rows.Next() {
		rank++
		it, err := scanRankingRow(rows)
		if err != nil {
			return nil, nil, nil, err
		}
		it.Rank = rank
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	// 批量补标签
	skills := make([]*model.Skill, 0, len(out))
	for _, it := range out {
		skills = append(skills, &it.Skill)
	}
	if err := s.attachTags(skills); err != nil {
		return nil, nil, nil, err
	}
	return out, from, to, nil
}

func scanRankingRow(row interface{ Scan(...any) error }) (*RankingItem, error) {
	it := &RankingItem{}
	var created, updated, deleted string
	var ratingAvg sql.NullFloat64
	var latest sql.NullString
	err := row.Scan(&it.Skill.ID, &it.Skill.OwnerID, &it.Skill.Owner, &it.Skill.Name, &it.Skill.DisplayName,
		&it.Skill.Description, &it.Skill.Category, &it.Skill.CategorySlug, &it.Skill.Visibility,
		&it.Skill.LatestVersion, &it.Skill.DownloadCount, &it.Skill.VersionCount,
		&created, &updated, &deleted,
		&it.Skill.FavoriteCount, &it.Skill.RatingCount, &ratingAvg,
		&it.Value, &it.Votes, &latest)
	if err != nil {
		return nil, err
	}
	if ratingAvg.Valid {
		v := ratingAvg.Float64
		it.Skill.RatingAvg = &v
	}
	it.Skill.CreatedAt = parseTime(created)
	it.Skill.UpdatedAt = parseTime(updated)
	if deleted != "" {
		t := parseTime(deleted)
		it.Skill.DeletedAt = &t
	}
	it.Skill.Tags = []string{}
	if latest.Valid && latest.String != "" {
		t := parseTime(latest.String)
		it.LatestAt = &t
	}
	return it, nil
}

// ---------------------------------------------------------------- 推荐

// ListRecommendations 推荐列表（AC2）。baseSkillID>0 时按「同类、标签重合数、收藏偏好、
// 下载量」依次排序；=0 冷启动取热门（收藏偏好、下载量）。排除基准技能与
// excludeUserID 已收藏技能；不使用他人个体偏好（收藏偏好=聚合收藏数）。
// 仅公开未删除技能。ID 升序破同分。返回 items/total。
func (s *Store) ListRecommendations(baseSkillID, excludeUserID int64, page, size int) ([]*model.Skill, int64, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 50 {
		size = 10
	}
	where := []string{"sk.deleted_at IS NULL", "sk.visibility='public'", "sk.id<>?"}
	countArgs := []any{baseSkillID}
	if excludeUserID > 0 {
		where = append(where, `sk.id NOT IN (SELECT skill_id FROM favorites WHERE user_id=?)`)
		countArgs = append(countArgs, excludeUserID)
	}
	whereSQL := "WHERE " + strings.Join(where, " AND ")

	// 冷启动：收藏数、下载量降序
	order := `(SELECT COUNT(*) FROM favorites f3 WHERE f3.skill_id=sk.id) DESC, sk.download_count DESC, sk.id ASC`
	orderArgs := []any{}
	if baseSkillID > 0 {
		// 基准推荐：同类 → 标签重合数 → 收藏偏好 → 下载量，ID 升序破同分。
		// 同类判定 COALESCE(...,0)（M3）：未分类候选 c.id IS NULL 时三值逻辑比较得 NULL，
		// 裸比较在 DESC 下会排到所有异类之后（NULL < 0），这里归一为 0 参与正常排序。
		order = `COALESCE(c.id=(SELECT category_id FROM skills WHERE id=?),0) DESC,
			(SELECT COUNT(*) FROM skill_tags a JOIN skill_tags b ON a.tag_id=b.tag_id
				WHERE a.skill_id=sk.id AND b.skill_id=?) DESC,
			(SELECT COUNT(*) FROM favorites f3 WHERE f3.skill_id=sk.id) DESC,
			sk.download_count DESC, sk.id ASC`
		orderArgs = append(orderArgs, baseSkillID, baseSkillID)
	}

	var total int64
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM skills sk `+whereSQL, countArgs...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := skillSelect + whereSQL + " ORDER BY " + order + " LIMIT ? OFFSET ?"
	args := append(append([]any{}, countArgs...), orderArgs...)
	args = append(args, size, (page-1)*size)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out, err := scanSkillRows(rows)
	if err != nil {
		return nil, 0, err
	}
	if err := s.attachTags(out); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}
