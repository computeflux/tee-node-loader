// restart.go — POST /api/restart|stop|start?name=<容器名>：重启/停止/启动本栈的
// 单个容器（仪表盘「资源使用」卡每行的按钮入口）。
//
// 直连 Docker Engine API（unix socket，与 overview/logs 同一客户端），不依赖 compose
// 二进制或 compose 文件现状。name 必须精确匹配本栈容器（listStackContainers 结果）——
// 防止经面板重启/停止/启动任意容器。restart/stop 要求 running（停止中的报错而非拉起，
// 例如 account-init 后等待充值而主动停掉的 tee-node）；start 要求非 running（已运行
// 则提示无需启动）。restart/stop 带 t=35（略大于 compose 的 stop_grace_period(30s)，
// 给 tee-node 优雅落盘留足时间）；start 无优雅期语义。
//
// 停止语义注意：栈容器为 restart: unless-stopped，手动 stop 后会保持退出状态
//（daemon/compose 重启都不会拉起），面板「启动」按钮或 loader up / docker compose up -d 恢复。

package ui

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// containerOpResult 单容器操作结果
type containerOpResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Name  string `json:"name,omitempty"` // 已成功操作的容器名
}

var handleRestart = makeContainerHandler("restart", "重启", true)
var handleStop = makeContainerHandler("stop", "停止", true)
var handleStart = makeContainerHandler("start", "启动", false)

// makeContainerHandler 生成单容器操作 handler：action 为 Docker API 路径段
// （restart|stop|start），verb 用于中文错误信息，requireRunning 控制状态门槛
// （true=必须 running；false=必须非 running，即「启动」语义）。
func makeContainerHandler(action, verb string, requireRunning bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimSpace(r.URL.Query().Get("name"))
		if name == "" {
			writeJSON(w, containerOpResult{Error: "缺少 name 参数（容器名）"})
			return
		}
		c := dockerClient(90 * time.Second) // 单容器操作最坏 ≈ 35s 优雅期 + 启动/停止
		target, errMsg := resolveStackContainer(c, name, requireRunning, verb)
		if target == nil {
			writeJSON(w, containerOpResult{Error: errMsg})
			return
		}
		u := fmt.Sprintf("http://localhost/v1.41/containers/%s/%s", target.ID, action)
		if action != "start" {
			u += "?t=35"
		}
		resp, perr := c.Post(u, "", nil)
		if perr == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if resp.StatusCode/100 != 2 {
				perr = fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
			}
		}
		if perr != nil {
			writeJSON(w, containerOpResult{Error: fmt.Sprintf("%s %s 失败: %v", verb, name, perr)})
			return
		}
		// 容器状态已变，作废 overview 缓存（下次请求同步重新聚合）
		overviewCache.Invalidate()
		writeJSON(w, containerOpResult{OK: true, Name: name})
	}
}

// resolveStackContainer 按精确名字查找本栈容器；requireRunning=true（重启/停止）
// 额外要求 running，false（启动）则要求非 running。失败返回错误信息（直接进响应 JSON）。
func resolveStackContainer(c *http.Client, name string, requireRunning bool, verb string) (*dockerContainer, string) {
	containers, err := listStackContainers(c)
	if err != nil {
		return nil, fmt.Sprintf("docker 查询栈容器失败: %v", err)
	}
	for i := range containers {
		if len(containers[i].Names) > 0 && strings.TrimPrefix(containers[i].Names[0], "/") == name {
			ct := &containers[i]
			switch {
			case requireRunning && ct.State != "running":
				return nil, fmt.Sprintf("容器 %s 未在运行（%s），不能%s", name, ct.Status, verb)
			case !requireRunning && ct.State == "running":
				return nil, fmt.Sprintf("容器 %s 已在运行，无需%s", name, verb)
			}
			return ct, ""
		}
	}
	return nil, fmt.Sprintf("容器 %s 不存在或不属于本栈", name)
}
