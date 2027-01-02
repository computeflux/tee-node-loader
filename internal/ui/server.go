// Package ui — tee-node-loader 监控面板 API 后端（CLI serve 模式与 GUI（wails）模式共用）。
// Go 标准库，无第三方依赖；前端静态资源（frontend/dist 构建产物）由宿主程序
// go:embed 后经 SetAssets 注入。
//
// 职责：聚合多数据源为 /api/overview，供内嵌静态页面轮询渲染：
//   - Docker Engine API（unix socket）：本栈容器状态、CPU/内存统计、docker 磁盘占用
//   - tee-node GraphQL（chain_overview + validators）：区块高度/交易数/最近区块
//   - CometBFT RPC（/status /net_info）：同步状态、peer 数、网络名
//   - PCCS HTTP 探测：可达性 + 延迟
//   - 数据目录 statfs：节点数据盘用量
//
// 另提供：
//   - POST /api/init        一键接入网络：导入 genesis/配置 → docker compose up -d tee-node
//   - GET  /api/logs        直读 tee-node 容器 Docker 日志（不依赖节点 HTTP 存活，容器停止/崩溃后仍可查）
//   - GET  /                内嵌前端（go:embed web/）
//
// 安全说明：本服务挂载了 docker.sock（rw）以支持在容器内执行 docker compose，
// 等价于宿主 root 权限——仅应暴露给可信内网/运维人员，勿直接裸奔公网。
package ui

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"time"

	"github.com/computeflux/tee-node-loader/internal/nodeinit"
)

// staticAssets 前端静态资源 FS（index.html + assets/），由宿主程序（CLI 入口）
// 启动时通过 SetAssets 注入——GUI（wails）与 serve（http.Server）共用同一份 frontend/dist。
var staticAssets fs.FS

// SetAssets 注入前端静态资源 FS（程序启动时调用一次；未注入时 "/" 路由 404，仅 API 可用）。
func SetAssets(f fs.FS) { staticAssets = f }

// ── 配置（环境变量）──────────────────────────────────────────────

var (
	listenAddr    = envOr("LISTEN_ADDR", ":8080")
	nodeGQLURL    = envOr("NODE_GQL_URL", "http://tee-node:30152/gql")
	nodeRPCURL    = envOr("NODE_RPC_URL", "http://tee-node:30151")
	pccsURL       = strings.TrimSpace(os.Getenv("PCCS_URL"))
	agentStatsURL = strings.TrimSpace(os.Getenv("AGENT_STATS_URL"))
	logToken      = os.Getenv("LOG_API_TOKEN")
	dataDir       = envOr("DATA_DIR", ".")
	composeDir    = envOr("COMPOSE_DIR", "/compose")
	dockerSock    = envOr("DOCKER_SOCK", "/var/run/docker.sock")
	genesisURL    = strings.TrimSpace(os.Getenv("GENESIS_URL"))
	stackName     = envOr("STACK_NAME", nodeinit.LegacyStackName)
)

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

// Config UI 服务参数（零值字段回落到包级默认；CLI 入口经 Run 传入）。
type Config struct {
	ListenAddr    string // 监听地址，如 ":31000"
	NodeGQLURL    string // tee-node GraphQL（/gql）
	NodeRPCURL    string // CometBFT RPC（/status /net_info）
	PCCSURL       string // PCCS 探测地址（空 = 未配置）
	AgentStatsURL string // Agent 统计端点 URL（默认 http://127.0.0.1:$AGENT_STATS_PORT/stats）
	LogToken      string // tee-node /api/logs 的 X-Log-Token（空 = 日志面板不可用）
	DataDir       string // 节点数据目录（磁盘统计 + genesis 导入源）
	ComposeDir    string // compose 项目目录（一键接入 up 用）
	DockerSock    string // Docker Engine unix socket
	GenesisURL    string // genesis.json 下载地址（import 目录优先）
	StackName     string // compose 容器名前缀过滤
	Version       string // 应用版本（CLI -ldflags 注入 main.version；侧栏/仪表盘展示）
}

// appVersion 由 Config.Version 注入（缺省 dev）；随 /api/overview 下发给前端。
var appVersion = "dev"

// Setup 用非空字段覆盖包级配置（单进程 CLI，包级变量即可）。
func Setup(c Config) {
	set := func(dst *string, v string) {
		if strings.TrimSpace(v) != "" {
			*dst = v
		}
	}
	set(&listenAddr, c.ListenAddr)
	set(&nodeGQLURL, c.NodeGQLURL)
	set(&nodeRPCURL, c.NodeRPCURL)
	set(&pccsURL, c.PCCSURL)
	set(&agentStatsURL, c.AgentStatsURL)
	set(&logToken, c.LogToken)
	set(&dataDir, c.DataDir)
	set(&composeDir, c.ComposeDir)
	set(&dockerSock, c.DockerSock)
	set(&genesisURL, c.GenesisURL)
	set(&stackName, c.StackName)
	set(&appVersion, c.Version)
}

// ── 聚合数据结构（/api/overview 响应）────────────────────────────

type PartError struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type ContainerStatus struct {
	PartError
	Found     bool      `json:"found"`
	Running   bool      `json:"running"`
	State     string    `json:"state,omitempty"`
	Status    string    `json:"status,omitempty"`
	Image     string    `json:"image,omitempty"`
	StartedAt time.Time `json:"started_at,omitempty"`
	UptimeStr string    `json:"uptime,omitempty"`
}

type ChainInfo struct {
	PartError
	LatestHeight   int        `json:"latest_height"`
	LatestTime     string     `json:"latest_time,omitempty"`
	TotalTxs       int        `json:"total_txs"`
	TotalAddresses int        `json:"total_addresses"`
	Validators     []string   `json:"validators,omitempty"`
	Blocks         []BlockRow `json:"blocks,omitempty"`
}

type BlockRow struct {
	Height int    `json:"height"`
	Time   string `json:"time"`
	NumTxs int    `json:"num_txs"`
}

type SyncInfo struct {
	PartError
	LatestBlockHeight string `json:"latest_block_height,omitempty"`
	CatchingUp        bool   `json:"catching_up"`
	Network           string `json:"network,omitempty"`
	Moniker           string `json:"moniker,omitempty"`
	Peers             int    `json:"peers"`
}

type ContainerStats struct {
	Name string `json:"name"` // 展示名（去栈前缀：node/pccs/agent；主容器名即栈名，去前缀后为空 → node）
	// ContainerName 真实 docker 容器名（每容器重启/停止/启动 /api/<action>?name= 用）
	ContainerName string  `json:"container_name"`
	State         string  `json:"state"` // running/exited/created…（仅 running 有资源统计，停止的也列出供面板提供「启动」入口）
	CPUPct        float64 `json:"cpu_pct"`
	MemUsage      uint64  `json:"mem_usage"`
	MemLimit      uint64  `json:"mem_limit"`
}

type DiskUsage struct {
	Path    string  `json:"path"`
	Total   uint64  `json:"total"`
	Used    uint64  `json:"used"`
	Avail   uint64  `json:"avail"`
	Percent float64 `json:"percent"`
}

type DockerDF struct {
	LayersSize      int64 `json:"layers_size"`
	ImageCount      int   `json:"image_count"`
	ContainerCount  int   `json:"container_count"`
	VolumeCount     int   `json:"volume_count"`
	VolumeUsedBytes int64 `json:"volume_used_bytes"`
}

type Probe struct {
	Configured bool   `json:"configured"`
	Reachable  bool   `json:"reachable"`
	StatusCode int    `json:"status_code,omitempty"`
	LatencyMs  int64  `json:"latency_ms,omitempty"`
	Error      string `json:"error,omitempty"`
}

type Overview struct {
	Now    time.Time       `json:"now"`
	Node   ContainerStatus `json:"node"`
	Chain  ChainInfo       `json:"chain"`
	Sync   SyncInfo        `json:"sync"`
	Joined bool            `json:"joined"`
	// JoinedText 人类可读的接入判定说明（未接入时给出原因）
	JoinedText  string           `json:"joined_text"`
	Stats       []ContainerStats `json:"stats"`
	DataDisk    *DiskUsage       `json:"data_disk,omitempty"`
	DockerDF    *DockerDF        `json:"docker_df,omitempty"`
	DockerErr   string           `json:"docker_error,omitempty"`
	PccsURL     string           `json:"pccs_url,omitempty"`
	Pccs        Probe            `json:"pccs"`
	Agent       ContainerStatus  `json:"agent"`
	Initialized bool             `json:"initialized"` // data 目录里已有 genesis.json
	Version     string           `json:"version"`     // 应用版本（ldflags 注入）
}

// ── HTTP 客户端工具 ──────────────────────────────────────────────

func httpClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}

// dockerClient 走 unix socket 的 Docker Engine API 客户端。
func dockerClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", dockerSock)
			},
		},
	}
}

func getJSON(c *http.Client, rawurl string, out any) error {
	resp, err := c.Get(rawurl)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
	}
	return json.Unmarshal(body, out)
}

func postJSON(c *http.Client, rawurl string, payload, out any) error {
	buf, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	resp, err := c.Post(rawurl, "application/json", bytes.NewReader(buf))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
	}
	return json.Unmarshal(body, out)
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// ── Docker Engine API ────────────────────────────────────────────

type dockerContainer struct {
	ID        string   `json:"Id"`
	Names     []string `json:"Names"`
	Image     string   `json:"Image"`
	State     string   `json:"State"`
	Status    string   `json:"Status"`
	StartedAt string   `json:"StartedAt"`
}

func listStackContainers(c *http.Client) ([]dockerContainer, error) {
	q := url.Values{}
	q.Set("all", "1")
	filters, _ := json.Marshal(map[string][]string{"name": {stackName}})
	q.Set("filters", string(filters))
	var out []dockerContainer
	if err := getJSON(c, "http://localhost/v1.41/containers/json?"+q.Encode(), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func toContainerStatus(containers []dockerContainer, suffix string) ContainerStatus {
	st := ContainerStatus{}
	for _, ct := range containers {
		if len(ct.Names) == 0 {
			continue
		}
		name := strings.TrimPrefix(ct.Names[0], "/")
		if name != stackName+suffix {
			continue
		}
		st.Found = true
		st.State = ct.State
		st.Status = ct.Status
		st.Image = ct.Image
		st.Running = ct.State == "running"
		if t, err := time.Parse(time.RFC3339Nano, ct.StartedAt); err == nil && !t.IsZero() {
			st.StartedAt = t
			st.UptimeStr = humanDuration(time.Since(t))
		}
		st.OK = true
		return st
	}
	st.OK = true // 查询成功，只是该组件不存在（如未部署 agent）
	return st
}

type dockerStats struct {
	CPUStats struct {
		CPUUsage struct {
			TotalUsage    uint64   `json:"total_usage"`
			PerCPUCores   []uint64 `json:"percpu_usage"`
			SystemCPUTime uint64   `json:"system_cpu_time"` // 部分版本字段名不同，忽略错误即可
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs     int    `json:"online_cpus"`
	} `json:"cpu_stats"`
	PreCPUStats struct {
		// ⚠️ TotalUsage 必须带显式 json tag：Go 的大小写不敏感匹配不忽略下划线，
		// 裸字段名 totalusage 匹配不上 total_usage → 永远解成 0，cpuDelta 变成
		// 「自容器启动的累计值」→ CPU% 虚高到数千（历史 bug，见 stats 单测）。
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
	} `json:"precpu_stats"`
	MemoryStats struct {
		Usage uint64 `json:"usage"`
		Limit uint64 `json:"limit"`
	} `json:"memory_stats"`
	Name string `json:"name"`
}

// containerStats 单次采样计算 CPU 百分比（docker API 的 precpu 差分）。
func containerStats(c *http.Client, id string) (ContainerStats, error) {
	var s dockerStats
	var cs ContainerStats
	if err := getJSON(c, fmt.Sprintf("http://localhost/v1.41/containers/%s/stats?stream=false", id), &s); err != nil {
		return cs, err
	}
	cpuDelta := int64(s.CPUStats.CPUUsage.TotalUsage) - int64(s.PreCPUStats.CPUUsage.TotalUsage)
	sysDelta := int64(s.CPUStats.SystemCPUUsage) - int64(s.PreCPUStats.SystemCPUUsage)
	ncores := s.CPUStats.OnlineCPUs
	if ncores == 0 {
		ncores = len(s.CPUStats.CPUUsage.PerCPUCores)
	}
	if cpuDelta > 0 && sysDelta > 0 && ncores > 0 {
		cs.CPUPct = float64(cpuDelta) / float64(sysDelta) * float64(ncores) * 100
	}
	cs.MemUsage = s.MemoryStats.Usage
	cs.MemLimit = s.MemoryStats.Limit
	return cs, nil
}

type dockerSystemDFVolumesEntry = struct {
	Name      string `json:"Name"`
	UsageData *struct {
		Used  uint64 `json:"Used"`
		Total uint64 `json:"Total"`
	} `json:"UsageData"`
}

func systemDF(c *http.Client) (*DockerDF, error) {
	var raw map[string]json.RawMessage
	if err := getJSON(c, "http://localhost/v1.41/system/df", &raw); err != nil {
		return nil, err
	}
	out := &DockerDF{}
	if v, ok := raw["LayersSize"]; ok {
		json.Unmarshal(v, &out.LayersSize)
	}
	if v, ok := raw["Images"]; ok {
		var arr []json.RawMessage
		json.Unmarshal(v, &arr)
		out.ImageCount = len(arr)
	}
	if v, ok := raw["Containers"]; ok {
		var arr []json.RawMessage
		json.Unmarshal(v, &arr)
		out.ContainerCount = len(arr)
	}
	if v, ok := raw["Volumes"]; ok {
		var vols []dockerSystemDFVolumesEntry
		if json.Unmarshal(v, &vols) == nil {
			out.VolumeCount = len(vols)
			for i := range vols {
				if vols[i].UsageData != nil {
					out.VolumeUsedBytes += int64(vols[i].UsageData.Used)
				}
			}
		}
	}
	return out, nil
}

func dataDiskUsage(path string) *DiskUsage {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return nil
	}
	bsize := uint64(st.Bsize)
	total := st.Blocks * bsize
	used := (st.Blocks - st.Bfree) * bsize
	avail := st.Bavail * bsize
	d := &DiskUsage{Path: path, Total: total, Used: used, Avail: avail}
	if used+avail > 0 {
		d.Percent = float64(used) / float64(used+avail) * 100
	}
	return d
}

// ── tee-node GraphQL / CometBFT RPC 探测 ─────────────────────

func fetchChain(c *http.Client) ChainInfo {
	info := ChainInfo{}
	// blockLimit: 30 —— 交易数柱状图/最近区块表的初始窗口（resolver 上限 100；
	// 前端另跨轮询累积至 120 块）
	q := `query { chain_overview(blockLimit: 30) { latest_height latest_time total_txs total_addresses blocks { height time num_txs } } validators }`
	var resp struct {
		Data struct {
			ChainOverview struct {
				LatestHeight   int        `json:"latest_height"`
				LatestTime     string     `json:"latest_time"`
				TotalTxs       int        `json:"total_txs"`
				TotalAddresses int        `json:"total_addresses"`
				Blocks         []BlockRow `json:"blocks"`
			} `json:"chain_overview"`
			Validators []string `json:"validators"`
		} `json:"data"`
		Errors []struct{ Message string } `json:"errors"`
	}
	if err := postJSON(c, nodeGQLURL, map[string]string{"query": q}, &resp); err != nil {
		info.Error = err.Error()
		return info
	}
	if len(resp.Errors) > 0 {
		info.Error = resp.Errors[0].Message
		return info
	}
	info.OK = true
	info.LatestHeight = resp.Data.ChainOverview.LatestHeight
	info.LatestTime = resp.Data.ChainOverview.LatestTime
	info.TotalTxs = resp.Data.ChainOverview.TotalTxs
	info.TotalAddresses = resp.Data.ChainOverview.TotalAddresses
	info.Blocks = resp.Data.ChainOverview.Blocks
	info.Validators = resp.Data.Validators
	return info
}

type rpcStatusResp struct {
	Result struct {
		SyncInfo struct {
			LatestBlockHeight string `json:"latest_block_height"`
			CatchingUp        bool   `json:"catching_up"`
		} `json:"sync_info"`
		NodeInfo struct {
			Network string `json:"network"`
			Moniker string `json:"moniker"`
		} `json:"node_info"`
	} `json:"result"`
}

type rpcNetInfoResp struct {
	Result struct {
		NPeers json.Number `json:"n_peers"`
		Peers  []struct {
			NodeID string `json:"id"`
		} `json:"peers"`
	} `json:"result"`
}

func fetchSync(c *http.Client) SyncInfo {
	sync := SyncInfo{}
	var st rpcStatusResp
	if err := getJSON(c, nodeRPCURL+"/status", &st); err != nil {
		sync.Error = err.Error()
		return sync
	}
	sync.OK = true
	sync.LatestBlockHeight = st.Result.SyncInfo.LatestBlockHeight
	sync.CatchingUp = st.Result.SyncInfo.CatchingUp
	sync.Network = st.Result.NodeInfo.Network
	sync.Moniker = st.Result.NodeInfo.Moniker

	var ni rpcNetInfoResp
	if err := getJSON(c, nodeRPCURL+"/net_info", &ni); err == nil {
		if n, err := ni.Result.NPeers.Int64(); err == nil {
			sync.Peers = int(n)
		} else {
			sync.Peers = len(ni.Result.Peers)
		}
	}
	return sync
}

func fetchPccs() Probe {
	p := Probe{Configured: pccsURL != ""}
	if !p.Configured {
		return p
	}
	// PCCS 探测专用 client：运营方镜像在 8081 提供 TLS（自签证书，QCNL 侧同样
	// use_secure_cert=false），跳过证书校验——仅测可达性/延迟，不承担安全验证职责。
	c := &http.Client{
		Timeout:   4 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
	}
	start := time.Now()
	resp, err := c.Get(pccsURL)
	p.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		p.Error = err.Error()
		return p
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	// PCCS 根路径可能返回非 200，只要完成 HTTP 往返即视为可达
	p.Reachable = true
	p.StatusCode = resp.StatusCode
	return p
}

// ── /api/overview ────────────────────────────────────────────────

// overviewCache 缓存 /api/overview 聚合结果（TTL 2s；过期先回旧值、后台单飞刷新）。
// 聚合涉及 Docker stats（每容器一次，顺序）+ 节点 GQL + RPC + PCCS 探测，全跑一遍要几秒。
var overviewCache = newTTLCache[Overview](2 * time.Second)

func handleOverview(w http.ResponseWriter, r *http.Request) {
	var ov Overview
	if r.URL.Query().Get("fresh") == "1" {
		ov = overviewCache.GetFresh(buildOverview) // 显式刷新：同步重新聚合
	} else {
		ov = overviewCache.Get(buildOverview)
	}
	ov.Now = time.Now() // 时间戳用当前时间，避免缓存值显得陈旧
	writeJSON(w, ov)
}

func buildOverview() Overview {
	ov := Overview{Now: time.Now(), PccsURL: pccsURL, Version: appVersion}
	ov.Initialized = fileExists(filepath.Join(dataDir, "token_chain_data", "config", "genesis.json"))

	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		dockEr string
		stats  []ContainerStats
		sdf    *DockerDF
	)
	run := func(f func()) { wg.Add(1); go func() { defer wg.Done(); f() }() }

	// 节点/agent 容器状态 + 每容器资源统计（一次列表、逐个 stats）
	run(func() {
		c := dockerClient(5 * time.Second)
		containers, err := listStackContainers(c)
		if err != nil {
			mu.Lock()
			dockEr = err.Error()
			ov.Node.Error = "docker: " + err.Error()
			ov.Agent.Error = "docker: " + err.Error()
			mu.Unlock()
			return
		}
		node := toContainerStatus(containers, "")
		agent := toContainerStatus(containers, "-agent")
		var local []ContainerStats
		for _, ct := range containers {
			if len(ct.Names) == 0 {
				continue
			}
			full := strings.TrimPrefix(ct.Names[0], "/")
			name := strings.TrimPrefix(strings.TrimPrefix(full, stackName), "-")
			if name == "" {
				// 主节点容器名就是栈名（tee-node-loader），去前缀后为空 → 用 node
				name = "node"
			}
			if ct.State != "running" {
				// 停止的容器也列出（无资源统计）：否则停止后从面板消失、无法再启动
				local = append(local, ContainerStats{Name: name, ContainerName: full, State: ct.State})
				continue
			}
			cs, err := containerStats(c, ct.ID)
			if err != nil {
				continue // 单容器 stats 失败不影响整体
			}
			cs.Name = name
			cs.ContainerName = full
			cs.State = ct.State
			local = append(local, cs)
		}
		sdfLocal, _ := systemDF(c)
		mu.Lock()
		ov.Node, ov.Agent = node, agent
		stats = append(stats, local...)
		sdf = sdfLocal
		mu.Unlock()
	})
	run(func() { ov.Chain = fetchChain(httpClient(4 * time.Second)) })
	run(func() { ov.Sync = fetchSync(httpClient(3 * time.Second)) })
	run(func() { ov.Pccs = fetchPccs() })
	run(func() { ov.DataDisk = dataDiskUsage(dataDir) })
	wg.Wait()

	ov.Stats = stats
	ov.DockerDF = sdf
	ov.DockerErr = dockEr

	// 接入判定：节点运行中 && RPC 可达 && （已同步完成 或 有 peer）
	switch {
	case !ov.Node.Found:
		ov.JoinedText = "tee-node 容器未创建（执行一键接入或 docker compose up -d tee-node）"
	case !ov.Node.Running:
		ov.JoinedText = fmt.Sprintf("tee-node 容器状态: %s", ov.Node.Status)
	case !ov.Sync.OK:
		ov.JoinedText = "RPC 暂不可达（节点可能仍在启动）: " + ov.Sync.Error
	case ov.Sync.Peers > 0 || !ov.Sync.CatchingUp:
		ov.Joined = true
		ov.JoinedText = fmt.Sprintf("已接入网络（%d peers，%s）", ov.Sync.Peers, map[bool]string{true: "同步中", false: "已同步"}[ov.Sync.CatchingUp])
	default:
		ov.JoinedText = "运行中但暂无 peer（等待组网：检查 boot peers / 主链注册）"
	}

	return ov
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("encode response: %v", err)
	}
}

// ── POST /api/init — 一键接入网络（逻辑在 internal/nodeinit，与 CLI `loader init` 共用）──

func handleInit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	res := nodeinit.Run(r.Context(), nodeinit.Opts{
		DataDir:    dataDir,
		ComposeDir: composeDir,
		GenesisURL: genesisURL,
		AlreadyRunning: func() bool {
			c := dockerClient(5 * time.Second)
			if containers, err := listStackContainers(c); err == nil {
				return toContainerStatus(containers, "").Running
			}
			return false
		},
	})
	// 容器/配置可能已变，作废缓存
	overviewCache.Invalidate()
	subnetStatusCache.Invalidate()
	writeJSON(w, res)
}

// ── GET /api/logs — 直读 tee-node 容器日志（Docker Engine API）───────────
//
// 不再代理 tee-node 的 HTTP /api/logs：不依赖 LOG_API_TOKEN、不要求节点存活，
// 容器停止/崩溃循环后仍能拉历史日志排障（正是启动失败时最需要的）。
// stdout+stderr 一并返回（与终端 docker logs 观感一致）。

func handleLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tail := q.Get("limit")
	if tail == "" {
		tail = "1200"
	}
	target := fmt.Sprintf("http://localhost/v1.41/containers/%s/logs?stdout=1&stderr=1&tail=%s",
		stackName, url.QueryEscape(tail))
	if since := q.Get("since"); since != "" {
		if ts, err := time.Parse(time.RFC3339, since); err == nil {
			target += fmt.Sprintf("&since=%d", ts.Unix())
		}
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	resp, err := dockerClient(20 * time.Second).Do(req)
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": fmt.Sprintf("Docker 不可达（daemon 在跑吗？）: %v", err)})
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != http.StatusOK {
		// 错误响应是 JSON {"message": ...}（如容器不存在）；兼容非 JSON 错误体
		var e struct {
			Message string `json:"message"`
		}
		msg := strings.TrimSpace(string(body))
		if json.Unmarshal(body, &e) == nil && e.Message != "" {
			msg = e.Message
		}
		writeJSON(w, map[string]any{"ok": false, "error": fmt.Sprintf("docker logs 失败（HTTP %d）: %s", resp.StatusCode, msg)})
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if demuxed, ok := tryDemuxDockerLogs(body); ok {
		body = demuxed
	}
	w.Write(body)
}

// tryDemuxDockerLogs 嗅探并剥离 docker 日志的复用帧头：每帧 = [1字节 stream(0/1/2)][3字节零][4字节大端长度][载荷]。
// stdout/stderr 按到达顺序拼接（不区分，与终端展示一致）；末尾不完整帧（LimitReader 截断）丢弃。
//
// 校验式嗅探而非信任 Content-Type：实测非 TTY 容器返回 application/vnd.docker.raw-stream
// （并非 "multiplexed"/"muxed"），旧判断永远不命中 → 帧头泄漏到前端，表现为每行日志
// 开头多出一个乱码字符（帧头末字节 = 载荷长度低字节，可打印 ASCII）。
// 任一帧校验失败（stream 非 0/1/2、保留字节非零）即判定为非复用流（如 TTY 容器的纯文本日志），
// 原样返回（ok=false）。
func tryDemuxDockerLogs(body []byte) ([]byte, bool) {
	if len(body) < 8 {
		return body, false
	}
	var out []byte
	rest := body
	for len(rest) >= 8 {
		if rest[0] > 2 || rest[1] != 0 || rest[2] != 0 || rest[3] != 0 {
			return body, false // 不是复用帧头 → 纯文本流，原样返回
		}
		size := int(rest[4])<<24 | int(rest[5])<<16 | int(rest[6])<<8 | int(rest[7])
		if size > len(rest)-8 {
			break // 末尾残帧（截断）：丢弃不完整尾巴，保留已解析部分
		}
		out = append(out, rest[8:8+size]...)
		rest = rest[8+size:]
	}
	return out, true
}

// ── 工具函数 ─────────────────────────────────────────────────────

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func humanDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	mins := int64(d.Minutes())
	switch {
	case mins < 60:
		return fmt.Sprintf("%d分钟", mins)
	case mins < 48*60:
		return fmt.Sprintf("%d小时%d分", mins/60, mins%60)
	default:
		return fmt.Sprintf("%d天%d小时", mins/1440, (mins%1440)/60)
	}
}

// ── main ─────────────────────────────────────────────────────────

// buildMux 构建面板路由表（/api/* + 静态前端，静态资源需先 SetAssets 注入）。
func buildMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/overview", handleOverview)
	mux.HandleFunc("/api/init", handleInit)
	// 重启/停止/启动单个栈容器（仪表盘「资源使用」卡每行按钮）：Docker API 直连，只允许本栈容器
	mux.HandleFunc("/api/restart", handleRestart)
	mux.HandleFunc("/api/stop", handleStop)
	mux.HandleFunc("/api/start", handleStart)
	// Agent 页（公网接入 sidecar）：GET 聚合容器状态 + 隧道/流量统计；POST action=start|stop
	mux.HandleFunc("/api/agent", handleAgentStatus)
	mux.HandleFunc("/api/agent/action", handleAgentAction)
	// 镜像版本检查与升级：推荐镜像来自运营方版本文件（按 CHAIN_ENV），当前镜像读本栈容器实际值
	mux.HandleFunc("/api/version-check", handleVersionCheck)
	mux.HandleFunc("/api/upgrade", handleUpgrade)
	mux.HandleFunc("/api/logs", handleLogs)
	// 启动基础环境检查（docker/compose、SGX 设备）：失败时前端阻断全部操作
	mux.HandleFunc("/api/env-check", handleEnvCheck)
	// 初始化向导：未初始化（缺 docker-compose.yml/.env 或身份密钥未生成）时前端据此进入向导页
	mux.HandleFunc("/api/setup-status", handleSetupStatus)
	mux.HandleFunc("/api/setup", handleSetup)
	// 向导第二阶段：初始化节点账户（提取 TEE 密封身份 + 充值门控）
	mux.HandleFunc("/api/account-init", handleAccountInit)
	// 向导第二阶段：中继链余额检测（前端轮询，充值到账自动展示；查询逻辑在 internal/relay）
	mux.HandleFunc("/api/relay-balance", handleRelayBalance)
	// 设置页：GET 读端口配置 / POST 保存并应用（写 .env → compose up -d → 监控目标就地切换）
	mux.HandleFunc("/api/settings", handleSettings)
	// 链上操作：代理到 tee-node /gql（带 X-Subnet-Ops-Token）。status 只读；op 按白名单派发 mutation。
	mux.HandleFunc("/api/subnet/status", handleSubnetStatus)
	mux.HandleFunc("/api/subnet/op", handleSubnetOp)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })

	if staticAssets != nil {
		// React 构建产物含 /assets/* 等子路径：交给 FileServer 自行路由/404，
		// /api/* 已显式注册优先级更高，不受影响。
		fileServer := http.FileServer(http.FS(staticAssets))
		mux.HandleFunc("/", fileServer.ServeHTTP)
	} else {
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	}
	return mux
}

// Mux 返回面板 HTTP 路由表：serve 模式直接挂载；GUI（wails）模式用其中的
// /api/* 做资产服务器中间件路由，静态页面由 wails 资产服务提供。
func Mux() *http.ServeMux { return buildMux() }

// Run 应用配置并启动监控服务（阻塞直到出错；无头 serve 模式入口）。
func Run(cfg Config) error {
	Setup(cfg)
	ln, err := listenWithShift(listenAddr)
	if err != nil {
		return err
	}
	log.Printf("tee-node-loader ui listening on %s (data=%s compose=%s stack=%s)", ln.Addr(), dataDir, composeDir, stackName)
	srv := &http.Server{Handler: Mux(), ReadHeaderTimeout: 10 * time.Second}
	return srv.Serve(ln)
}

// listenWithShift 绑定 TCP 监听；端口已被占用时自动向上顺延（最多试 100 个）——
// 同一台机器并行运行多个 stack 的面板时，第二个实例不再直接报错退出。
// 非占用类错误（如端口 <1024 无权限、地址非法）原样返回，不顺延。
func listenWithShift(addr string) (net.Listener, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("监听地址 %q 非法: %w", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("监听端口 %q 非法", portStr)
	}
	for i := 0; i <= 100; i++ {
		ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", host, port+i))
		if err == nil {
			if i > 0 {
				log.Printf("监听端口 %d 已被占用，自动顺延到 %d", port, port+i)
			}
			return ln, nil
		}
		if !errors.Is(err, syscall.EADDRINUSE) {
			return nil, err
		}
	}
	return nil, fmt.Errorf("端口 %d 起连续 100 个端口均被占用", port)
}
