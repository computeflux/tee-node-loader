// Package subnet — 中继链 Subnet 合约的 owner 业务操作，由 loader 直接用 owner 账户签名提交
// （不再经 tee-node 执行）。
//
// 权限模型（见 revive-contract/revives/Subnet/src/contract.rs）：
//   - secret_register：任何人可调；caller 成为 owner（每地址限注册一个；validator_id/p2p_id/bls 是入参数据）
//   - secret_update / secret_deposit / secret_unmortgage / secret_delete：仅 owner
//   - validator_join / validator_delete：仅 gov / 侧链多签（ensure_from_gov）——不在此实现
//   - secret_deposit 是 payable：交易须携带原生 value（>= deposit 参数），入账的是实际 value
//   - secret_unmortgage 会把质押原生币退还给 owner（合约 transfer），要求节点不在运行/待处理
//
// loader 用 .env 的 OWNER_SEED（Ed25519）派生 owner 账户签名；节点身份（validator_id/p2p_id/bls）
// 由账户初始化流程产出，作为 secret_register 的数据入参。

package subnet

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net"
	"strings"

	"github.com/centrifuge/go-substrate-rpc-client/v4/scale"
	gsrpctypes "github.com/centrifuge/go-substrate-rpc-client/v4/types"
	"github.com/computeflux/tee-node-loader/internal/relay"
	chain "github.com/wetee-dao/ink.go"
	"github.com/wetee-dao/ink.go/pallet/revive"
	"github.com/wetee-dao/ink.go/util"
)

// ── 合约数据类型（与 revive-contract primitives/datas 的 SCALE 布局一致）───────────

// Ip 对应合约的 Ip { ipv4: Option<u32>, ipv6: Option<u128>, domain: Option<Bytes> }。
type Ip struct {
	Ipv4   util.Option[uint32]
	Ipv6   util.Option[gsrpctypes.U128]
	Domain util.Option[[]byte]
}

// SecretNode 对应合约 SecretNode（字段顺序须与 Rust 结构一致）。
type SecretNode struct {
	Name          []byte
	Owner         gsrpctypes.H160
	ValidatorId   gsrpctypes.AccountID
	P2pId         gsrpctypes.AccountID
	StartBlock    uint32
	TerminalBlock util.Option[uint32]
	Ip            Ip
	Port          uint32
	Status        byte
	Bls           []byte
}

// secretTuple 对应 secrets(limit) 返回的 Vec<(u64, SecretNode)> 元素。
type secretTuple struct {
	F0 uint64
	F1 SecretNode
}

// validatorTuple 对应 validators() 返回的 Vec<(u64, SecretNode, u32)> 元素。
type validatorTuple struct {
	F0 uint64
	F1 SecretNode
	F2 uint32 // power（权重；0 视为非验证者）
}

// Error 是合约错误枚举的判别值（所有变体均为单元，无负载 → 单字节判别）。
type Error uint8

func (e *Error) Decode(decoder scale.Decoder) error {
	v, err := decoder.ReadOneByte()
	if err != nil {
		return err
	}
	*e = Error(v)
	return nil
}

var errorNames = []string{
	"NotEnoughBalance", "MustCallByMainContract", "WorkerNotExist", "WorkerNotOwnedByCaller",
	"WorkerStatusNotReady", "WorkerMortgageNotExist", "TransferFailed", "WorkerIsUseByUser",
	"NodeNotExist", "SecretNodeAlreadyExists", "SetCodeFailed", "EpochNotExpired",
	"InvalidTeeChainSignature", "NodeIsRunning", "InvalidTeeChainCaller", "RegionNotExist",
	"AssetNotExist", "DepositNotEnough", "MortgageNotEnough", "SlashAmountTooLarge",
	"CloudContractNotSet", "ResourceNotEnough", "InvalidBlsKey",
}

func (e Error) Error() string {
	if int(e) < len(errorNames) {
		return errorNames[e]
	}
	return fmt.Sprintf("Unknown(%d)", uint8(e))
}

// ── 环境配置（镜像 tee-node config，单一事实源在 tee-node，变更需同步）────────────

type EnvConfig struct {
	URLs          []string
	SubnetAddress string
	Label         string
	Decimals      int
}

func ChainConfig(env string) EnvConfig {
	rc := relay.ChainConfig(env)
	cfg := EnvConfig{URLs: rc.URLs, Label: rc.Label, Decimals: rc.Decimals}
	switch env {
	case "test":
		cfg.SubnetAddress = "0x36b1c4d17d476f2bc0e8c07835d9a74c9263b34d"
	case "main":
		// tee-node config/main.go MainChainConfig.SubnetAddress（Asset Hub 主网 Subnet 合约）
		cfg.SubnetAddress = "0x6384fd8c9874d6dc9d04e0e9716ae2cfabe6d122"
	}
	return cfg
}

// ── owner 账户 / 合约实例 ──────────────────────────────────────────────────────

// contractInk 实现 ink.Ink 接口（Client + 合约地址），供 DryRunInk/CallOfTransaction 使用。
type contractInk struct {
	c    *chain.ChainClient
	addr gsrpctypes.H160
}

func (x *contractInk) Client() *chain.ChainClient       { return x.c }
func (x *contractInk) ContractAddress() gsrpctypes.H160 { return x.addr }

// Options 打开 Subnet 合约会话的参数。
type Options struct {
	Env           string   // CHAIN_ENV（选内置 RPC/合约地址/显示名）
	URLs          []string // 覆盖内置 RPC（.env RELAY_WS_URLS）
	SubnetAddress string   // 覆盖内置 Subnet 合约地址（.env SUBNET_ADDRESS）
	Seed          string   // owner 账户种子（.env OWNER_SEED；hex 或助记词，subkey 解析）
}

// Api 是 owner 签名的 Subnet 合约会话。
type Api struct {
	client    *chain.ChainClient
	contract  *contractInk
	signer    *chain.Signer
	ownerH160 gsrpctypes.H160
	Label     string
}

// OwnerAddress 返回 owner 账户 SS58（充值/展示用）。
func (a *Api) OwnerAddress() string { return a.signer.Address }

// OwnerH160 返回 owner 的 H160（合约内的 owner 值）。
func (a *Api) OwnerH160() gsrpctypes.H160 { return a.ownerH160 }

// Open 连接中继链并构造 owner 签名的 Subnet 会话（不发起交易）。
func Open(o Options) (*Api, error) {
	cfg := ChainConfig(o.Env)
	urls := cfg.URLs
	if len(o.URLs) > 0 {
		urls = o.URLs
	}
	addrStr := cfg.SubnetAddress
	if o.SubnetAddress != "" {
		addrStr = o.SubnetAddress
	}
	if len(urls) == 0 {
		return nil, fmt.Errorf("环境 %q 未配置中继链 RPC：请在 stack .env 设置 RELAY_WS_URLS", o.Env)
	}
	if addrStr == "" {
		return nil, fmt.Errorf("环境 %q 未配置 Subnet 合约地址：请在 stack .env 设置 SUBNET_ADDRESS", o.Env)
	}
	if o.Seed == "" {
		return nil, errors.New("缺少 owner 账户种子（.env OWNER_SEED）")
	}

	client, err := relay.Client(urls)
	if err != nil {
		return nil, err
	}
	addr, err := util.HexToH160(addrStr)
	if err != nil {
		return nil, fmt.Errorf("Subnet 合约地址解析失败: %w", err)
	}
	s, err := signerFromSeed(o.Seed)
	if err != nil {
		return nil, fmt.Errorf("owner 账户种子解析失败: %w", err)
	}
	return &Api{
		client:    client,
		contract:  &contractInk{c: client, addr: addr},
		signer:    &s,
		ownerH160: s.H160Address(),
		Label:     cfg.Label,
	}, nil
}

// EnsureMapped 确保 owner 账户已在 pallet-revive 建立 H160 映射（map_account），否则合约调用的
// caller 无法与 owner 对上。已映射则无操作。
func (a *Api) EnsureMapped() error {
	_, isSome, err := revive.GetOriginalAccountLatest(a.client.Api().RPC.State, a.ownerH160)
	if err != nil {
		return fmt.Errorf("查询 map_account 状态失败: %w", err)
	}
	if isSome {
		return nil
	}
	runtimeCall := revive.MakeMapAccountCall()
	call, err := runtimeCall.AsCall()
	if err != nil {
		return fmt.Errorf("构造 map_account 调用失败: %w", err)
	}
	if err := a.client.SignAndSubmit(a.signer, call, false, 0); err != nil {
		return fmt.Errorf("map_account 提交失败: %w", err)
	}
	return nil
}

// signerFromSeed 由种子构造 Ed25519 签名者：优先按 32 字节 hex 种子（自动生成的 OWNER_SEED
// 格式），否则回落 subkey 解析（助记词 / SURI）。
func signerFromSeed(seed string) (chain.Signer, error) {
	h := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(seed), "0x"), "0X")
	if len(h) == 64 {
		if b, err := hex.DecodeString(h); err == nil && len(b) == ed25519.SeedSize {
			return chain.Ed25519PairFromPk(ed25519.NewKeyFromSeed(b), 42)
		}
	}
	return chain.Ed25519PairFromSecret(seed, 42)
}

// ── 内部：合约调用 / 查询 ────────────────────────────────────────────────────

// call 估算 gas 并提交一个写调用（返回 Result<(), Error>）；amount 为随交易携带的原生 value。
func (a *Api) call(input util.InkContractInput, amount gsrpctypes.U128) error {
	origin := gsrpctypes.AccountID(a.signer.AccountID())
	params := chain.DefaultParamWithOrigin(origin)
	params.PayAmount = amount

	res, gas, err := chain.DryRunInk[util.Result[util.NullTuple, Error]](
		a.contract, params.Origin, params.PayAmount, params.GasLimit, params.StorageDepositLimit, input)
	if err != nil && !errors.Is(err, chain.ErrContractReverted) {
		return fmt.Errorf("dry run 失败: %w", err)
	}
	if res != nil && res.IsErr {
		return fmt.Errorf("合约返回错误: %s", res.E.Error())
	}
	if gas == nil {
		return errors.New("dry run 未返回 gas 估算")
	}

	call, err := chain.CallOfTransaction(a.contract, params.PayAmount, gas.GasRequired, gas.StorageDeposit, input)
	if err != nil {
		return fmt.Errorf("构造交易失败: %w", err)
	}
	// SignAndSubmit 在 revert/超时时也可能不报错，调用方应以链上查询回查实际结果。
	return a.client.SignAndSubmit(a.signer, *call, false, 0)
}

func (a *Api) origin() gsrpctypes.AccountID {
	return gsrpctypes.AccountID(a.signer.AccountID())
}

// ── 业务操作（owner 门禁）─────────────────────────────────────────────────────

// Register 注册节点身份（secret_register）。caller 成为 owner；validator_id/p2p_id/bls 为入参数据。
func (a *Api) Register(name []byte, validatorID, p2pID gsrpctypes.AccountID, ipStr string, port uint32, bls []byte) error {
	if len(name) == 0 || len(name) > 64 {
		return errors.New("name must be 1..64 bytes")
	}
	if port == 0 || port > 65535 {
		return errors.New("port out of range (1-65535)")
	}
	if len(bls) == 0 {
		return errors.New("bls pubkey required")
	}
	if err := a.EnsureMapped(); err != nil {
		return err
	}
	input := util.InkContractInput{
		Selector: "0xa95b15c7",
		Args:     []any{name, validatorID, p2pID, ParseIP(ipStr), port, bls},
	}
	return a.call(input, gsrpctypes.NewU128(*big.NewInt(0)))
}

// Update 更新节点信息（secret_update，仅 owner；活跃验证者不能改 IP）。
func (a *Api) Update(id uint64, name []byte, ipStr string, port uint32) error {
	if len(name) == 0 || len(name) > 64 {
		return errors.New("name must be 1..64 bytes")
	}
	if port == 0 || port > 65535 {
		return errors.New("port out of range (1-65535)")
	}
	input := util.InkContractInput{
		Selector: "0xbd5004c5",
		Args:     []any{id, name, ParseIP(ipStr), port},
	}
	return a.call(input, gsrpctypes.NewU128(*big.NewInt(0)))
}

// Deposit 质押（secret_deposit，仅 owner，payable）。交易携带原生 value = amount。
func (a *Api) Deposit(id uint64, amount *big.Int) error {
	if amount == nil || amount.Sign() <= 0 {
		return errors.New("amount must be > 0")
	}
	input := util.InkContractInput{
		Selector: "0x4eb0e585",
		Args:     []any{id, gsrpctypes.NewU256(*amount)},
	}
	return a.call(input, gsrpctypes.NewU128(*amount))
}

// Unmortgage 解冻质押（secret_unmortgage，仅 owner；合约会把 amount 原生币退还给 owner）。
func (a *Api) Unmortgage(id uint64, amount *big.Int) error {
	if amount == nil || amount.Sign() <= 0 {
		return errors.New("amount must be > 0")
	}
	input := util.InkContractInput{
		Selector: "0x224dd3d0",
		Args:     []any{id, gsrpctypes.NewU256(*amount)},
	}
	return a.call(input, gsrpctypes.NewU128(*big.NewInt(0)))
}

// Delete 注销节点（secret_delete，仅 owner；需非运行/待处理且质押为 0）。
func (a *Api) Delete(id uint64) error {
	input := util.InkContractInput{
		Selector: "0xaba6a2cd",
		Args:     []any{id},
	}
	return a.call(input, gsrpctypes.NewU128(*big.NewInt(0)))
}

// ── 链上查询 ─────────────────────────────────────────────────────────────────

// Record 是 owner 名下节点的链上快照。
// Record 是本节点在中继链上的链上快照（按 validator_id 匹配）。
type Record struct {
	Registered  bool   `json:"registered"`
	ID          uint64 `json:"id"`
	Name        string `json:"name"`
	Status      uint8  `json:"status"`
	Mortgage    string `json:"mortgage"`
	IsValidator bool   `json:"is_validator"` // 是否在运行中的验证者集合
	Owned       bool   `json:"owned"`        // owner 是否为本 loader 的 owner 账户（否则无法操作）
}

// NodeInfo 是 secrets 列表里的一条记录（供 UI 展示全部节点）。
type NodeInfo struct {
	ID          uint64 `json:"id"`
	Name        string `json:"name"`
	Owner       string `json:"owner"`        // H160（0x 前缀）
	ValidatorID string `json:"validator_id"` // SS58（与节点 Ed25519 身份对应）
	P2PID       string `json:"p2p_id"`       // SS58
	IP          string `json:"ip"`
	Port        uint32 `json:"port"`
	Status      uint8  `json:"status"`
	Terminal    bool   `json:"terminal"`
	IsValidator bool   `json:"is_validator"`
}

// Snapshot 一次拉取的链上快照：全部节点 + 本节点（按 validator_id 匹配）的记录。
type Snapshot struct {
	Nodes []NodeInfo `json:"nodes"`
	Own   *Record    `json:"own"`
}

// formatIP 把合约 Ip 格式化为字符串。
func formatIP(ip Ip) string {
	if ip.Ipv4.IsSome() {
		v := ip.Ipv4.V
		return fmt.Sprintf("%d.%d.%d.%d", byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
	}
	if ip.Domain.IsSome() {
		return string(ip.Domain.V)
	}
	if ip.Ipv6.IsSome() && ip.Ipv6.V.Int != nil {
		return "ipv6:" + ip.Ipv6.V.Int.String()
	}
	return ""
}

// Validators 查询运行中的验证者集合（id → power）。
func (a *Api) Validators() (map[uint64]uint32, error) {
	params := chain.DefaultParamWithOrigin(a.origin())
	list, _, err := chain.DryRunInk[[]validatorTuple](
		a.contract, params.Origin, params.PayAmount, params.GasLimit, params.StorageDepositLimit,
		util.InkContractInput{Selector: "0x4ee81d24", Args: []any{}},
	)
	if err != nil {
		return nil, fmt.Errorf("查询 validators 失败: %w", err)
	}
	out := map[uint64]uint32{}
	if list != nil {
		for _, t := range *list {
			out[t.F0] = t.F2
		}
	}
	return out, nil
}

// Snapshot 拉取全部节点列表，并按 validator_id（节点 Ed25519）匹配本节点记录。
// validatorID 为 nil（节点身份未初始化）时只返回列表，Own 为 nil。
func (a *Api) Snapshot(validatorID *gsrpctypes.AccountID) (*Snapshot, error) {
	valPower, err := a.Validators()
	if err != nil {
		return nil, err
	}

	params := chain.DefaultParamWithOrigin(a.origin())
	const limit uint32 = 100
	secrets, _, err := chain.DryRunInk[[]secretTuple](
		a.contract, params.Origin, params.PayAmount, params.GasLimit, params.StorageDepositLimit,
		util.InkContractInput{Selector: "0xd66480a2", Args: []any{limit}},
	)
	if err != nil {
		return nil, fmt.Errorf("查询 secrets 失败: %w", err)
	}

	snap := &Snapshot{Nodes: []NodeInfo{}}
	if secrets == nil {
		return snap, nil
	}
	for _, t := range *secrets {
		n := t.F1
		power, isVal := valPower[t.F0]
		if power == 0 {
			isVal = false
		}
		snap.Nodes = append(snap.Nodes, NodeInfo{
			ID:          t.F0,
			Name:        string(n.Name),
			Owner:       n.Owner.Hex(),
			ValidatorID: relay.SS58Encode(n.ValidatorId[:], 42),
			P2PID:       relay.SS58Encode(n.P2pId[:], 42),
			IP:          formatIP(n.Ip),
			Port:        n.Port,
			Status:      n.Status,
			Terminal:    n.TerminalBlock.IsSome(),
			IsValidator: isVal,
		})
		if validatorID != nil && n.ValidatorId == *validatorID {
			rec := &Record{
				Registered:  true,
				ID:          t.F0,
				Name:        string(n.Name),
				Status:      n.Status,
				Mortgage:    "0",
				IsValidator: isVal,
				Owned:       n.Owner == a.ownerH160,
			}
			if m, err := a.Mortgage(t.F0); err == nil {
				rec.Mortgage = m
			}
			snap.Own = rec
		}
	}
	return snap, nil
}

// Mortgage 查询某节点的质押余额（secret_mortgage）。
func (a *Api) Mortgage(id uint64) (string, error) {
	params := chain.DefaultParamWithOrigin(a.origin())
	u, _, err := chain.DryRunInk[gsrpctypes.U256](
		a.contract, params.Origin, params.PayAmount, params.GasLimit, params.StorageDepositLimit,
		util.InkContractInput{Selector: "0x522eadc2", Args: []any{id}},
	)
	if err != nil {
		return "0", fmt.Errorf("查询 secret_mortgage 失败: %w", err)
	}
	if u == nil || u.Int == nil {
		return "0", nil
	}
	return u.Int.String(), nil
}

// ParseIP 把字符串解析为合约 Ip：IPv4 → 大端 uint32，否则按域名（Domain 变体）。
func ParseIP(s string) Ip {
	if ip := net.ParseIP(s); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			return Ip{
				Ipv4:   util.NewSome(uint32(v4[0])<<24 | uint32(v4[1])<<16 | uint32(v4[2])<<8 | uint32(v4[3])),
				Ipv6:   util.NewNone[gsrpctypes.U128](),
				Domain: util.NewNone[[]byte](),
			}
		}
	}
	return Ip{
		Ipv4:   util.NewNone[uint32](),
		Ipv6:   util.NewNone[gsrpctypes.U128](),
		Domain: util.NewSome([]byte(s)),
	}
}

// AccountIDFromSS58 把 SS58 地址解析为 32 字节 AccountID（节点 validator_id/p2p_id 用）。
func AccountIDFromSS58(ss58 string) (gsrpctypes.AccountID, error) {
	_, pub, err := relay.SS58Decode(ss58)
	if err != nil {
		return gsrpctypes.AccountID{}, fmt.Errorf("SS58 解析失败: %w", err)
	}
	if len(pub) != 32 {
		return gsrpctypes.AccountID{}, fmt.Errorf("公钥长度异常: %d（期望 32）", len(pub))
	}
	var id gsrpctypes.AccountID
	copy(id[:], pub)
	return id, nil
}
