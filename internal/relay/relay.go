// Package relay — 中继链（Substrate · revive）链上查询。
//
// 目前只做一件事：节点账户余额检测。初始化向导「节点账户」阶段把 tee-node 输出的
// Ed25519 SS58 地址交给用户充值，本包让 loader 独立轮询该地址的链上原生余额
// （tee-node 账户模式不连主链，余额只能由 loader 侧查）。
//
// 查询目标是 System::Account[ed25519 公钥].data.free —— SS58 地址对应的 AccountId
// 原生余额，即「充值到该地址」的资金落点；不依赖 map_account 映射状态，注册前即可查
// （已对 Paseo Asset Hub 实测：新账户 GetStorageLatest ok=false 即余额 0，无错误）。
//
// 链上客户端用 github.com/wetee-dao/ink.go（go.mod replace 到本地检出；其 ChainClient
// 自带多 URL 同 genesis 校验与连接自愈池），storage key 由 gsrpc types.CreateStorageKey
// 按链上 metadata 构造。
package relay

import (
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	gsrpctypes "github.com/centrifuge/go-substrate-rpc-client/v4/types"
	chain "github.com/wetee-dao/ink.go"
)

// DefaultDecimals 原生代币精度：Paseo / Asset Hub 系为 12，本地自建链默认沿用。
const DefaultDecimals = 12

// initTimeout 连接 + metadata 拉取的超时兑底：ink.go InitClient 不接受 context，
// RPC 不可达时可能长时间阻塞，用它防止轮询接口被挂死。
// 公共 RPC（如 Paseo dwellir）冷连接 + 拉全量 metadata 可能超过 20s，给到 60s；
// 仅影响首次建连/故障切换，成功客户端永久缓存，后续查询不再受此超时约束。
const initTimeout = 60 * time.Second

// EnvConfig 某 CHAIN_ENV 的内置中继链接入配置。
type EnvConfig struct {
	Enabled  bool     // false = 无内置地址（需 .env RELAY_WS_URLS 覆盖）
	URLs     []string // 同一链的多个 provider（InitClient 会校验 genesis 一致）
	Label    string
	Decimals int
}

// ChainConfig 按 CHAIN_ENV 返回内置配置——镜像 tee-node config/{local,test,main}.go
// （单一事实源在 tee-node，那边变更时需同步）。⚠️ 公共 RPC 限速，生产化前建议
// 在 stack .env 设 RELAY_WS_URLS 换私有节点。
func ChainConfig(env string) EnvConfig {
	switch env {
	case "local":
		return EnvConfig{
			Enabled:  true,
			URLs:     []string{"wss://xiaobai.asyou.me:30001/ws"},
			Label:    "Local",
			Decimals: DefaultDecimals,
		}
	case "test":
		return EnvConfig{
			Enabled:  true,
			URLs:     []string{"wss://asset-hub-paseo-rpc.n.dwellir.com", "wss://sys.turboflakes.io/asset-hub-paseo"},
			Label:    "Paseo (Asset Hub)",
			Decimals: DefaultDecimals,
		}
	case "main":
		return EnvConfig{
			Enabled: true,
			URLs:    []string{"wss://polkadot-asset-hub-rpc.polkadot.io"},
			Label:   "Polkadot (Asset Hub)",
			// Asset Hub 原生币 = DOT，12 位精度（与 tee-node MainChainConfig 同链）
			Decimals: DefaultDecimals,
		}
	default:
		return EnvConfig{Label: env, Decimals: DefaultDecimals}
	}
}

// QueryOpts 余额查询参数。
type QueryOpts struct {
	Env        string   // CHAIN_ENV（选内置 RPC 与显示名）
	Addr       string   // 中继链账户 SS58（tee-node 账户模式输出的 ed25519 地址）
	URLs       []string // 非空 = 覆盖内置地址（.env RELAY_WS_URLS，逗号分隔）
	Label      string   // 非空 = 覆盖显示名（.env RELAY_NETWORK_LABEL）
	MinBalance *big.Int // 最低余额门槛（原始单位）；nil 或 ≤0 = 不拦截
}

// Result 余额查询结果。
type Result struct {
	Raw          string `json:"balance_raw"`             // 原始 U128（十进制字符串）
	Formatted    string `json:"balance_formatted"`       // 按精度换算的展示值
	Network      string `json:"network"`                 // 中继链显示名
	Decimals     int    `json:"decimals"`                // 展示值所用精度
	Sufficient   bool   `json:"sufficient"`              // 是否达到门槛（无门槛恒 true）
	MinFormatted string `json:"min_formatted,omitempty"` // 门槛展示值（空 = 未设门槛）
}

// 客户端缓存：轮询频繁（前端 ~15s 一次），InitClient 要拉全量 metadata，不宜每次重建。
// 只缓存成功连接；ChainClient.Api() 自带断线自愈。
var (
	clientMu sync.Mutex
	clients  = map[string]*chain.ChainClient{}
)

// Client 返回缓存的 ChainClient（供其他包如 internal/subnet 复用连接池/自愈）。
func Client(urls []string) (*chain.ChainClient, error) { return getClient(urls) }

func getClient(urls []string) (*chain.ChainClient, error) {
	key := strings.Join(urls, "|")
	clientMu.Lock()
	defer clientMu.Unlock()
	if c, ok := clients[key]; ok {
		return c, nil
	}

	type outcome struct {
		c   *chain.ChainClient
		err error
	}
	ch := make(chan outcome, 1)
	go func() {
		c, err := chain.InitClient(urls, false)
		ch <- outcome{c: c, err: err}
	}()
	select {
	case o := <-ch:
		if o.err != nil {
			return nil, fmt.Errorf("连接中继链失败（%s）: %w", strings.Join(urls, ", "), o.err)
		}
		clients[key] = o.c
		return o.c, nil
	case <-time.After(initTimeout):
		// 挂死的 InitClient goroutine 会自行结束并写入带缓冲 channel，不会泄漏阻塞
		return nil, fmt.Errorf("连接中继链超时（%v）: %s", initTimeout, strings.Join(urls, ", "))
	}
}

// QueryBalance 查询 SS58 地址的中继链原生余额（System::Account free）。
func QueryBalance(opts QueryOpts) (Result, error) {
	cfg := ChainConfig(opts.Env)
	urls, label, decimals := cfg.URLs, cfg.Label, cfg.Decimals
	if len(opts.URLs) > 0 {
		urls = opts.URLs
	}
	if opts.Label != "" {
		label = opts.Label
	}
	if len(urls) == 0 {
		return Result{}, fmt.Errorf("%q 环境未配置中继链 RPC：请在 stack .env 设置 RELAY_WS_URLS（逗号分隔多个 provider）", opts.Env)
	}
	addr := strings.TrimSpace(opts.Addr)
	if addr == "" {
		return Result{}, fmt.Errorf("缺少中继链账户地址（SS58）")
	}

	client, err := getClient(urls)
	if err != nil {
		return Result{}, err
	}

	_, pub, err := SS58Decode(addr)
	if err != nil {
		return Result{}, fmt.Errorf("SS58 地址解析失败: %w", err)
	}
	if len(pub) != 32 {
		return Result{}, fmt.Errorf("账户公钥长度异常: %d（期望 32）", len(pub))
	}

	storageKey, err := gsrpctypes.CreateStorageKey(client.Meta, "System", "Account", pub)
	if err != nil {
		return Result{}, fmt.Errorf("构造 storage key 失败: %w", err)
	}

	var info gsrpctypes.AccountInfo
	raw := new(big.Int)
	ok, err := client.Api().RPC.State.GetStorageLatest(storageKey, &info)
	if err != nil {
		return Result{}, fmt.Errorf("查询链上余额失败: %w", err)
	}
	// ok=false = 账户尚无 storage 条目（从未收款）→ 余额 0，不是错误
	if ok && info.Data.Free.Int != nil {
		raw.Set(info.Data.Free.Int)
	}

	res := Result{
		Raw:        raw.String(),
		Formatted:  formatUnits(raw, decimals),
		Network:    label,
		Decimals:   decimals,
		Sufficient: true,
	}
	if opts.MinBalance != nil && opts.MinBalance.Sign() > 0 {
		res.Sufficient = raw.Cmp(opts.MinBalance) >= 0
		res.MinFormatted = formatUnits(opts.MinBalance, decimals)
	}
	return res, nil
}

// ParseMinBalance 把「代币单位」门槛字符串（如 "0.1"）换算为原始单位；
// 空 / 非法 / ≤0 返回 nil（不拦截）。精度超出 decimals 时向上取整。
func ParseMinBalance(s string, decimals int) *big.Int {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	v, ok := new(big.Rat).SetString(s)
	if !ok || v.Sign() <= 0 {
		return nil
	}
	base := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil))
	v.Mul(v, base)
	// 正数向上取整：ceil(p/q) = (p + q - 1) / q（big.Rat 无 Ceil 方法；v > 0 已校验）
	num, den := v.Num(), v.Denom()
	ceil := new(big.Int).Add(num, new(big.Int).Sub(den, big.NewInt(1)))
	return new(big.Int).Div(ceil, den)
}

// FormatUnits 原始单位 → 带 decimals 精度的展示值（尾部零去掉）。导出供 internal/subnet 复用。
func FormatUnits(v *big.Int, decimals int) string { return formatUnits(v, decimals) }

// formatUnits 原始单位 → 带 decimals 精度的展示值（尾部零去掉）。
func formatUnits(v *big.Int, decimals int) string {
	if v == nil {
		v = big.NewInt(0)
	}
	neg := v.Sign() < 0
	abs := new(big.Int).Abs(v)
	base := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	intPart := new(big.Int).Div(abs, base)
	frac := new(big.Int).Mod(abs, base)

	fs := frac.String()
	if len(fs) < decimals {
		fs = strings.Repeat("0", decimals-len(fs)) + fs
	}
	fs = strings.TrimRight(fs, "0")

	s := intPart.String()
	if fs != "" {
		s += "." + fs
	}
	if neg {
		s = "-" + s
	}
	return s
}
