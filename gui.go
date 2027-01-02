// GUI 模式（Wails v3 桌面应用）：把监控面板装进系统 WebView 窗口，双击即用。
//
// 架构决策（前端零改动）：仪表板所有 /api/* 请求经 wails 资产服务器中间件路由到
// internal/ui 的路由表——与无头 serve 模式（`loader ui`/`loader serve`）同一份
// Handler；静态页面由 wails 直接 AssetFileServerFS(internal/ui 内嵌的 web/)。
// 因此 GUI 与 serve 共享同一套逻辑，无独立 bindings 层，前端只有一份代码。
//
// 注意：GUI 需要桌面环境（Linux: X11/Wayland + WebKitGTK；Windows/macOS 原生）。
// 无头服务器请用 serve 模式：`tee-node-loader serve`（stack 目录由当前目录 state/.env 解析）。
package main

import (
	"errors"
	"flag"
	"fmt"
	"hash/fnv"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/computeflux/tee-node-loader/internal/nodeinit"
	"github.com/computeflux/tee-node-loader/internal/prereq"
	"github.com/computeflux/tee-node-loader/internal/stackstate"
	"github.com/computeflux/tee-node-loader/internal/ui"
)

// stackNameFor 解析 stack 身份名（compose 项目名/容器名前缀，面板据此过滤本栈容器）：
// 读 compose 目录 .env 的 STACK_NAME（向导/install 生成时按目录名写入，同机多栈各自隔离）；
// 旧 stack 没有该变量 → 回落历史默认值，保持既有部署行为不变。
func stackNameFor(dir string) string {
	if sn := strings.TrimSpace(prereq.ReadEnv(dir)["STACK_NAME"]); sn != "" {
		return sn
	}
	return nodeinit.LegacyStackName
}

// resolveStackDir 解析 stack 目录：显式传参 > 上次记录的目录（仍有效）> 当前工作目录。
// 记录持久化在当前目录的 tee-node-loader-state.json，或 TEE_NODE_LOADER_STATE 指定路径
// （internal/stackstate）。gui/serve 面板入口已不再提供 --dir，一律传空串走 config 解析；
// 仅 account-init / compose 直通等 CLI 命令保留显式目录参数。
func resolveStackDir(flagVal string) string {
	if v := strings.TrimSpace(flagVal); v != "" {
		return v
	}
	st, ok := stackstate.Load()
	if ok && st.Dir != "" {
		return st.Dir
	}
	return "."
}

// uiOverrides 命令行显式覆盖项（空 = 回落 stack 目录 .env / 内置默认）。
type uiOverrides struct {
	GQL           string
	RPC           string
	PCCSURL       string
	AgentStatsURL string
	LogToken      string
	GenesisURL    string
	DataDir       string
	ComposeDir    string
}

// resolveUIConfig 解析面板配置（优先级：显式覆盖 > .env > 内置默认）。
// GUI 与 serve 模式共用；cfg.ListenAddr 仅 serve 模式使用。
func resolveUIConfig(dir string, ov uiOverrides) (ui.Config, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return ui.Config{}, err
	}
	// 启动即持久化解析出的 stack 目录（当前目录 tee-node-loader-state.json，或
	// TEE_NODE_LOADER_STATE 指定）：下次启动直接复用；目录还不是合法
	// stack（向导尚未生成文件）也先记录——状态文件按工作目录隔离，记录失效后
	// Load 自动回落并覆盖。写入失败仅告警不阻断启动。
	if serr := stackstate.Save(absDir); serr != nil {
		fmt.Printf("! 记录 stack 目录失败: %v\n", serr)
	}
	env := prereq.ReadEnv(absDir) // 可能为 nil（无 .env）
	get := func(k, def string) string {
		if env != nil {
			if v := strings.TrimSpace(env[k]); v != "" {
				return v
			}
		}
		return def
	}

	// PCCS：compose 网络别名（http://pccs:8081）在宿主进程不可解析 → 改写为 127.0.0.1:PCCS_PORT
	pccs := firstNonEmpty(ov.PCCSURL, get("PCCS_URL", ""))
	if pccs != "" {
		if u, uerr := url.Parse(pccs); uerr == nil && u.Hostname() == "pccs" {
			u.Host = "127.0.0.1:" + get("PCCS_PORT", "8081")
			pccs = u.String()
		}
	}

	dataDir := ov.DataDir
	if dataDir == "" {
		dataDir = get("DATA_DIR", ".")
		if !filepath.IsAbs(dataDir) {
			dataDir = filepath.Join(absDir, dataDir)
		}
	}
	composeDir := ov.ComposeDir
	if composeDir == "" {
		composeDir = absDir
	}

	return ui.Config{
		ListenAddr: ":" + get("UI_PORT", "31000"), // 仅 serve 模式使用
		NodeGQLURL: firstNonEmpty(ov.GQL, fmt.Sprintf("http://127.0.0.1:%s/gql", get("GQL_PORT", "30152"))),
		NodeRPCURL: firstNonEmpty(ov.RPC, fmt.Sprintf("http://127.0.0.1:%s", get("RPC_PORT", "30151"))),
		PCCSURL:    pccs,
		// Agent 统计端点：宿主侧访问 = agent 容器发布到回环的端口（compose 仅以
		// 127.0.0.1 发布 AGENT_STATS_PORT → 容器 9601）
		AgentStatsURL: firstNonEmpty(ov.AgentStatsURL, get("AGENT_STATS_URL", ""),
			fmt.Sprintf("http://127.0.0.1:%s/stats", get("AGENT_STATS_PORT", "9601"))),
		LogToken:   firstNonEmpty(ov.LogToken, get("LOG_API_TOKEN", "")),
		DataDir:    dataDir,
		ComposeDir: composeDir,
		GenesisURL: firstNonEmpty(ov.GenesisURL, get("GENESIS_URL", "")),
		StackName:  stackNameFor(composeDir),
		Version:    version, // main 包变量：ldflags -X main.version 注入
	}, nil
}

// stackIDHash stack 目录绝对路径的稳定短哈希（GUI 单实例锁 ID 用；
// 路径含 / 等字符，不适合直接做实例标识）。
func stackIDHash(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	h := fnv.New64a()
	h.Write([]byte(abs))
	return strconv.FormatUint(h.Sum64(), 16)
}

// runGUI 启动桌面应用（无参数运行 = GUI 模式）。
func runGUI(args []string) error {
	// 无头环境前置拦截：Linux 下 DISPLAY/WAYLAND_DISPLAY 均缺失时，wails 只会吐 GTK
	// 「Failed to open display」警告后静默退出（不走 error 返回路径，友好提示打不出来），
	// 用户看到的就是「直接退出」。这里明确报错并给出 serve 替代命令。
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("未检测到图形环境（DISPLAY / WAYLAND_DISPLAY 均未设置），无法启动桌面窗口；无头服务器请用: tee-node-loader serve")
	}
	fs := flag.NewFlagSet("gui", flag.ExitOnError)
	gql := fs.String("gql", "", "节点 GraphQL URL（默认 http://127.0.0.1:$GQL_PORT/gql）")
	rpc := fs.String("rpc", "", "CometBFT RPC URL（默认 http://127.0.0.1:$RPC_PORT）")
	pccsURL := fs.String("pccs-url", "", "PCCS 探测 URL（默认 .env PCCS_URL）")
	agentStatsURL := fs.String("agent-stats-url", "", "Agent 统计 URL（默认 http://127.0.0.1:$AGENT_STATS_PORT/stats）")
	logToken := fs.String("log-token", "", "tee-node /api/logs 的 X-Log-Token（默认 .env LOG_API_TOKEN）")
	genesisURL := fs.String("genesis-url", "", "GENESIS_URL（默认 .env）")
	dataDir := fs.String("data-dir", "", "节点数据目录（磁盘统计/genesis 导入；默认 .env DATA_DIR）")
	composeDir := fs.String("compose-dir", "", "compose 项目目录（一键接入用；默认 stack 目录）")
	fs.Parse(args)

	stackDir := resolveStackDir("")
	cfg, err := resolveUIConfig(stackDir, uiOverrides{
		GQL: *gql, RPC: *rpc, PCCSURL: *pccsURL, AgentStatsURL: *agentStatsURL, LogToken: *logToken,
		GenesisURL: *genesisURL, DataDir: *dataDir, ComposeDir: *composeDir,
	})
	if err != nil {
		return err
	}
	ui.Setup(cfg)

	app := application.New(application.Options{
		Name:        "Computeflux Minter",
		Description: "TEE 服务节点一键部署与监控",
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(frontendFS()),
			Middleware: func(next http.Handler) http.Handler {
				// /api/* → 面板路由表（与 serve 模式同一份 Handler）；其余交给 wails 静态资产服务
				api := ui.Mux()
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					p := r.URL.Path
					if strings.HasPrefix(p, "/api/") || p == "/healthz" {
						api.ServeHTTP(w, r)
						return
					}
					next.ServeHTTP(w, r)
				})
			},
		},
		SingleInstance: &application.SingleInstanceOptions{
			// 按 stack 目录隔离：同机多个 stack 的 GUI 可并存互不顶掉；
			// 同一 stack 重复启动仍是单实例（唤起已有窗口）。
			UniqueID: "compute-flux-tee-node-loader-" + stackIDHash(stackDir),
		},
	})

	// 无边框窗口 + 自绘 AppHeader/ResizeHandles（与 token-client 同款外观；
	// 窗口控制/原生 resize 走 wails runtime，serve 浏览器模式下自动降级隐藏）
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:          "Computeflux Minter",
		Width:          1280,
		Height:         860,
		MinWidth:       900,
		MinHeight:      560,
		Frameless:      true,
		BackgroundType: application.BackgroundTypeTransparent,
		Linux: application.LinuxWindow{
			WindowIsTranslucent: true,
		},
	})

	return app.Run()
}
