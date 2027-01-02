// Package nodeinit 实现「一键接入网络」：导入 genesis/配置 → docker compose up -d tee-node
// （+ COMPOSE_PROFILES 启用的可选服务，如 pccs）。
// CLI（loader init）与 UI（POST /api/init）共用同一份逻辑，保证两条入口行为一致。
package nodeinit

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/computeflux/tee-node-loader/internal/prereq"
)

// Step 单步执行结果（JSON 字段与 UI 前端约定一致）。
type Step struct {
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
	OK     bool   `json:"ok"`
}

// Result 初始化总体结果。
type Result struct {
	OK    bool   `json:"ok"`
	Steps []Step `json:"steps"`
	Hint  string `json:"hint,omitempty"`
}

// Opts 初始化参数。
type Opts struct {
	DataDir    string // 数据目录（含 token_chain_data/ 与 import/）；空 = /data
	ComposeDir string // compose 项目目录（docker-compose.yml + .env）；空 = /compose
	GenesisURL string // genesis.json 下载地址（import 目录优先）
	Force      bool   // 已初始化时仍强制重新导入并 up（默认幂等跳过）
	// AlreadyRunning 可选钩子：报告 tee-node 容器是否已在运行（幂等短路用）。
	// CLI 传 nil（compose up 本身幂等）；UI 传 docker 状态查询。
	AlreadyRunning func() bool
}

// importFiles genesis/配置导入清单（import 目录中出现即拷贝到 config/）。
var importFiles = []string{
	"genesis.json", "config.toml", "node_key.json", "priv_validator_key.json", "addrbook.json",
}

func (o Opts) dataDir() string {
	if o.DataDir != "" {
		return o.DataDir
	}
	return "/data"
}

func (o Opts) composeDir() string {
	if o.ComposeDir != "" {
		return o.ComposeDir
	}
	return "/compose"
}

// Run 执行初始化（幂等：已初始化且容器运行中时直接返回）。
func Run(ctx context.Context, o Opts) Result {
	res := Result{OK: true}
	add := func(name, detail string, ok bool) {
		detail = truncate(strings.TrimSpace(detail), 800)
		res.Steps = append(res.Steps, Step{Name: name, Detail: detail, OK: ok})
		if !ok {
			res.OK = false
		}
	}

	dataDir := o.dataDir()
	chainDir := filepath.Join(dataDir, "token_chain_data")
	cfgDir := filepath.Join(chainDir, "config")
	importDir := filepath.Join(dataDir, "import")
	genesisPath := filepath.Join(cfgDir, "genesis.json")

	// 0. 幂等短路：genesis 已存在且容器在跑
	if fileExists(genesisPath) && !o.Force {
		if o.AlreadyRunning != nil && o.AlreadyRunning() {
			add("检查", "genesis 已存在且 tee-node 运行中，无需重复初始化", true)
			res.Hint = "节点已在运行；如需重启请执行 docker compose restart tee-node（或 loader restart）"
			return res
		}
	}

	// 1. .env 兜底（compose 需要；缺失时从模板复制）
	envPath := filepath.Join(o.composeDir(), ".env")
	if !fileExists(envPath) {
		if data, err := os.ReadFile(filepath.Join(o.composeDir(), ".env.example")); err == nil {
			if werr := os.WriteFile(envPath, data, 0o600); werr != nil {
				add("准备 .env", werr.Error(), false)
				return res
			}
			add("准备 .env", "已从 .env.example 复制（请之后按需修改端口/镜像 tag）", true)
		} else {
			add("准备 .env", "缺少 .env 与 .env.example: "+err.Error(), false)
			return res
		}
	} else {
		add("准备 .env", "已存在", true)
	}

	// 2. 数据目录
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		add("创建数据目录", err.Error(), false)
		return res
	}
	add("创建数据目录", cfgDir, true)

	// 3. 导入 genesis/配置（import 目录优先，其次 GENESIS_URL）
	var imported []string
	if entries, err := os.ReadDir(importDir); err == nil {
		for _, e := range entries {
			for _, want := range importFiles {
				if e.Name() != want {
					continue
				}
				src := filepath.Join(importDir, want)
				dst := filepath.Join(cfgDir, want)
				data, rerr := os.ReadFile(src)
				if rerr != nil {
					add("导入 "+want, rerr.Error(), false)
					continue
				}
				if werr := os.WriteFile(dst, data, 0o644); werr != nil {
					add("导入 "+want, werr.Error(), false)
					continue
				}
				imported = append(imported, want)
			}
		}
	}
	if len(imported) > 0 {
		add("导入配置", "已拷贝: "+strings.Join(imported, ", "), true)
	}

	if o.GenesisURL != "" && (!fileExists(genesisPath) || o.Force) {
		resp, err := httpClient().Get(o.GenesisURL)
		if err != nil {
			add("下载 genesis", o.GenesisURL+": "+err.Error(), false)
		} else {
			defer resp.Body.Close()
			if resp.StatusCode/100 != 2 {
				add("下载 genesis", fmt.Sprintf("%s: HTTP %d", o.GenesisURL, resp.StatusCode), false)
			} else {
				data, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
				if werr := os.WriteFile(genesisPath, data, 0o644); werr != nil {
					add("下载 genesis", werr.Error(), false)
				} else {
					add("下载 genesis", fmt.Sprintf("%s → %s（%d 字节）", o.GenesisURL, genesisPath, len(data)), true)
				}
			}
		}
	}
	if !fileExists(genesisPath) {
		add("genesis.json", "未找到：请把运营方提供的 genesis.json 等放入 "+importDir+"/，或设置 GENESIS_URL / --genesis-url（初始化向导生成的已直接位于 config/）", false)
		res.Hint = "genesis 获取方式见 README「节点初始化」"
		return res
	}

	// 3.5 补齐运行默认文件（只补缺，不覆盖；详见 defaults.go）：
	//   - data/ 目录 + priv_validator_state.json：节点签名状态的持久化位置（NewWAL 启动时会建 data/，
	//     这里补齐免依赖其内部时序，并对齐 v2 目录布局）
	//   - config.toml：tee-node 不读（共识配置在代码内构建），为 v2 目录一致性与宿主 cometbft CLI 调试保留
	if created, derr := EnsureRuntimeDefaults(chainDir); derr != nil {
		add("准备默认配置", derr.Error(), false)
		return res
	} else if len(created) > 0 {
		add("准备默认配置", "已生成: "+strings.Join(created, ", ")+"（已有文件不覆盖）", true)
	}

	// 4. docker compose up -d tee-node（宿主/容器内均可，走本机 docker CLI + daemon）
	out, err := composeExec(ctx, o, 3*time.Minute, "up", "-d", "tee-node")
	if err != nil {
		add("启动 tee-node", fmt.Sprintf("%v\n%s", err, out), false)
		res.Hint = "docker compose 输出见上；常见原因：镜像拉取失败（检查 .env TEE_NODE_TAG）、SGX 设备缺失（loader prereqs）"
	} else {
		add("启动 tee-node", tailLines(out, 10), true)
		res.Hint = "启动后监控面板会自动轮询同步状态与 peer 数；首次 DKG/主链注册等步骤见 tee-node docs/init_chain.md"
	}

	// 4.5 PCCS（COMPOSE_PROFILES 控制的可选服务）：单服务指名的 `up -d tee-node` 不会连带创建
	// profile 服务，这里单独尽力启动。失败不阻断主流程（tee-node 已拉起，不动 res.OK），
	// 面板 PCCS 探针会显示不可达；可手动 docker compose up -d pccs，或把 PCCS_URL 指向宿主已有服务。
	// 注意：ReadEnv 接收的是目录（内部拼 .env），不是 .env 文件路径
	if strings.Contains(prereq.ReadEnv(o.composeDir())["COMPOSE_PROFILES"], "pccs") {
		pout, perr := composeExec(ctx, o, 5*time.Minute, "up", "-d", "pccs") // 首次可能需拉取镜像
		if perr != nil {
			res.Steps = append(res.Steps, Step{
				Name:   "启动 PCCS",
				Detail: fmt.Sprintf("%v\n%s（可选服务，不影响 tee-node；可手动 docker compose up -d pccs 重试）", perr, truncate(pout, 400)),
				OK:     false,
			})
		} else {
			add("启动 PCCS", tailLines(pout, 5), true)
		}
	}
	return res
}

// composeExec 以固定项目参数（--project-directory/-f/--env-file）执行 docker compose 子命令，
// 返回合并的 stdout+stderr。Run 与 AccountBootstrap（account.go）共用。
// ComposeUp 执行 docker compose up -d：作用于全部启用 profile，配置有变化
// （如宿主端口映射）的服务会被重建。供设置页「保存并应用」复用。
func ComposeUp(ctx context.Context, o Opts, timeout time.Duration) (string, error) {
	return composeExec(ctx, o, timeout, "up", "-d")
}

// ComposeRun 导出 compose CLI 调用供其他包使用（如 ui Agent 页启停 profile 服务）：
// args 追加在 `compose --project-directory <dir> -f <dir>/docker-compose.yml --env-file <dir>/.env` 之后。
func ComposeRun(ctx context.Context, o Opts, timeout time.Duration, args ...string) (string, error) {
	return composeExec(ctx, o, timeout, args...)
}

func composeExec(ctx context.Context, o Opts, timeout time.Duration, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	full := append([]string{
		"compose",
		"--project-directory", o.composeDir(),
		"-f", filepath.Join(o.composeDir(), "docker-compose.yml"),
		"--env-file", filepath.Join(o.composeDir(), ".env"),
	}, args...)
	cmd := exec.CommandContext(cctx, "docker", full...)
	cmd.Dir = o.composeDir()
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}

func httpClient() *http.Client { return &http.Client{Timeout: 30 * time.Second} }

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(lines[len(lines)-n:], "\n")
}
