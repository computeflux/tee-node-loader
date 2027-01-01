// cache.go — 页面数据的 TTL 缓存（stale-while-revalidate + 单飞刷新）。
//
// 面向 /api/overview 与 /api/subnet/status 这类昂贵的聚合接口：它们每次会打 Docker stats、
// 节点 GQL、RPC、PCCS 探测、多次链上 dry-run，全跑一遍要好几秒。用缓存后：
//   - 首次（无缓存 / 被 Invalidate）：同步加载一次（慢这一次）
//   - 缓存过期：立即返回旧值，同时后台异步刷新（单飞，不重复拉）
//   - 写操作（如合约操作）后调用 Invalidate，下次请求同步重新加载
package ui

import (
	"sync"
	"time"
)

// ttlCache 是带 TTL 的异步刷新缓存。
type ttlCache[T any] struct {
	mu      sync.Mutex
	val     T
	has     bool
	at      time.Time
	ttl     time.Duration
	loading bool // 后台刷新进行中（单飞）
}

func newTTLCache[T any](ttl time.Duration) *ttlCache[T] {
	return &ttlCache[T]{ttl: ttl}
}

// Get 返回缓存值。无缓存时同步 load；过期时立即返回旧值并后台异步刷新。
func (c *ttlCache[T]) Get(load func() T) T {
	c.mu.Lock()
	if c.has {
		if time.Since(c.at) >= c.ttl && !c.loading {
			c.loading = true
			go func() {
				v := load()
				c.mu.Lock()
				c.val = v
				c.at = time.Now()
				c.has = true
				c.loading = false
				c.mu.Unlock()
			}()
		}
		v := c.val
		c.mu.Unlock()
		return v
	}
	c.mu.Unlock()

	// 冷缓存：同步加载一次
	v := load()
	c.mu.Lock()
	c.val = v
	c.at = time.Now()
	c.has = true
	c.mu.Unlock()
	return v
}

// GetFresh 同步重新加载并写入缓存（调用方需等待）——用于显式刷新（?fresh=1）。
func (c *ttlCache[T]) GetFresh(load func() T) T {
	v := load()
	c.mu.Lock()
	c.val = v
	c.at = time.Now()
	c.has = true
	c.mu.Unlock()
	return v
}

// Invalidate 令缓存失效：下次 Get 会同步重新加载（写操作后调用）。
func (c *ttlCache[T]) Invalidate() {
	c.mu.Lock()
	c.has = false
	c.mu.Unlock()
}
