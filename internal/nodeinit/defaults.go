// defaults.go — 节点运行目录的默认文件补齐（config.toml / data/priv_validator_state.json）。
//
// 背景：tee-node 容器的共识配置完全在代码内构建（tee-chain/mod.go：Genesis/PrivValidator*
// 路径 + SIDE_CHAIN_PORT/GQL_PORT 环境变量），**不读取 config/config.toml**；P2P/validator
// 私钥也来自 TEE 密封 DB（无文件读取）。但两类文件仍必须由 loader 保证存在：
//
//  1. data/ 目录 + data/priv_validator_state.json —— 节点签名时把验证者签名状态写入
//     该文件（实测容器 root 持续更新它）；WriteFileAtomic 不建父目录，虽然 cometbft 的
//     NewWAL 启动时会 EnsureDir(data/)（wal=data/cs.wal）先行兜底，但 loader 独立初始化
//     （内嵌 genesis / GENESIS_URL / import，无 cometbft init 步骤）时补齐它可免依赖
//     这一内部时序，并与 v2 数据目录布局保持一致。
//  2. config/config.toml —— tee-node 运行不读，但 v2 数据目录惯例含此文件，宿主侧用
//     cometbft CLI（status/net_info 等 --home 指向数据目录）调试时必须有；缺失会报错。
//
// 模板来源：patched cometbft 0.39.4 `cometbft init` 的原生产物（moniker 改为 tee-node）；
// 仅在文件缺失时写入——import/ 目录或运营方显式提供的同名文件优先，重跑幂等。
package nodeinit

import (
	"embed"
	"os"
	"path/filepath"
)

//go:embed templates/config.toml templates/priv_validator_state.json
var defaultFiles embed.FS

// EnsureRuntimeDefaults 补齐节点运行目录（token_chain_data/）的默认文件：
// data/ 目录、data/priv_validator_state.json、config/config.toml。
// 已存在的文件不覆盖；返回本次新建的文件名列表。
func EnsureRuntimeDefaults(chainDir string) ([]string, error) {
	cfgDir := filepath.Join(chainDir, "config")
	dataDir := filepath.Join(chainDir, "data")

	type target struct {
		tmpl string // templates/ 下路径
		path string // 落盘路径
	}
	targets := []target{
		{"templates/config.toml", filepath.Join(cfgDir, "config.toml")},
		{"templates/priv_validator_state.json", filepath.Join(dataDir, "priv_validator_state.json")},
	}

	var created []string
	for _, tg := range targets {
		if _, err := os.Stat(tg.path); err == nil {
			continue // 已存在（import/优先或节点已生成）——不覆盖
		}
		data, rerr := defaultFiles.ReadFile(tg.tmpl)
		if rerr != nil {
			return created, rerr
		}
		if merr := os.MkdirAll(filepath.Dir(tg.path), 0o755); merr != nil {
			return created, merr
		}
		if werr := os.WriteFile(tg.path, data, 0o644); werr != nil {
			return created, werr
		}
		created = append(created, tg.path)
	}
	return created, nil
}
