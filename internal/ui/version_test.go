package ui

import (
	"strings"
	"testing"
)

// 线上历史文件带尾逗号 + 重复键（agent_pccs ×2）——宽容解析必须能吃下。
const hostedVersionFile = `{
    "test_node": "wetee/tee-provider:2027-01-02-18_02",
    "main_node": "wetee/tee-provider:2027-01-02-18_02",
    "test_pccs": "wetee/pccs:250718",
    "main_pccs": "wetee/pccs:250718",
    "agent_pccs": "wetee/proxy-agent:2027-01-02-21_09",
    "agent_pccs": "wetee/proxy-agent:2027-01-02-21_09",
}`

func TestParseVersionJSON_ToleratesLegacyFile(t *testing.T) {
	m, err := parseVersionJSON([]byte(hostedVersionFile))
	if err != nil {
		t.Fatalf("parse legacy hosted file: %v", err)
	}
	if got := m["main_node"]; got != "wetee/tee-provider:2027-01-02-18_02" {
		t.Errorf("main_node = %q", got)
	}
	// 重复键取最后一个（与浏览器 JSON.parse 一致）
	if got := m["agent_pccs"]; got != "wetee/proxy-agent:2027-01-02-21_09" {
		t.Errorf("agent_pccs = %q", got)
	}
}

func TestParseVersionJSON_RejectsGarbage(t *testing.T) {
	if _, err := parseVersionJSON([]byte("not json")); err == nil {
		t.Fatal("expected error for non-JSON input")
	}
	// 非字符串值也应报错（map[string]string 解码失败）
	if _, err := parseVersionJSON([]byte(`{"main_node": 42}`)); err == nil {
		t.Fatal("expected error for non-string values")
	}
}

func TestLookupVersion_KeysAndLegacyFallback(t *testing.T) {
	m := map[string]string{
		"main_node":  "wetee/tee-provider:a",
		"test_pccs":  "wetee/pccs:b",
		"agent_pccs": "wetee/proxy-agent:c", // 旧笔误键（无 test_agent/main_agent）
	}
	if got := lookupVersion(m, "main", "node"); got != "wetee/tee-provider:a" {
		t.Errorf("node = %q", got)
	}
	if got := lookupVersion(m, "test", "pccs"); got != "wetee/pccs:b" {
		t.Errorf("pccs = %q", got)
	}
	// agent：规范键缺失 → 回落旧笔误键
	if got := lookupVersion(m, "main", "agent"); got != "wetee/proxy-agent:c" {
		t.Errorf("agent fallback = %q", got)
	}
	// 规范键优先于回落键
	m["main_agent"] = "wetee/proxy-agent:new"
	if got := lookupVersion(m, "main", "agent"); got != "wetee/proxy-agent:new" {
		t.Errorf("agent primary = %q", got)
	}
	// 环境无该组件 → 空
	if got := lookupVersion(m, "local", "node"); got != "" {
		t.Errorf("unknown env = %q, want empty", got)
	}
}

func TestSplitImageRef(t *testing.T) {
	cases := []struct{ ref, repo, tag string }{
		{"wetee/tee-provider:2027-01-02-18_02", "wetee/tee-provider", "2027-01-02-18_02"},
		{"wetee/pccs:250718", "wetee/pccs", "250718"},
		{"nginx", "nginx", "latest"},
		{"registry.example.com:5000/team/img:v2", "registry.example.com:5000/team/img", "v2"}, // 仓库带端口不干扰
	}
	for _, c := range cases {
		repo, tag := splitImageRef(c.ref)
		if repo != c.repo || tag != c.tag {
			t.Errorf("splitImageRef(%q) = (%q,%q), want (%q,%q)", c.ref, repo, tag, c.repo, c.tag)
		}
	}
}

func TestVersionKeyFor(t *testing.T) {
	if keys := versionKeyFor("main", "node"); len(keys) != 1 || keys[0] != "main_node" {
		t.Errorf("node keys = %v", keys)
	}
	keys := versionKeyFor("main", "agent")
	if len(keys) != 2 || keys[0] != "main_agent" || !strings.Contains(keys[1], "agent") {
		t.Errorf("agent keys = %v, want primary + legacy fallback", keys)
	}
}
