package ui

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// PCCS 探测必须容忍自签证书：运营方镜像（wetee/pccs）在 8081 提供 TLS 且证书自签，
// 严格校验的 client 会把可达的 PCCS 误报为不可达。裸路径返回 404 也算可达（HTTP 往返完成）。
func TestFetchPccsSelfSignedTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	old := pccsURL
	pccsURL = srv.URL
	defer func() { pccsURL = old }()

	p := fetchPccs()
	if !p.Reachable {
		t.Fatalf("self-signed TLS PCCS should be reachable, got %+v", p)
	}
	if p.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", p.StatusCode)
	}
	if p.LatencyMs < 0 {
		t.Fatalf("latency = %d, want >= 0", p.LatencyMs)
	}
}

// 未配置 PCCS_URL 时报告 Configured=false，不发请求。
func TestFetchPccsNotConfigured(t *testing.T) {
	old := pccsURL
	pccsURL = ""
	defer func() { pccsURL = old }()

	p := fetchPccs()
	if p.Configured || p.Reachable {
		t.Fatalf("empty PCCS_URL should be unconfigured, got %+v", p)
	}
}
