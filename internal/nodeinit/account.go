// account.go — 「初始化节点账户」（向导第二阶段）：身份提取 + 充值门控。
//
// tee-node 支持账户初始化模式（TEE_NODE_ACCOUNT_INIT=1，见其 main.go）：在 TEE 内
// 生成/加载密封身份密钥 → 向 stdout 输出带标记的 JSON → 立即退出——不连主链、不起
// 子网服务，天然避免「无余额时 map_account 失败导致崩溃循环」。loader 用
// `docker compose run --rm` 一次性调用（复用 tee-node 服务定义：卷挂载/SGX 设备/.env
// 与正式节点完全一致，密封密钥落在同一数据目录，后续正式运行加载同一身份），
// 解析 JSON 得到 Ed25519 中继链账户等身份信息展示给用户充值。
//
// ⚠️ JSON 标记字符串与 tee-node main.go 的 AccountJSONBegin/End 耦合，修改需同步。

package nodeinit

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/computeflux/tee-node-loader/internal/prereq"
)

// MarkerName 账户初始化完成标记（写在数据根目录下）：容器以 root 运行并可能把
// token_chain_data/config 锁成 0700，非 root 的 loader 进程无法 stat sealed 密钥；
// 提取成功时由本流程落一个用户可写的标记文件，作为「身份已就绪」的兜底判据
// （handleSetupStatus 的 identity_ready = 标记存在 或 sealed 密钥可 stat）。
const MarkerName = ".account-init-done"

// tee-node 账户初始化模式的 JSON 输出标记（与 tee-node main.go 常量一致）。
const (
	jsonBeginMarker = "===TEE_NODE_ACCOUNT_JSON_BEGIN==="
	jsonEndMarker   = "===TEE_NODE_ACCOUNT_JSON_END==="
)

// AccountInfo 节点身份 + 充值门控信息。
type AccountInfo struct {
	Ed25519      string `json:"ed25519"`                 // 中继链账户 SS58（充值到此）
	P2PKey       string `json:"p2p_key,omitempty"`       // P2P 身份密钥 SS58
	Validator    string `json:"validator,omitempty"`     // 子网验证者地址（HEX40）
	ETH          string `json:"eth,omitempty"`           // ETH 格式地址
	BLS          string `json:"bls,omitempty"`           // BLS12381 公钥（hex）
	ChainEnv     string `json:"chain_env,omitempty"`     // .env CHAIN_ENV
	NetworkLabel string `json:"network_label,omitempty"` // 该环境的中继链显示名
}

// MarkerInfo 账户初始化标记（数据根目录 .account-init-done）的 JSON 结构，
// 供链上操作（secret_register 需要 validator_id/p2p_id/bls）在重启后读取节点身份。
type MarkerInfo struct {
	Ed25519   string `json:"ed25519"`
	P2PKey    string `json:"p2p_key"`
	BLS       string `json:"bls"`
	Validator string `json:"validator"`
	At        string `json:"at"`
}

// ReadMarker 读取数据目录下的账户初始化标记；缺失/损坏时 ok=false。
func ReadMarker(dataDir string) (MarkerInfo, bool) {
	p := filepath.Join(dataDir, MarkerName)
	b, err := os.ReadFile(p)
	if err != nil {
		return MarkerInfo{}, false
	}
	var m MarkerInfo
	if json.Unmarshal(b, &m) != nil || m.Ed25519 == "" {
		return MarkerInfo{}, false
	}
	return m, true
}

// AccountResult 账户初始化结果（steps/hint 与 nodeinit.Result 同构，便于 UI 复用）。
type AccountResult struct {
	OK    bool         `json:"ok"`
	Steps []Step       `json:"steps"`
	Info  *AccountInfo `json:"info,omitempty"`
	Hint  string       `json:"hint,omitempty"`
}

// networkLabels 各 CHAIN_ENV 的中继链显示名（与 tee-node config 的 NetworkLabel 语义一致）。
var networkLabels = map[string]string{
	"main":  "Polkadot Asset Hub（主网中继）",
	"test":  "Paseo Asset Hub（测试网中继）",
	"local": "本地自建中继链",
}

// teeAccountIdentity 与 tee-node crypto.AccountIdentity 的 JSON 字段一一对应。
type teeAccountIdentity struct {
	ValidatorAddress string `json:"validator_address"`
	ValidatorPubKey  string `json:"validator_pub_key"`
	Ed25519          string `json:"ed25519"`
	EthAddress       string `json:"eth_address"`
	BLS12381         string `json:"bls12381"`
	P2PKey           string `json:"p2p_key"`
}

// AccountBootstrap 初始化节点账户（幂等）：一次性容器运行 tee-node 账户模式，
// 提取/生成 TEE 密封身份并返回；主链注册（map_account）由正式「启动节点」时自动完成，
// 本阶段只负责把账户交给用户充值。UI（POST /api/account-init）与 CLI 共用。
func AccountBootstrap(ctx context.Context, o Opts) AccountResult {
	res := AccountResult{OK: true}
	add := func(name, detail string, ok bool) {
		detail = truncate(strings.TrimSpace(detail), 800)
		res.Steps = append(res.Steps, Step{Name: name, Detail: detail, OK: ok})
		if !ok {
			res.OK = false
		}
	}

	composeFile := filepath.Join(o.composeDir(), "docker-compose.yml")
	envPath := filepath.Join(o.composeDir(), ".env")
	if !fileExists(composeFile) || !fileExists(envPath) {
		add("检查", "stack 文件缺失（docker-compose.yml/.env）：请先完成初始化向导或执行 loader install", false)
		return res
	}

	// 注意：ReadEnv 接收的是目录（内部拼 .env），不是 .env 文件路径
	info := AccountInfo{ChainEnv: prereq.ReadEnv(o.composeDir())["CHAIN_ENV"]}
	info.NetworkLabel = networkLabels[info.ChainEnv]

	// 一次性容器运行账户模式（LOG_STDOUT=0 让 stdout 只留 JSON；--rm 用完即删，
	// 不与正式节点容器抢名字/端口）。新镜像秒级退出；旧镜像不认识该环境变量时
	// 会跑完整节点（连主链失败后退出或阻塞到超时），输出中无 JSON 标记 → 走下方报错。
	out, err := composeExec(ctx, o, 5*time.Minute, "run", "--rm", "--no-deps",
		"-e", "TEE_NODE_ACCOUNT_INIT=1", "-e", "LOG_STDOUT=0", "tee-node")

	if id, ok := parseAccountIdentity(out); ok {
		info.Ed25519 = id.Ed25519
		info.P2PKey = id.P2PKey
		info.Validator = id.ValidatorAddress
		info.ETH = id.EthAddress
		info.BLS = id.BLS12381
		add("初始化节点账户", fmt.Sprintf("TEE 密封身份已生成/加载：Ed25519 %s · validator %s", info.Ed25519, shortAddr(info.Validator)), true)
		writeMarker(o, info) // 尽力而为：目录不可写时仅影响下次启动的向导门控判定
		res.Info = &info
		res.Hint = fmt.Sprintf("请在 %s 为上述 Ed25519 账户充值余额，然后点「启动节点」——tee-node 启动时会自动提交主链注册交易（map_account）。若提示 Transaction is temporarily banned，请等待几分钟后重试。", info.NetworkLabel)
		return res
	}

	detail := truncate(strings.TrimSpace(out), 600)
	if err != nil {
		detail = fmt.Sprintf("%v\n%s", err, detail)
	}
	add("初始化节点账户", detail, false)
	res.Hint = "输出中无账户 JSON：tee-node 镜像不支持 TEE_NODE_ACCOUNT_INIT 模式——请用新版 tee-node 代码重建镜像（hack/build.sh）并更新 .env TEE_NODE_TAG；容器启动失败（镜像拉取/SGX 设备）见上方输出"
	return res
}

// parseAccountIdentity 从容器输出中按标记截取 JSON 并解析（stdout 允许混有日志噪声）。
func parseAccountIdentity(out string) (*teeAccountIdentity, bool) {
	start := strings.Index(out, jsonBeginMarker)
	end := strings.Index(out, jsonEndMarker)
	if start < 0 || end <= start {
		return nil, false
	}
	seg := out[start+len(jsonBeginMarker) : end]
	var id teeAccountIdentity
	if json.Unmarshal([]byte(strings.TrimSpace(seg)), &id) != nil || id.Ed25519 == "" {
		return nil, false
	}
	return &id, true
}

// writeMarker 在数据根目录写账户初始化标记（节点身份 + 时间），供链上操作读取。
func writeMarker(o Opts, info AccountInfo) {
	p := filepath.Join(o.dataDir(), MarkerName)
	m := MarkerInfo{
		Ed25519:   info.Ed25519,
		P2PKey:    info.P2PKey,
		BLS:       info.BLS,
		Validator: info.Validator,
		At:        time.Now().Format(time.RFC3339),
	}
	data, err := json.Marshal(m)
	if err != nil {
		return
	}
	_ = os.WriteFile(p, append(data, '\n'), 0o644)
}

// shortAddr 压缩展示用地址（前 8 + … + 后 6）。
func shortAddr(s string) string {
	if len(s) <= 16 {
		return s
	}
	return s[:8] + "…" + s[len(s)-6:]
}
