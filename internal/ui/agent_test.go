package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// connectedStatsJSON 模拟「已连接」的 agent /stats 响应（tools/proxy AgentSnapshot 子集）。
const connectedStatsJSON = `{"started_at":"2027-01-02T00:00:00Z","uptime_s":100,` +
	`"tunnel":{"connected":true,"server":"quic://example.invalid:7000","transport":"quic"},` +
	`"connections":{"active":1},"traffic":{}}`

func fakeAgentStatsServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(connectedStatsJSON))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func doGetAgentStatus(t *testing.T) AgentStatusResp {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/agent", nil)
	rec := httptest.NewRecorder()
	handleAgentStatus(rec, req)
	var resp AgentStatusResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v (body=%s)", err, rec.Body.String())
	}
	return resp
}

// 回归：本栈没有 agent 容器时，即使统计端口有响应（同机另一栈的 agent 占用该端口），
// 也不得拉取统计——否则面板显示假「已连接」。
func TestHandleAgentStatusSkipsStatsWithoutContainer(t *testing.T) {
	srv := fakeAgentStatsServer(t)
	var calls []string
	fakeDocker(t, `[]`, http.StatusNoContent, &calls) // 本栈无任何容器

	oldURL := agentStatsURL
	agentStatsURL = srv.URL + "/stats"
	t.Cleanup(func() { agentStatsURL = oldURL })

	resp := doGetAgentStatus(t)
	if resp.Container.Found {
		t.Errorf("container should not be found, got %+v", resp.Container)
	}
	if resp.Stats != nil {
		t.Errorf("stats must NOT be fetched when agent container absent, got %+v", resp.Stats)
	}
	if resp.StatsErr == "" {
		t.Error("want stats_error explaining the skip")
	}
}

// 容器在运行 → 正常拉取并返回统计（门禁不能把正常路径拦死）。
func TestHandleAgentStatusFetchesWhenContainerRunning(t *testing.T) {
	srv := fakeAgentStatsServer(t)
	var calls []string
	fakeDocker(t, `[{"Id":"aaa","Names":["/teststack-agent"],"State":"running"}]`, http.StatusNoContent, &calls)

	oldStack, oldURL := stackName, agentStatsURL
	stackName = "teststack"
	agentStatsURL = srv.URL + "/stats"
	t.Cleanup(func() { stackName, agentStatsURL = oldStack, oldURL })

	resp := doGetAgentStatus(t)
	if !resp.Container.Found || !resp.Container.Running {
		t.Fatalf("container should be found+running, got %+v", resp.Container)
	}
	if resp.Stats == nil || !resp.Stats.Tunnel.Connected {
		t.Errorf("want connected stats, got stats=%+v err=%q", resp.Stats, resp.StatsErr)
	}
}

// 容器存在但已停止 → 同样不拉统计（端口可能已是别人的）。
func TestHandleAgentStatusSkipsStatsWhenStopped(t *testing.T) {
	srv := fakeAgentStatsServer(t)
	var calls []string
	fakeDocker(t, `[{"Id":"aaa","Names":["/teststack-agent"],"State":"exited"}]`, http.StatusNoContent, &calls)

	oldStack, oldURL := stackName, agentStatsURL
	stackName = "teststack"
	agentStatsURL = srv.URL + "/stats"
	t.Cleanup(func() { stackName, agentStatsURL = oldStack, oldURL })

	resp := doGetAgentStatus(t)
	if resp.Stats != nil {
		t.Errorf("stats must NOT be fetched when agent stopped, got %+v", resp.Stats)
	}
}
