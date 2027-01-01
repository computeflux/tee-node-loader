package ui

import (
	"encoding/json"
	"math"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

// 真实响应形态的夹具（tee-node-loader /stats?stream=false 摘录）：
// precpu_stats.cpu_usage.total_usage 必须能被解析——曾因裸字段名缺 json tag
// （totalusage ≠ total_usage，大小写不敏感匹配不忽略下划线）解成 0，
// cpuDelta 变成自容器启动的累计值 → CPU% 虚高到数千。
const statsFixture = `{
  "cpu_stats": {
    "cpu_usage": {"total_usage": 78031337000, "percpu_usage": [1,2,3,4,5,6,7,8], "system_cpu_time": 123},
    "system_cpu_usage": 13704705310000000,
    "online_cpus": 8,
    "throttling_data": {"periods": 0, "throttled_periods": 0, "throttled_time": 0}
  },
  "precpu_stats": {
    "cpu_usage": {"total_usage": 78000738000, "percpu_usage": [1,2,3,4,5,6,7,8], "system_cpu_time": 123},
    "system_cpu_usage": 13704697480000000,
    "online_cpus": 8,
    "throttling_data": {"periods": 0, "throttled_periods": 0, "throttled_time": 0}
  },
  "memory_stats": {"usage": 2572263424, "limit": 24909029376},
  "pids_stats": {"current": 10}
}`

func TestContainerStatsParsesPreCPU(t *testing.T) {
	// 钉住解析本身：tag 回归时这里直接失败
	var s dockerStats
	if err := json.Unmarshal([]byte(statsFixture), &s); err != nil {
		t.Fatal(err)
	}
	if s.PreCPUStats.CPUUsage.TotalUsage != 78000738000 {
		t.Fatalf("precpu total_usage not parsed: got %d (json tag regression?)", s.PreCPUStats.CPUUsage.TotalUsage)
	}

	// 假 unix socket 走完整 containerStats 路径（与面板同一条代码）
	sock := filepath.Join(t.TempDir(), "docker.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1.41/containers/x/stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(statsFixture))
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close(); ln.Close() })
	old := dockerSock
	dockerSock = sock
	t.Cleanup(func() { dockerSock = old })

	cs, err := containerStats(dockerClient(5*time.Second), "x")
	if err != nil {
		t.Fatal(err)
	}
	want := float64(78031337000-78000738000) / float64(13704705310000000-13704697480000000) * 8 * 100
	if math.Abs(cs.CPUPct-want) > 0.01 {
		t.Fatalf("pct = %.4f, want %.4f", cs.CPUPct, want)
	}
	if cs.CPUPct > 100 { // 8 核机器上正常差分绝不该超 100%（虚高 bug 的特征是数千）
		t.Fatalf("pct implausibly high: %.2f", cs.CPUPct)
	}
	if cs.MemUsage != 2572263424 || cs.MemLimit != 24909029376 {
		t.Fatalf("mem fields wrong: %+v", cs)
	}
}
