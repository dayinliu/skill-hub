package api

import (
	"sync"

	"golang.org/x/time/rate"
)

// Limiter 按来源 IP 的进程内令牌桶（登录/注册/上传限速，03-架构设计 §11）。
type Limiter struct {
	mu       sync.Mutex
	buckets  map[string]*rate.Limiter
	r        rate.Limit
	burst    int
	maxItems int
}

func NewLimiter(perMinute float64, burst int) *Limiter {
	return &Limiter{
		buckets:  map[string]*rate.Limiter{},
		r:        rate.Limit(perMinute / 60.0),
		burst:    burst,
		maxItems: 10000,
	}
}

func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	if len(l.buckets) > l.maxItems {
		l.buckets = map[string]*rate.Limiter{} // 简单防膨胀
	}
	b, ok := l.buckets[key]
	if !ok {
		b = rate.NewLimiter(l.r, l.burst)
		l.buckets[key] = b
	}
	l.mu.Unlock()
	return b.Allow()
}
