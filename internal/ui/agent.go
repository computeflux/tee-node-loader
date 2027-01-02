// agent.go — Agent 页 API（公网接入 sidecar，compose profile=agent）。
//
// GET  /api/agent       聚合：容器状态（Docker API）+ 隧道/流量统计
//
//	（拉取 agent 的 NP_STATS_ADDR 端点，结构见 tools/proxy internal/proxyagent/stats.go）
//
// POST /api/agent/action {action:"start"|"stop"}
//
//	启动走 docker compose up -d agent——agent 是 profile 服务，容器未创建时
//	Docker API 无从操作（/api/start 只认已存在容器），必须经 compose；
//	停止用 compose stop agent（保留容器，之后可再 up）。
package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/computeflux/tee-node-loader/internal/nodeinit"
	"github.com/computeflux/tee-node-loader/internal/prereq"
)

// AgentConfigCheck 启动前置配置校验：NP_SERVER_URLS 缺失或证书不全时 agent
// 会在 Resolve/LoadX509KeyPair 处直接退出并被 restart 策略打成崩溃循环，
// 因此 UI 据此禁用启动按钮，后端也直接拒绝（见 handleAgentAction）。
type AgentConfigCheck struct {
	ServerURLsOK bool   `json:"server_urls_ok"` // .env NP_SERVER_URLS 非空
	NodeID       string `json:"node_id"`        // NP_NODE_ID（空 = compose 默认 node-01）
	CertsDir     string `json:"certs_dir"`      // 宿主侧证书目录绝对路径（compose 挂载 <DATA_DIR>/agent-certs → /etc/nodeproxy）
	CertsOK      bool   `json:"certs_ok"`       // ca.pem + agent-<id>.pem + agent-<id>.key 三件齐
	Ready        bool   `json:"ready"`          // = ServerURLsOK && CertsOK
}

// defaultAgentServerURLs compose 里 NP_SERVER_URLS 的写死默认值（生产 VPS 隧道：
// QUIC 为主 + TCP 兜底）。必须与 docker-compose.yml agent 服务的默认值保持同步：
// .env 未设时 compose 会注入该值，前置校验不能误报「NP_SERVER_URLS 为空」拦截启动。
const defaultAgentServerURLs = "quic://api.computeflux.ai:7000,api.computeflux.ai:7000"

// collectAgentConfig 从 stack .env 与证书目录现状汇总配置检查。
func collectAgentConfig() AgentConfigCheck {
	env := prereq.ReadEnv(composeDir) // 可能为 nil（无 .env），索引安全
	su := strings.TrimSpace(env["NP_SERVER_URLS"])
	if su == "" {
		su = defaultAgentServerURLs // compose 默认值注入（与 docker-compose.yml 同步）
	}
	chk := AgentConfigCheck{ServerURLsOK: su != ""}
	chk.NodeID = strings.TrimSpace(env["NP_NODE_ID"])
	if chk.NodeID == "" {
		chk.NodeID = "node-01" // 与 compose ${NP_NODE_ID:-node-01} 默认一致
	}
	base := dataDir
	if base == "" {
		base = composeDir
	}
	if !filepath.IsAbs(base) {
		base = filepath.Join(composeDir, base)
	}
	chk.CertsDir = filepath.Join(base, "agent-certs")
	for _, name := range []string{"ca.pem", "agent-" + chk.NodeID + ".pem", "agent-" + chk.NodeID + ".key"} {
		if !fileExists(filepath.Join(chk.CertsDir, name)) {
			chk.CertsOK = false
			break
		}
		chk.CertsOK = true
	}
	chk.Ready = chk.ServerURLsOK && chk.CertsOK
	return chk
}

// missingAgentConfig 人读缺失项（拒绝启动时回给前端 toast）。
func missingAgentConfig(chk AgentConfigCheck) []string {
	var miss []string
	if !chk.ServerURLsOK {
		miss = append(miss, "NP_SERVER_URLS 为空")
	}
	if !chk.CertsOK {
		miss = append(miss, fmt.Sprintf("证书不全（%s 需 ca.pem、agent-%s.pem、agent-%s.key）", chk.CertsDir, chk.NodeID, chk.NodeID))
	}
	return miss
}

// ---- Agent /stats 快照（对应 tools/proxy proxyagent.AgentSnapshot）----

type agentTunnelStats struct {
	Connected    bool   `json:"connected"`
	Server       string `json:"server"`
	Transport    string `json:"transport"` // tcp / quic
	SessionSince string `json:"session_since"`
	Sessions     int64  `json:"sessions"`
	LastError    string `json:"last_error"`
}

type agentConnStats struct {
	Active        int64  `json:"active"`
	HTTPActive    int64  `json:"http_active"`
	ForwardActive int64  `json:"forward_active"`
	Total         int64  `json:"total"`
	Requests      uint64 `json:"requests"`
}

type agentTrafficStats struct {
	ToNodeBytes   uint64 `json:"to_node_bytes"`   // 客户端 → 节点
	ToClientBytes uint64 `json:"to_client_bytes"` // 节点 → 客户端
	HTTPReqBytes  uint64 `json:"http_req_bytes"`
	HTTPRespBytes uint64 `json:"http_resp_bytes"`
	FwdUpBytes    uint64 `json:"fwd_up_bytes"`
	FwdDownBytes  uint64 `json:"fwd_down_bytes"`
}

type agentStatsSnap struct {
	StartedAt string            `json:"started_at"`
	UptimeS   int64             `json:"uptime_s"`
	Tunnel    agentTunnelStats  `json:"tunnel"`
	Conns     agentConnStats    `json:"connections"`
	Traffic   agentTrafficStats `json:"traffic"`
}

// AgentStatusResp GET /api/agent 响应
type AgentStatusResp struct {
	Container ContainerStatus  `json:"container"` // found=false → 容器尚未创建
	StatsURL  string           `json:"stats_url"`
	Stats     *agentStatsSnap  `json:"stats,omitempty"` // nil = 端点不可达/未开启
	StatsErr  string           `json:"stats_error,omitempty"`
	DockerErr string           `json:"docker_error,omitempty"`
	Config    AgentConfigCheck `json:"config"` // 启动前置校验（不完整时 UI 禁用启动）
}

type agentActionReq struct {
	Action string `json:"action"`
}

type agentActionResult struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	Detail string `json:"detail,omitempty"`
}

var handleAgentStatus = func(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	resp := AgentStatusResp{StatsURL: strings.TrimSpace(agentStatsURL)}
	c := dockerClient(5 * time.Second)
	containers, err := listStackContainers(c)
	if err != nil {
		resp.DockerErr = err.Error()
		writeJSON(w, resp)
		return
	}
	resp.Container = toContainerStatus(containers, "-agent")
	resp.Config = collectAgentConfig()
	// 仅当本栈 agent 容器在运行时才拉统计：宿主 stats 端口可能被其它栈的 agent
	// 占用/复用（同机多栈、AGENT_STATS_PORT 未改时），无条件轮询会读到别人的
	// stats 显示假「已连接」。
	if !resp.Container.Running {
		resp.StatsErr = "本栈 agent 容器未运行，跳过统计端口查询"
	} else if snap, serr := fetchAgentStats(r.Context()); serr != "" {
		resp.StatsErr = serr
	} else {
		resp.Stats = snap
	}
	writeJSON(w, resp)
}

// fetchAgentStats 拉取 agent 统计端点（3s 超时；容器停止/未开启 stats 时返回错误信息）。
func fetchAgentStats(ctx context.Context) (*agentStatsSnap, string) {
	u := strings.TrimSpace(agentStatsURL)
	if u == "" {
		return nil, "stats endpoint not configured"
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err.Error()
	}
	resp, err := httpClient(3 * time.Second).Do(req)
	if err != nil {
		return nil, err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	var snap agentStatsSnap
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&snap); err != nil {
		return nil, "stats parse: " + err.Error()
	}
	return &snap, ""
}

var handleAgentAction = func(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req agentActionReq
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req)
	}
	o := nodeinit.Opts{ComposeDir: composeDir, DataDir: dataDir}
	var (
		out     string
		err     error
		verb    string
		timeout = 5 * time.Minute // start 可能需首次拉取 AGENT_IMAGE
	)
	switch strings.TrimSpace(req.Action) {
	case "start":
		// 前置校验：缺配置就启动 = 崩溃循环（agent Resolve/证书加载失败即退出，
		// restart 策略反复拉起）。直接拒绝并告知缺什么，不碰 docker。
		if chk := collectAgentConfig(); !chk.Ready {
			writeJSON(w, agentActionResult{Error: "配置不完整，拒绝启动：" + strings.Join(missingAgentConfig(chk), "；")})
			return
		}
		verb = "启动"
		out, err = nodeinit.ComposeRun(r.Context(), o, timeout, "up", "-d", "agent")
	case "stop":
		verb = "停止"
		out, err = nodeinit.ComposeRun(r.Context(), o, time.Minute, "stop", "agent")
	default:
		writeJSON(w, agentActionResult{Error: "unknown action (want start|stop)"})
		return
	}
	detail := tailText(out, 300)
	if err != nil {
		writeJSON(w, agentActionResult{Error: fmt.Sprintf("%s agent 失败: %v %s", verb, err, detail)})
		return
	}
	overviewCache.Invalidate() // 容器状态已变，作废 overview 缓存
	writeJSON(w, agentActionResult{OK: true, Detail: detail})
}

// tailText 取末尾 n 个字符（rune 安全），供错误详情展示 compose 输出尾部。
func tailText(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n:])
}
