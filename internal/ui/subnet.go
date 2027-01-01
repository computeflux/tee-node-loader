// subnet.go — 「链上操作」：loader 用 owner 账户直接签名并提交 Subnet 合约业务操作
// （不再经 tee-node 执行）。
//
// 权限模型见 internal/subnet 包注释：secret_register/update/deposit/unmortgage/delete 都是
// owner 门禁（caller==owner）；validator_join/delete 仅 gov/侧链多签，不在此实现。
//
// owner 账户由 .env 的 OWNER_SEED 派生（首次自动生成并写回 .env）；需要 owner 账户有原生币
// 余额（支付手续费 + 质押）。节点身份（validator_id/p2p_id/bls）来自账户初始化标记。

package ui

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	gsrpctypes "github.com/centrifuge/go-substrate-rpc-client/v4/types"
	"github.com/computeflux/tee-node-loader/internal/nodeinit"
	"github.com/computeflux/tee-node-loader/internal/prereq"
	"github.com/computeflux/tee-node-loader/internal/relay"
	"github.com/computeflux/tee-node-loader/internal/subnet"
)

type subnetIdentity struct {
	Ed25519 string `json:"ed25519"`
	P2PKey  string `json:"p2p_key"`
	BLS     string `json:"bls"`
}

// subnetStatusResp 是 /api/subnet/status 的响应。
type subnetStatusResp struct {
	OK                bool              `json:"ok"`
	Error             string            `json:"error,omitempty"`
	Warning           string            `json:"warning,omitempty"`
	Owner             string            `json:"owner,omitempty"`
	OwnerBalance      string            `json:"owner_balance,omitempty"`
	Network           string            `json:"network,omitempty"`
	Decimals          int               `json:"decimals,omitempty"`
	Identity          *subnetIdentity   `json:"identity,omitempty"`
	Record            *subnet.Record    `json:"record,omitempty"`
	Nodes             []subnet.NodeInfo `json:"nodes,omitempty"`
	MortgageFormatted string            `json:"mortgage_formatted,omitempty"`
}

type subnetResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type subnetOpReq struct {
	Op     string `json:"op"`
	Name   string `json:"name"`
	IP     string `json:"ip"`
	Port   int    `json:"port"`
	ID     int    `json:"id"`
	Amount string `json:"amount"`
}

// GenOwnerSeed 生成 owner 账户种子（32 字节 hex，带 0x 前缀）。供初始化向导 / install 写入 .env。
func GenOwnerSeed() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return "0x" + hex.EncodeToString(b)
}

// ownerSeed 取 owner 种子：进程环境变量 > stack .env > 首次自动生成并写回 .env。
func ownerSeed(envPath string) (string, error) {
	if v := strings.TrimSpace(os.Getenv("OWNER_SEED")); v != "" {
		return v, nil
	}
	if v := strings.TrimSpace(readEnvValue(envPath, "OWNER_SEED", "")); v != "" {
		return v, nil
	}
	seed := GenOwnerSeed()
	if seed == "" {
		return "", errors.New("生成 owner 种子失败")
	}
	if err := setEnvKeys(envPath, [][2]string{{"OWNER_SEED", seed}}); err != nil {
		return "", fmt.Errorf("写入 OWNER_SEED 失败: %w", err)
	}
	return seed, nil
}

// relayOpts 构造中继链查询参数（与 relaybalance.go 同一规则）。
func relayOpts(stackEnv map[string]string, addr string) relay.QueryOpts {
	opts := relay.QueryOpts{Env: stackEnv["CHAIN_ENV"], Addr: addr}
	if u := strings.TrimSpace(stackEnv["RELAY_WS_URLS"]); u != "" {
		for _, p := range strings.Split(u, ",") {
			if p = strings.TrimSpace(p); p != "" {
				opts.URLs = append(opts.URLs, p)
			}
		}
	}
	opts.Label = strings.TrimSpace(stackEnv["RELAY_NETWORK_LABEL"])
	return opts
}

// openSubnetApi 从 stack .env 读取配置并打开 owner 签名的 Subnet 会话。
func openSubnetApi(envPath string, stackEnv map[string]string) (*subnet.Api, error) {
	seed, err := ownerSeed(envPath)
	if err != nil {
		return nil, err
	}
	opts := subnet.Options{
		Env:           stackEnv["CHAIN_ENV"],
		SubnetAddress: strings.TrimSpace(stackEnv["SUBNET_ADDRESS"]),
		Seed:          seed,
	}
	if u := strings.TrimSpace(stackEnv["RELAY_WS_URLS"]); u != "" {
		for _, p := range strings.Split(u, ",") {
			if p = strings.TrimSpace(p); p != "" {
				opts.URLs = append(opts.URLs, p)
			}
		}
	}
	return subnet.Open(opts)
}

// subnetStatusCache 缓存 /api/subnet/status 结果（TTL 8s；过期先回旧值、后台单飞刷新）。
// 状态需多次链上 dry-run（validators / secrets / secret_mortgage）+ owner 余额查询。
var subnetStatusCache = newTTLCache[subnetStatusResp](8 * time.Second)

// handleSubnetStatus GET /api/subnet/status —— owner 信息 + 节点列表 + 本节点记录（按 validator_id 匹配）。
func handleSubnetStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Query().Get("fresh") == "1" {
		writeJSON(w, subnetStatusCache.GetFresh(buildSubnetStatus)) // 显式刷新：同步重新查链
		return
	}
	writeJSON(w, subnetStatusCache.Get(buildSubnetStatus))
}

func buildSubnetStatus() subnetStatusResp {
	envPath := filepath.Join(composeDir, ".env")
	stackEnv := prereq.ReadEnv(composeDir)

	api, err := openSubnetApi(envPath, stackEnv)
	if err != nil {
		return subnetStatusResp{Error: err.Error()}
	}

	resp := subnetStatusResp{
		Owner:    api.OwnerAddress(),
		Network:  api.Label,
		Decimals: relay.DefaultDecimals,
	}

	if b, err := relay.QueryBalance(relayOpts(stackEnv, resp.Owner)); err == nil {
		resp.OwnerBalance = b.Formatted
	}

	// 节点身份：validator_id（Ed25519）用于在节点列表中定位本节点
	var vid *gsrpctypes.AccountID
	if m, ok := nodeinit.ReadMarker(dataDir); ok {
		resp.Identity = &subnetIdentity{Ed25519: m.Ed25519, P2PKey: m.P2PKey, BLS: m.BLS}
		if id, ierr := subnet.AccountIDFromSS58(m.Ed25519); ierr == nil {
			vid = &id
		}
	} else {
		resp.Warning = "节点身份未初始化：请先完成初始化向导的「节点账户」阶段（生成 validator_id/p2p_id/bls）"
	}

	snap, err := api.Snapshot(vid)
	if err != nil {
		return subnetStatusResp{Error: err.Error()}
	}
	resp.Nodes = snap.Nodes
	resp.Record = snap.Own
	if snap.Own != nil {
		if raw, ok := new(big.Int).SetString(snap.Own.Mortgage, 10); ok {
			resp.MortgageFormatted = relay.FormatUnits(raw, relay.DefaultDecimals)
		}
	}
	resp.OK = true
	return resp
}

// handleSubnetOp POST /api/subnet/op —— 按 op 派发到 fixed 合约方法（owner 签名）。
func handleSubnetOp(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req subnetOpReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, subnetResult{Error: "请求体无效: " + err.Error()})
		return
	}

	envPath := filepath.Join(composeDir, ".env")
	stackEnv := prereq.ReadEnv(composeDir)
	api, err := openSubnetApi(envPath, stackEnv)
	if err != nil {
		writeJSON(w, subnetResult{Error: err.Error()})
		return
	}

	if opErr := dispatchSubnetOp(api, req); opErr != nil {
		writeJSON(w, subnetResult{Error: opErr.Error()})
		return
	}
	// 合约状态已变，作废状态缓存（下次请求同步重新加载）
	subnetStatusCache.Invalidate()
	writeJSON(w, subnetResult{OK: true})
}

// dispatchSubnetOp 执行单个白名单操作。
func dispatchSubnetOp(api *subnet.Api, req subnetOpReq) error {
	switch req.Op {
	case "register":
		m, ok := nodeinit.ReadMarker(dataDir)
		if !ok {
			return errors.New("节点身份未初始化：请先完成「节点账户」阶段生成节点身份")
		}
		validatorID, err := subnet.AccountIDFromSS58(m.Ed25519)
		if err != nil {
			return fmt.Errorf("validator_id 解析失败: %w", err)
		}
		p2pID, err := subnet.AccountIDFromSS58(m.P2PKey)
		if err != nil {
			return fmt.Errorf("p2p_id 解析失败: %w", err)
		}
		bls, err := hex.DecodeString(strings.TrimPrefix(strings.TrimPrefix(m.BLS, "0x"), "0X"))
		if err != nil {
			return fmt.Errorf("BLS 公钥解析失败: %w", err)
		}
		if req.Port < 1 || req.Port > 65535 {
			return errors.New("port out of range (1-65535)")
		}
		return api.Register([]byte(req.Name), validatorID, p2pID, req.IP, uint32(req.Port), bls)

	case "update":
		if req.ID < 0 {
			return errors.New("id must be >= 0")
		}
		if req.Port < 1 || req.Port > 65535 {
			return errors.New("port out of range (1-65535)")
		}
		return api.Update(uint64(req.ID), []byte(req.Name), req.IP, uint32(req.Port))

	case "deposit":
		if req.ID < 0 {
			return errors.New("id must be >= 0")
		}
		amt, err := parseTokenAmount(req.Amount)
		if err != nil {
			return err
		}
		return api.Deposit(uint64(req.ID), amt)

	case "unmortgage":
		if req.ID < 0 {
			return errors.New("id must be >= 0")
		}
		amt, err := parseTokenAmount(req.Amount)
		if err != nil {
			return err
		}
		return api.Unmortgage(uint64(req.ID), amt)

	case "delete":
		if req.ID < 0 {
			return errors.New("id must be >= 0")
		}
		return api.Delete(uint64(req.ID))

	default:
		return fmt.Errorf("未知操作 %q", req.Op)
	}
}

// parseTokenAmount 把用户输入的代币单位字符串（如 "1.5"）换算为原始单位（planck）。
func parseTokenAmount(s string) (*big.Int, error) {
	v := relay.ParseMinBalance(s, relay.DefaultDecimals)
	if v == nil || v.Sign() <= 0 {
		return nil, errors.New("amount must be a positive number")
	}
	return v, nil
}
