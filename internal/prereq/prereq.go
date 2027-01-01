// Package prereq 部署前置检查（原 scripts/check-prereqs.sh 的 Go 移植）：
// docker / compose 插件、SGX 设备、数据目录可写、宿主端口占用。
package prereq

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Level 检查级别。
type Level int

const (
	Pass Level = iota
	Warn
	Fail
)

func (l Level) String() string {
	switch l {
	case Pass:
		return "PASS"
	case Warn:
		return "WARN"
	default:
		return "FAIL"
	}
}

// Item 单条检查结果。
type Item struct {
	Level Level
	Msg   string
}

// Report 汇总结果。
type Report struct {
	Items    []Item
	Fails    int
	Warnings int
}

func (r *Report) add(l Level, format string, a ...any) {
	r.Items = append(r.Items, Item{Level: l, Msg: fmt.Sprintf(format, a...)})
	if l == Fail {
		r.Fails++
	} else if l == Warn {
		r.Warnings++
	}
}

// Env 解析后的 .env 键值表（nil = 文件不存在）。
type Env map[string]string

// get 取非空值，缺省回退 def。
func (e Env) get(key, def string) string {
	if e != nil {
		if v := e[key]; v != "" {
			return v
		}
	}
	return def
}

// ReadEnv 读取目录下的 .env（KEY=VALUE，忽略注释/空行，去引号）；文件不存在返回 nil。
func ReadEnv(dir string) Env {
	env := Env{}
	f, err := os.Open(filepath.Join(dir, ".env"))
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		env[k] = v
	}
	return env
}

// Opts 检查参数。Dir 为 stack 目录（.env / 数据目录所在）；Simulation 覆盖 OE_SIMULATION。
type Opts struct {
	Dir        string
	Simulation bool
	ExtraPorts []int // 额外端口检查（如 UI 监听端口）
}

// sgxDevices 硬件 TEE 模式必需的 SGX 设备文件。
var sgxDevices = []string{"/dev/sgx_enclave", "/dev/sgx_provision"}

// dockerProbe docker 环境探测结果（CLI prereqs 与 UI 启动门控共用）。
type dockerProbe struct {
	Bin       string // docker 二进制路径；空 = 未安装
	Version   string // docker --version 输出
	DaemonOK  bool   // daemon 可达且当前用户有权限
	ComposeOK bool   // compose v2 插件可用
	ComposeV  string // docker compose version --short 输出
}

func probeDocker() dockerProbe {
	p := dockerProbe{}
	bin, err := exec.LookPath("docker")
	if err != nil {
		return p
	}
	p.Bin = bin
	out, _ := exec.Command(bin, "--version").Output()
	p.Version = strings.TrimSpace(string(out))
	if exec.Command(bin, "info").Run() != nil {
		return p
	}
	p.DaemonOK = true
	if exec.Command(bin, "compose", "version").Run() != nil {
		return p
	}
	p.ComposeOK = true
	v, _ := exec.Command(bin, "compose", "version", "--short").Output()
	p.ComposeV = strings.TrimSpace(string(v))
	return p
}

// Run 执行全部检查。
func Run(o Opts) *Report {
	r := &Report{}
	env := ReadEnv(o.Dir)
	sim := o.Simulation || env.get("OE_SIMULATION", "") == "1"

	// docker / daemon / compose
	d := probeDocker()
	if d.Bin == "" {
		r.add(Fail, "未找到 docker（安装: https://docs.docker.com/engine/install/）")
	} else {
		r.add(Pass, "docker %s", d.Version)
		if !d.DaemonOK {
			r.add(Fail, "docker daemon 不可达或当前用户无权限（加入 docker 组: sudo usermod -aG docker $USER 后重新登录）")
		} else {
			r.add(Pass, "docker daemon 可达（当前用户可执行 docker，无需 sudo）")
			if !d.ComposeOK {
				r.add(Fail, "缺少 docker compose v2 插件")
			} else {
				r.add(Pass, "compose 插件 %s", d.ComposeV)
			}
		}
	}

	// SGX 设备（硬件 TEE 模式必需）
	for _, dev := range sgxDevices {
		if _, err := os.Stat(dev); err == nil {
			r.add(Pass, "%s 存在", dev)
		} else if sim {
			r.add(Warn, "%s 缺失（OE_SIMULATION=1 模拟模式可继续；生产验证者需硬件 SGX）", dev)
		} else {
			r.add(Fail, "%s 缺失：需 Intel SGX DCAP 驱动（硬件模式），或设 OE_SIMULATION=1 用模拟模式", dev)
		}
	}

	// .env / 数据目录
	if _, err := os.Stat(filepath.Join(o.Dir, ".env")); err != nil {
		r.add(Warn, ".env 不存在（install 会自动生成；手动 compose 部署需 cp .env.example .env）")
	} else {
		r.add(Pass, ".env 存在")
	}
	dataDir := env.get("DATA_DIR", ".")
	if !filepath.IsAbs(dataDir) {
		dataDir = filepath.Join(o.Dir, dataDir)
	}
	if err := os.MkdirAll(dataDir, 0o755); err == nil {
		if err := accessCheck(dataDir); err == nil {
			r.add(Pass, "数据目录 %s 可写", dataDir)
		} else {
			r.add(Fail, "数据目录 %s 不可写（检查权限/属主）", dataDir)
		}
	} else {
		r.add(Fail, "数据目录 %s 创建失败: %v", dataDir, err)
	}

	// 端口占用（尝试绑定；被占仅 WARN——可能是本栈旧实例，复用无妨）
	portChecks := []struct {
		key   string
		def   int
		label string
	}{
		{"P2P_PORT", 30150, "tee-node P2P"},
		{"RPC_PORT", 30151, "CometBFT RPC"},
		{"GQL_PORT", 30152, "GraphQL"},
		{"LOCAL_TUNNEL_PORT", 19000, "local_tunnel"},
	}
	for _, pc := range portChecks {
		n, _ := strconv.Atoi(env.get(pc.key, fmt.Sprint(pc.def)))
		checkPort(r, n, pc.label)
	}
	for _, n := range o.ExtraPorts {
		checkPort(r, n, "UI")
	}
	return r
}

func checkPort(r *Report, port int, label string) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		r.add(Warn, "端口 %d（%s）已被占用——若为本栈旧实例可复用，否则改 .env 对应 *_PORT", port, label)
		return
	}
	ln.Close()
	r.add(Pass, "端口 %d（%s）空闲", port, label)
}

func accessCheck(dir string) error {
	probe := filepath.Join(dir, ".write-probe-"+strconv.Itoa(os.Getpid()))
	f, err := os.OpenFile(probe, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	f.Close()
	os.Remove(probe)
	return nil
}

// ── UI 启动门控：基础环境检查（不依赖 stack 目录）─────────────────

// BaseItem 单项基础检查结果（name 语言中立，detail 为版本信息或修复指引）。
type BaseItem struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// BaseResult 基础环境检查汇总；任一失败 OK=false（UI 据此阻断全部操作）。
type BaseResult struct {
	OK    bool       `json:"ok"`
	Items []BaseItem `json:"items"`
}

// RunBase 只做部署节点所需的最基础环境检查：docker 二进制 / daemon /
// compose v2 插件 + SGX 设备文件。不读 .env、不查端口/目录（那些依赖 stack，
// 由 Run 承担）。UI 在启动 loading 阶段调用——任一失败即红色报警并阻断一切操作。
func RunBase() BaseResult {
	res := BaseResult{OK: true}
	add := func(name string, ok bool, detail string) {
		res.Items = append(res.Items, BaseItem{Name: name, OK: ok, Detail: detail})
		if !ok {
			res.OK = false
		}
	}

	d := probeDocker()
	switch {
	case d.Bin == "":
		add("docker", false, "未找到，安装 Docker Engine: https://docs.docker.com/engine/install/")
		add("docker daemon", false, "未安装 docker")
		add("docker compose", false, "未安装 docker")
	default:
		add("docker", true, d.Version)
		if !d.DaemonOK {
			add("docker daemon", false, "daemon 不可达或当前用户无权限（加入 docker 组: sudo usermod -aG docker $USER 后重新登录）")
			add("docker compose", false, "docker daemon 不可用")
		} else {
			add("docker daemon", true, "可达（当前用户可执行 docker，无需 sudo）")
			if !d.ComposeOK {
				add("docker compose", false, "缺少 docker compose v2 插件（安装 docker-compose-plugin 包）")
			} else {
				add("docker compose", true, d.ComposeV)
			}
		}
	}

	for _, dev := range sgxDevices {
		if _, err := os.Stat(dev); err == nil {
			add(dev, true, "存在")
		} else {
			add(dev, false, "缺失：需 Intel SGX DCAP 驱动（硬件 TEE 模式必需）")
		}
	}
	return res
}
