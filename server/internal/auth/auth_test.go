// Package auth 的单元测试：密码哈希往返、畸形输入、令牌与会话 ID 生成。
package auth

import (
	"strings"
	"testing"
)

// TestHashPasswordVerifyRoundTrip：HashPassword 产物必须能被 VerifyPassword 校验通过，
// 且哈希格式为 PHC（$argon2id$v=...$...）。
func TestHashPasswordVerifyRoundTrip(t *testing.T) {
	passwords := []string{
		"correct horse battery staple",
		"p@ssw0rd-中文-🔐",
		"a",
		strings.Repeat("x", 1024), // 长密码也不炸
	}
	for _, pw := range passwords {
		hash, err := HashPassword(pw)
		if err != nil {
			t.Fatalf("HashPassword(%q) error: %v", pw, err)
		}
		if !strings.HasPrefix(hash, "$argon2id$v=") {
			t.Fatalf("HashPassword(%q) produced non-PHC hash: %q", pw, hash)
		}
		ok, err := VerifyPassword(pw, hash)
		if err != nil {
			t.Fatalf("VerifyPassword(correct) error: %v", err)
		}
		if !ok {
			t.Fatalf("VerifyPassword(correct) = false for password %q", pw)
		}
	}
}

// TestVerifyPasswordWrongPassword：错误密码必须返回 false 且不报错。
func TestVerifyPasswordWrongPassword(t *testing.T) {
	hash, err := HashPassword("right-password")
	if err != nil {
		t.Fatalf("HashPassword error: %v", err)
	}
	ok, err := VerifyPassword("wrong-password", hash)
	if err != nil {
		t.Fatalf("VerifyPassword(wrong) should not error, got: %v", err)
	}
	if ok {
		t.Fatal("VerifyPassword(wrong) = true, want false")
	}
}

// TestHashPasswordSaltUnique：同一密码两次哈希盐不同、密文不同（防彩虹表）。
func TestHashPasswordSaltUnique(t *testing.T) {
	h1, err := HashPassword("same-password")
	if err != nil {
		t.Fatalf("HashPassword #1 error: %v", err)
	}
	h2, err := HashPassword("same-password")
	if err != nil {
		t.Fatalf("HashPassword #2 error: %v", err)
	}
	if h1 == h2 {
		t.Fatal("two hashes of the same password are identical: salt not random")
	}
}

// TestVerifyPasswordMalformed：畸形哈希必须返回错误（视为认证失败），不得 panic。
func TestVerifyPasswordMalformed(t *testing.T) {
	hash, err := HashPassword("pw")
	if err != nil {
		t.Fatalf("HashPassword error: %v", err)
	}
	cases := []struct {
		name string
		hash string
	}{
		{"empty", ""},
		{"plain text", "hunter2"},
		{"too few parts", "$argon2id$v=19"},
		{"wrong algo", "$bcrypt$v=19$m=19456,t=2,p=1$abc$def"},
		{"bad version field", "$argon2id$vx$m=19456,t=2,p=1$abc$def"},
		{"bad param field", "$argon2id$v=19$garbage$abc$def"},
		{"bad salt base64", "$argon2id$v=19$m=19456,t=2,p=1$!not-base64$" + strings.Split(hash, "$")[5]},
		{"bad hash base64", strings.Join(strings.Split(hash, "$")[:5], "$") + "$!not-base64"},
		{"truncated", hash[:len(hash)/2]},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, err := VerifyPassword("pw", tc.hash)
			if err == nil {
				t.Errorf("VerifyPassword(%q) expected error, got err=nil ok=%v", tc.hash, ok)
			}
			if ok {
				t.Errorf("VerifyPassword(%q) = true on malformed hash", tc.hash)
			}
		})
	}
}

// TestRandomToken：前缀 shu_、总长 4+64=68、两次调用不同。
func TestRandomToken(t *testing.T) {
	tok, err := RandomToken()
	if err != nil {
		t.Fatalf("RandomToken error: %v", err)
	}
	if !strings.HasPrefix(tok, "shu_") {
		t.Fatalf("RandomToken missing shu_ prefix: %q", tok)
	}
	if n := len(tok); n != 68 {
		t.Fatalf("RandomToken length = %d, want 68 (4 prefix + 64 hex)", n)
	}
	for _, c := range tok[4:] {
		if !strings.ContainsRune("0123456789abcdef", c) {
			t.Fatalf("RandomToken body contains non-hex char %q: %q", c, tok)
		}
	}
	tok2, err := RandomToken()
	if err != nil {
		t.Fatalf("RandomToken #2 error: %v", err)
	}
	if tok == tok2 {
		t.Fatal("two RandomToken calls returned identical tokens")
	}
}

// TestHashToken：确定性（同输入同输出）、区分不同输入、64 位十六进制。
func TestHashToken(t *testing.T) {
	tok := "shu_" + strings.Repeat("0123456789abcdef", 4)
	h1 := HashToken(tok)
	h2 := HashToken(tok)
	if h1 != h2 {
		t.Fatalf("HashToken not deterministic: %q vs %q", h1, h2)
	}
	if n := len(h1); n != 64 {
		t.Fatalf("HashToken length = %d, want 64 hex chars", n)
	}
	if HashToken(tok+"x") == h1 {
		t.Fatal("HashToken returned same digest for different inputs")
	}
}

// TestNewSessionID：长度 64、hex 编码、多次生成互不相同。
func TestNewSessionID(t *testing.T) {
	seen := make(map[string]bool, 16)
	for i := 0; i < 16; i++ {
		sid, err := NewSessionID()
		if err != nil {
			t.Fatalf("NewSessionID error: %v", err)
		}
		if n := len(sid); n != 64 {
			t.Fatalf("NewSessionID length = %d, want 64", n)
		}
		for _, c := range sid {
			if !strings.ContainsRune("0123456789abcdef", c) {
				t.Fatalf("NewSessionID contains non-hex char %q: %q", c, sid)
			}
		}
		if seen[sid] {
			t.Fatalf("NewSessionID returned duplicate value: %q", sid)
		}
		seen[sid] = true
	}
}
