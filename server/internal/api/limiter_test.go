// Package api 的限速器单元测试：同 key 超 burst 拒绝、不同 key 互不影响。
package api

import (
	"testing"
)

// TestLimiterSameKeyBurstExceeded：同一 key 连续请求超过 burst 后必须被拒绝。
// perMinute=60 → 每秒只补充 1 个 token，测试瞬间连打不会中途补充，结果确定。
func TestLimiterSameKeyBurstExceeded(t *testing.T) {
	const burst = 3
	l := NewLimiter(60, burst)
	const key = "1.2.3.4"

	allowed := 0
	for i := 0; i < burst+2; i++ { // 多打 2 次确认稳定拒绝
		if l.Allow(key) {
			allowed++
		}
	}
	if allowed != burst {
		t.Fatalf("same key allowed %d times, want exactly burst=%d", allowed, burst)
	}
}

// TestLimiterDifferentKeysIsolated：一个 key 打满 burst 不得影响其他 key。
func TestLimiterDifferentKeysIsolated(t *testing.T) {
	l := NewLimiter(60, 2)
	const keyA = "10.0.0.1"
	const keyB = "10.0.0.2"

	// keyA 用完全部令牌
	for i := 0; i < 2; i++ {
		if !l.Allow(keyA) {
			t.Fatalf("keyA allow #%d = false, want true (fresh bucket)", i+1)
		}
	}
	if l.Allow(keyA) {
		t.Fatal("keyA allow after burst = true, want false")
	}
	// keyB 应拥有自己独立的满额令牌
	for i := 0; i < 2; i++ {
		if !l.Allow(keyB) {
			t.Fatalf("keyB allow #%d = false, want true (independent bucket)", i+1)
		}
	}
	if l.Allow(keyB) {
		t.Fatal("keyB allow after burst = true, want false")
	}
	if l.Allow(keyA) {
		t.Fatal("keyA unexpectedly recovered instantly; buckets not isolated")
	}
}

// TestLimiterConcurrentSameKey：并发下同 key 通过数也不得超过 burst。
func TestLimiterConcurrentSameKey(t *testing.T) {
	l := NewLimiter(60, 5)
	const key = "9.9.9.9"
	const n = 20
	results := make(chan bool, n)
	for i := 0; i < n; i++ {
		go func() { results <- l.Allow(key) }()
	}
	allowed := 0
	for i := 0; i < n; i++ {
		if <-results {
			allowed++
		}
	}
	if allowed > 5 {
		t.Fatalf("concurrent same key allowed %d times, want <= burst 5", allowed)
	}
}
