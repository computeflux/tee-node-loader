// relaybalance.go — GET /api/relay-balance?addr=<SS58>：中继链余额检测。
//
// 向导「节点账户」阶段前端持页面轮询本端点（~15s），把 tee-node 账户模式输出的
// Ed25519 SS58 地址的链上原生余额实时展示给用户：充值到账自动刷新，可选门槛
// （.env RELAY_MIN_BALANCE）未达到时禁用「下一步」。查询逻辑在 internal/relay。

package ui

import (
	"net/http"
	"strings"

	"github.com/computeflux/tee-node-loader/internal/prereq"
	"github.com/computeflux/tee-node-loader/internal/relay"
)

func handleRelayBalance(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	addr := strings.TrimSpace(r.URL.Query().Get("addr"))
	if addr == "" {
		writeJSON(w, map[string]any{"ok": false, "error": "缺少 addr 参数（中继链账户 SS58）"})
		return
	}

	stackEnv := prereq.ReadEnv(composeDir)
	opts := relay.QueryOpts{Env: stackEnv["CHAIN_ENV"], Addr: addr}
	// .env 覆盖：RELAY_WS_URLS 逗号分隔多 provider（各环境均有内置 RPC，公共限速时换私有节点）
	if u := strings.TrimSpace(stackEnv["RELAY_WS_URLS"]); u != "" {
		for _, p := range strings.Split(u, ",") {
			if p = strings.TrimSpace(p); p != "" {
				opts.URLs = append(opts.URLs, p)
			}
		}
	}
	opts.Label = strings.TrimSpace(stackEnv["RELAY_NETWORK_LABEL"])
	opts.MinBalance = relay.ParseMinBalance(stackEnv["RELAY_MIN_BALANCE"], relay.DefaultDecimals)

	res, err := relay.QueryBalance(opts)
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	out := map[string]any{
		"ok":                true,
		"balance_raw":       res.Raw,
		"balance_formatted": res.Formatted,
		"network":           res.Network,
		"decimals":          res.Decimals,
		"sufficient":        res.Sufficient,
	}
	if res.MinFormatted != "" {
		out["min_formatted"] = res.MinFormatted
	}
	writeJSON(w, out)
}
