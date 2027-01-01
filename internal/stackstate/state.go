// Package stackstate 持久化「当前 stack 目录」：初始化向导 / install / serve 成功后记录
// 节点运行目录，gui/serve 下次启动直接复用。
//
// 状态文件位置（全部本地，不写 ~/.config）：
//   - 默认：当前工作目录下的 tee-node-loader-state.json；
//   - 指定：环境变量 TEE_NODE_LOADER_STATE=/path/to/state.json。
//
// 注意 CWD 语义：从哪个目录启动就先读/写那个目录的状态文件；无状态时以当前目录
// 初始化一份（启动即记录，含尚未生成 stack 文件的目录）。Load 对记录目录做 stack
// 特征校验（compose/.env 任一存在），失效自动回落新解析结果。写入失败仅告警
// 不阻断（调用方容忍）。
package stackstate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// State 持久化内容。Dir 为 stack 目录绝对路径（compose/.env/数据根所在）。
type State struct {
	Dir       string `json:"dir"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// StateFileName 默认状态文件名（落在当前工作目录）。
const StateFileName = "tee-node-loader-state.json"

// StateEnv 显式指定状态文件路径的环境变量名。
const StateEnv = "TEE_NODE_LOADER_STATE"

// Path 状态文件位置：环境变量 TEE_NODE_LOADER_STATE 优先，缺省为当前工作目录下的
// tee-node-loader-state.json（os.Getwd 失败时兜底 "."）。
func Path() (string, error) {
	if p := strings.TrimSpace(os.Getenv(StateEnv)); p != "" {
		return p, nil
	}
	dir, err := os.Getwd()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, StateFileName), nil
}

// Load 读取已记录的 stack 目录；文件缺失/损坏/目录已不存在时 ok=false。
// 「仍存在」判定：目录下有 docker-compose.yml 或 .env（stack 的最低特征）。
func Load() (State, bool) {
	p, err := Path()
	if err != nil {
		return State{}, false
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return State{}, false
	}
	var st State
	if json.Unmarshal(data, &st) != nil || st.Dir == "" {
		return State{}, false
	}
	if _, err := os.Stat(filepath.Join(st.Dir, "docker-compose.yml")); err != nil {
		if _, err2 := os.Stat(filepath.Join(st.Dir, ".env")); err2 != nil {
			return State{}, false
		}
	}
	return st, true
}

// Save 记录 stack 目录（绝对路径化由调用方保证；失败不阻断主流程，调用方自行忽略）。
func Save(dir string) error {
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	st := State{Dir: dir, UpdatedAt: time.Now().Format(time.RFC3339)}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}
