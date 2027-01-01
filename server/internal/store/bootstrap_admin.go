package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ErrBootstrapAdminConflict 指定的管理员用户名已被普通用户占用（典型为旧库/抢注）。
// 此情形绝不自动接管——防止借环境变量提权既有普通账号——由调用方安全拒绝并指引处理。
var ErrBootstrapAdminConflict = errors.New("bootstrap admin username conflict")

// EnsureBootstrapAdmin 启动时（开始监听前）按环境变量把实例收敛为「唯一环境管理员」：
//   - rawPassword 为空（未配置）→ 跳过：本地未配置可正常启动，注册不产生管理员（AC1）；
//   - 指定用户不存在 → 创建为启用态 admin（AC2）；
//   - 指定用户已存在且角色非 admin → 返回 ErrBootstrapAdminConflict：安全拒绝并说明
//     处理办法，不自动接管既有普通账号；
//   - 指定用户已存在且为 admin → 同步密码与启用状态（环境为权威源）；
//   - 其余管理员一律降级为普通用户（账号/技能等数据保留），失权即撤销其会话与 PAT；
//   - 指定管理员凭据变化或禁用恢复 → 撤销其旧会话与 PAT。
//
// 全程单事务：任一步失败整体回滚；无变化时不写库、不吊销（重启幂等）。
// 手动管理员管理 API 保留，运行期手工提权在下次启动时被本函数收敛回收。
// 明文密码绝不写入日志或错误信息。
func (s *Store) EnsureBootstrapAdmin(
	username, rawPassword string,
	hashFn func(string) (string, error),
	verifyFn func(string, string) (bool, error),
) (string, error) {
	if strings.TrimSpace(rawPassword) == "" {
		return "skipped", nil
	}
	username = strings.TrimSpace(username)
	if username == "" {
		username = "admin"
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }() // 提交后为无害 no-op

	action := "created"
	var designatedID int64

	var existingID int64
	var existingHash, existingRole string
	var existingDisabled int
	err = tx.QueryRow(`SELECT id, password_hash, role, disabled FROM users WHERE username=?`, username).
		Scan(&existingID, &existingHash, &existingRole, &existingDisabled)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		hash, herr := hashFn(rawPassword)
		if herr != nil {
			return "", herr
		}
		res, ierr := tx.Exec(
			`INSERT INTO users(username, password_hash, role, disabled, created_at) VALUES (?,?,?,0,?)`,
			username, hash, "admin", nowStr())
		if ierr != nil {
			return "", ierr
		}
		designatedID, _ = res.LastInsertId()

	case err != nil:
		return "", err

	case existingRole != "admin":
		// 旧库同名普通用户：安全拒绝（不接管、不提权），说明两条出路。
		return "", fmt.Errorf(
			"%w: 用户名 %q 已被普通用户占用；请更换 BOOTSTRAP_ADMIN_USERNAME 为新名字后重启"+
				"（将创建新管理员并降级其余管理员，随后可在后台迁移/删除该账号），"+
				"或由 DBA 直接处理该账号；不会自动接管既有普通用户",
			ErrBootstrapAdminConflict, username)

	default:
		designatedID = existingID
		action = "unchanged"
		passOK, verr := verifyFn(rawPassword, existingHash)
		if verr != nil {
			passOK = false // 哈希损坏视为凭据漂移：环境口令为权威源，重置之
		}
		if !passOK || existingDisabled != 0 {
			if !passOK {
				hash, herr := hashFn(rawPassword)
				if herr != nil {
					return "", herr
				}
				if _, uerr := tx.Exec(`UPDATE users SET password_hash=? WHERE id=?`, hash, designatedID); uerr != nil {
					return "", uerr
				}
			}
			if existingDisabled != 0 {
				if _, uerr := tx.Exec(`UPDATE users SET disabled=0 WHERE id=?`, designatedID); uerr != nil {
					return "", uerr
				}
			}
			// 凭据变化/禁用恢复：旧会话与 PAT 一并失效
			if rerr := revokeCredentials(tx, designatedID); rerr != nil {
				return "", rerr
			}
			action = "synced"
		}
	}

	// 其余管理员降级为普通用户（保留数据），失权即撤销会话与 PAT。
	others, err := adminIDsOtherThan(tx, designatedID)
	if err != nil {
		return "", err
	}
	for _, oid := range others {
		if _, uerr := tx.Exec(`UPDATE users SET role='user' WHERE id=? AND role='admin'`, oid); uerr != nil {
			return "", uerr
		}
		if rerr := revokeCredentials(tx, oid); rerr != nil {
			return "", rerr
		}
		if action == "unchanged" {
			action = "synced"
		}
	}

	if cerr := tx.Commit(); cerr != nil {
		return "", cerr
	}
	return action, nil
}

// revokeCredentials 撤销某用户全部会话并吊销其未吊销 PAT（失权/凭据变化场景，
// AC2「旧会话和 PAT 失效」）。幂等：无会话/已吊销时为 no-op。
func revokeCredentials(tx *sql.Tx, userID int64) error {
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id=?`, userID); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE tokens SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL`, nowStr(), userID)
	return err
}

// adminIDsOtherThan 事务内列出除指定用户外的全部管理员 id。
func adminIDsOtherThan(tx *sql.Tx, id int64) ([]int64, error) {
	rows, err := tx.Query(`SELECT id FROM users WHERE role='admin' AND id<>?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var oid int64
		if serr := rows.Scan(&oid); serr != nil {
			return nil, serr
		}
		ids = append(ids, oid)
	}
	return ids, rows.Err()
}
