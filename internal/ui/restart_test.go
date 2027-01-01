package ui

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// fakeDocker 起一个走 unix socket 的假 Docker Engine API：listJSON 决定
// GET /containers/json 的响应；restartStatus 为 restart 请求的返回码；
// restartCalls 记录收到的 restart 路径。
func fakeDocker(t *testing.T, listJSON string, restartStatus int, restartCalls *[]string) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "docker.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1.41/containers/json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(listJSON))
	})
	mux.HandleFunc("/v1.41/containers/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			*restartCalls = append(*restartCalls, r.URL.RequestURI())
			w.WriteHeader(restartStatus) // 204 = 成功；其余按失败处理
			return
		}
		http.Error(w, "unexpected "+r.Method, http.StatusBadRequest)
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close(); ln.Close() })

	old := dockerSock
	dockerSock = sock
	t.Cleanup(func() { dockerSock = old })
}

const twoContainers = `[
	{"Id":"aaa","Names":["/tee-node-loader"],"State":"running"},
	{"Id":"bbb","Names":["/tee-node-loader-pccs"],"State":"exited"}
]`

func doRestart(t *testing.T, target string) containerOpResult {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/restart?name="+target, nil)
	rec := httptest.NewRecorder()
	handleRestart(rec, req)
	var res containerOpResult
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	return res
}

func doStop(t *testing.T, target string) containerOpResult {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/stop?name="+target, nil)
	rec := httptest.NewRecorder()
	handleStop(rec, req)
	var res containerOpResult
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	return res
}

func doStart(t *testing.T, target string) containerOpResult {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/start?name="+target, nil)
	rec := httptest.NewRecorder()
	handleStart(rec, req)
	var res containerOpResult
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	return res
}

func TestHandleRestart(t *testing.T) {
	t.Run("restarts single running container", func(t *testing.T) {
		var calls []string
		fakeDocker(t, twoContainers, http.StatusNoContent, &calls)
		res := doRestart(t, "tee-node-loader")
		if !res.OK || res.Name != "tee-node-loader" {
			t.Fatalf("want ok + name, got %+v", res)
		}
		if len(calls) != 1 || calls[0] != "/v1.41/containers/aaa/restart?t=35" {
			t.Fatalf("restart call = %v, want exactly [/v1.41/containers/aaa/restart?t=35]", calls)
		}
	})

	t.Run("stopped container rejected", func(t *testing.T) {
		var calls []string
		fakeDocker(t, twoContainers, http.StatusNoContent, &calls)
		res := doRestart(t, "tee-node-loader-pccs")
		if res.OK || res.Error == "" {
			t.Fatalf("stopped container must error, got %+v", res)
		}
		if len(calls) != 0 {
			t.Fatalf("no restart call expected, got %v", calls)
		}
	})

	t.Run("foreign container rejected", func(t *testing.T) {
		var calls []string
		fakeDocker(t, twoContainers, http.StatusNoContent, &calls)
		// 不在栈列表里的容器名 → 拒绝（防止经面板重启任意容器）
		res := doRestart(t, "some-other-container")
		if res.OK || res.Error == "" {
			t.Fatalf("foreign container must error, got %+v", res)
		}
		if len(calls) != 0 {
			t.Fatalf("no restart call expected, got %v", calls)
		}
	})

	t.Run("missing name rejected", func(t *testing.T) {
		var calls []string
		fakeDocker(t, twoContainers, http.StatusNoContent, &calls)
		req := httptest.NewRequest(http.MethodPost, "/api/restart", nil)
		rec := httptest.NewRecorder()
		handleRestart(rec, req)
		var res containerOpResult
		_ = json.Unmarshal(rec.Body.Bytes(), &res)
		if res.OK || res.Error == "" {
			t.Fatalf("missing name must error, got %+v", res)
		}
		if len(calls) != 0 {
			t.Fatalf("no restart call expected, got %v", calls)
		}
	})

	t.Run("get rejected", func(t *testing.T) {
		var calls []string
		fakeDocker(t, twoContainers, http.StatusNoContent, &calls)
		req := httptest.NewRequest(http.MethodGet, "/api/restart?name=tee-node-loader", nil)
		rec := httptest.NewRecorder()
		handleRestart(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("GET must be 405, got %d", rec.Code)
		}
	})

	t.Run("docker restart failure surfaced", func(t *testing.T) {
		var calls []string
		fakeDocker(t, twoContainers, http.StatusConflict, &calls) // 如容器恰好已停 → 409
		res := doRestart(t, "tee-node-loader")
		if res.OK || res.Error == "" {
			t.Fatalf("docker error must surface, got %+v", res)
		}
	})

	t.Run("docker unreachable", func(t *testing.T) {
		old := dockerSock
		dockerSock = filepath.Join(t.TempDir(), "missing.sock") // 不存在的 socket
		t.Cleanup(func() { dockerSock = old })
		res := doRestart(t, "tee-node-loader")
		if res.OK || res.Error == "" {
			t.Fatalf("want ok=false with error, got %+v", res)
		}
	})
}

func TestHandleStop(t *testing.T) {
	t.Run("stops single running container", func(t *testing.T) {
		var calls []string
		fakeDocker(t, twoContainers, http.StatusNoContent, &calls)
		res := doStop(t, "tee-node-loader")
		if !res.OK || res.Name != "tee-node-loader" {
			t.Fatalf("want ok + name, got %+v", res)
		}
		if len(calls) != 1 || calls[0] != "/v1.41/containers/aaa/stop?t=35" {
			t.Fatalf("stop call = %v, want exactly [/v1.41/containers/aaa/stop?t=35]", calls)
		}
	})

	t.Run("stopped container rejected", func(t *testing.T) {
		var calls []string
		fakeDocker(t, twoContainers, http.StatusNoContent, &calls)
		res := doStop(t, "tee-node-loader-pccs")
		if res.OK || res.Error == "" {
			t.Fatalf("stopped container must error, got %+v", res)
		}
		if len(calls) != 0 {
			t.Fatalf("no stop call expected, got %v", calls)
		}
	})

	t.Run("foreign container rejected", func(t *testing.T) {
		var calls []string
		fakeDocker(t, twoContainers, http.StatusNoContent, &calls)
		res := doStop(t, "some-other-container")
		if res.OK || res.Error == "" {
			t.Fatalf("foreign container must error, got %+v", res)
		}
		if len(calls) != 0 {
			t.Fatalf("no stop call expected, got %v", calls)
		}
	})

	t.Run("docker stop failure surfaced", func(t *testing.T) {
		var calls []string
		fakeDocker(t, twoContainers, http.StatusConflict, &calls) // 如容器恰好已停 → 409
		res := doStop(t, "tee-node-loader")
		if res.OK || res.Error == "" {
			t.Fatalf("docker error must surface, got %+v", res)
		}
	})
}

func TestHandleStart(t *testing.T) {
	t.Run("starts stopped container (no grace-period param)", func(t *testing.T) {
		var calls []string
		fakeDocker(t, twoContainers, http.StatusNoContent, &calls)
		res := doStart(t, "tee-node-loader-pccs") // bbb = exited
		if !res.OK || res.Name != "tee-node-loader-pccs" {
			t.Fatalf("want ok + name, got %+v", res)
		}
		if len(calls) != 1 || calls[0] != "/v1.41/containers/bbb/start" {
			t.Fatalf("start call = %v, want exactly [/v1.41/containers/bbb/start]", calls)
		}
	})

	t.Run("running container rejected", func(t *testing.T) {
		var calls []string
		fakeDocker(t, twoContainers, http.StatusNoContent, &calls)
		res := doStart(t, "tee-node-loader") // aaa = running → 已在运行，无需启动
		if res.OK || res.Error == "" {
			t.Fatalf("running container must error, got %+v", res)
		}
		if len(calls) != 0 {
			t.Fatalf("no start call expected, got %v", calls)
		}
	})

	t.Run("foreign container rejected", func(t *testing.T) {
		var calls []string
		fakeDocker(t, twoContainers, http.StatusNoContent, &calls)
		res := doStart(t, "some-other-container")
		if res.OK || res.Error == "" {
			t.Fatalf("foreign container must error, got %+v", res)
		}
		if len(calls) != 0 {
			t.Fatalf("no start call expected, got %v", calls)
		}
	})
}
