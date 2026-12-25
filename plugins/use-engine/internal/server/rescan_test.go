package server

import (
	"testing"
	"time"

	"unionstudio-plugin/pkg/usecontract"
	"unionstudio-plugin/plugins/use-engine/internal/config"
)

func TestRequestRescanQueuesAndRebuildsCache(t *testing.T) {
	dir := t.TempDir()
	s := &Server{cfg: config.Config{ModelDirs: []string{dir}}}

	// 预置一份“新鲜但键不同”的扫描缓存，验证 RequestRescan 使其失效并后台重建。
	scanCache.mu.Lock()
	scanCache.key = "stale-key"
	scanCache.at = time.Now()
	scanCache.dirs = nil
	scanCache.ents = nil
	scanCache.mu.Unlock()

	res := s.RequestRescan(usecontract.RescanRequest{Reason: "unit-test"})
	if !res.Queued {
		t.Fatal("RequestRescan 应返回 queued=true")
	}
	if len(res.ModelDirs) != 1 || res.ModelDirs[0] != dir {
		t.Fatalf("ModelDirs = %v, 期望 [%s]", res.ModelDirs, dir)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		scanCache.mu.Lock()
		key := scanCache.key
		at := scanCache.at
		scanCache.mu.Unlock()
		if key == dir && !at.IsZero() && time.Since(at) < 2*time.Second {
			return // 后台扫描已用真实目录重建缓存
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("RequestRescan 后后台扫描未在时限内重建缓存")
}
