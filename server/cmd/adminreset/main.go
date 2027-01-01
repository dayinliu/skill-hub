// 一次性运维工具：重置指定管理员的密码。
//
// 为什么需要它：密码在库里是 Argon2id 哈希，无法反推；容器内没有 sqlite3 客户端，
// 因此用纯 Go（modernc.org/sqlite，无 CGO）直接改库。参数与 internal/auth 完全一致，
// 保证重置后的哈希能被正常登录流程校验。
//
// 用法：adminreset <db路径> <用户名>            （密码从 stdin 读一行，避免出现在 ps/命令行历史）
package main

import (
	"bufio"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"fmt"
	"os"
	"strings"

	"golang.org/x/crypto/argon2"
	_ "modernc.org/sqlite"
)

// 与 internal/auth/auth.go 保持一致
const (
	argonMemory  uint32 = 19 * 1024
	argonTime    uint32 = 2
	argonThreads uint8  = 1
	argonKeyLen  uint32 = 32
	argonSaltLen        = 16
)

func hashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "用法: adminreset <db路径> <用户名>")
		os.Exit(2)
	}
	dbPath, username := os.Args[1], os.Args[2]

	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(os.Stderr, "读取密码失败:", err)
		os.Exit(1)
	}
	password := strings.TrimRight(line, "\r\n")
	if len(password) < 8 {
		fmt.Fprintln(os.Stderr, "密码至少 8 位")
		os.Exit(1)
	}

	hash, err := hashPassword(password)
	if err != nil {
		fmt.Fprintln(os.Stderr, "生成哈希失败:", err)
		os.Exit(1)
	}

	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(8000)")
	if err != nil {
		fmt.Fprintln(os.Stderr, "打开数据库失败:", err)
		os.Exit(1)
	}
	defer db.Close()

	var id int64
	var role string
	var disabled int
	err = db.QueryRow(`SELECT id, role, disabled FROM users WHERE username = ?`, username).
		Scan(&id, &role, &disabled)
	if err != nil {
		fmt.Fprintln(os.Stderr, "查询用户失败:", err)
		os.Exit(1)
	}

	res, err := db.Exec(`UPDATE users SET password_hash = ?, disabled = 0 WHERE id = ?`, hash, id)
	if err != nil {
		fmt.Fprintln(os.Stderr, "更新密码失败:", err)
		os.Exit(1)
	}
	n, _ := res.RowsAffected()

	// 清掉该用户的历史会话与 PAT，避免旧凭据继续有效
	if _, err := db.Exec(`DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
		fmt.Fprintln(os.Stderr, "警告：清理会话失败:", err)
	}
	if _, err := db.Exec(`DELETE FROM tokens WHERE user_id = ?`, id); err != nil {
		fmt.Fprintln(os.Stderr, "警告：清理令牌失败:", err)
	}

	fmt.Printf("OK id=%d username=%s role=%s 原disabled=%d 更新行数=%d\n", id, username, role, disabled, n)
}
