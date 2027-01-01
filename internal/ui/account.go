// account.go — POST /api/account-init：初始化向导第二阶段「初始化节点账户」。
//
// 引导运行 tee-node 容器提取 TEE 密封的节点身份（Ed25519 中继链账户等），
// 主链连接未成功（典型：账户无余额，map_account 提交失败）时停止容器等待充值。
// 逻辑在 internal/nodeinit.AccountBootstrap（与 CLI 共用）。

package ui

import (
	"context"
	"net/http"
	"time"

	"github.com/computeflux/tee-node-loader/internal/nodeinit"
)

func handleAccountInit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	// 引导运行 + 主链连接观察（enclave 加载 ~30s、map_account 上链等待）整体给 6 分钟
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Minute)
	defer cancel()
	writeJSON(w, nodeinit.AccountBootstrap(ctx, nodeinit.Opts{
		DataDir:    dataDir,
		ComposeDir: composeDir,
	}))
}
