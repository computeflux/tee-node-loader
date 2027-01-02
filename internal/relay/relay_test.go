package relay

import (
	"math/big"
	"testing"
)

// SS58Decode 黄金用例：tee-node 账户模式真实输出的中继链地址（前缀 42、32 字节 ed25519 公钥）。
func TestSS58Decode_TeeNodeAddress(t *testing.T) {
	prefix, pub, err := SS58Decode("5CgCxd4ZxTATQzJM1u3hDhS16vvUNNitg438hThdsim182Ud")
	if err != nil {
		t.Fatalf("SS58Decode: %v", err)
	}
	if prefix != 42 {
		t.Errorf("prefix = %d, want 42", prefix)
	}
	if len(pub) != 32 {
		t.Errorf("pubkey len = %d, want 32", len(pub))
	}
}

func TestSS58Decode_BadChecksum(t *testing.T) {
	if _, _, err := SS58Decode("5CgCxd4ZxTATQzJM1u3hDhS16vvUNNitg438hThdsim182Ue"); err == nil {
		t.Fatal("expected checksum error, got nil")
	}
}

func TestFormatUnits(t *testing.T) {
	cases := []struct {
		raw      string
		decimals int
		want     string
	}{
		{"0", 12, "0"},
		{"1000000000000", 12, "1"},   // 1 整代币
		{"1500000000000", 12, "1.5"}, // 尾零去除
		{"123456789012345", 12, "123.456789012345"},
		{"1", 12, "0.000000000001"},
		{"-500000000000", 12, "-0.5"},
	}
	for _, c := range cases {
		v, ok := new(big.Int).SetString(c.raw, 10)
		if !ok {
			t.Fatalf("bad raw %q", c.raw)
		}
		if got := formatUnits(v, c.decimals); got != c.want {
			t.Errorf("formatUnits(%s, %d) = %q, want %q", c.raw, c.decimals, got, c.want)
		}
	}
}

func TestParseMinBalance(t *testing.T) {
	if got := ParseMinBalance("", 12); got != nil {
		t.Errorf("empty = %v, want nil", got)
	}
	if got := ParseMinBalance("0", 12); got != nil {
		t.Errorf("zero = %v, want nil（不拦截）", got)
	}
	if got := ParseMinBalance("-1", 12); got != nil {
		t.Errorf("negative = %v, want nil", got)
	}
	if got := ParseMinBalance("abc", 12); got != nil {
		t.Errorf("invalid = %v, want nil", got)
	}
	got := ParseMinBalance("0.1", 12)
	want := new(big.Int).Exp(big.NewInt(10), big.NewInt(11), nil) // 0.1 * 1e12
	if got == nil || got.Cmp(want) != 0 {
		t.Errorf("ParseMinBalance(0.1, 12) = %v, want %v", got, want)
	}
	// 超精度向上取整：0.0000000000001（13 位小数）→ 1 raw
	got = ParseMinBalance("0.0000000000001", 12)
	if got == nil || got.Cmp(big.NewInt(1)) != 0 {
		t.Errorf("ParseMinBalance(1e-13, 12) = %v, want 1", got)
	}
}

func TestChainConfig(t *testing.T) {
	if c := ChainConfig("test"); !c.Enabled || len(c.URLs) == 0 || c.Decimals != 12 {
		t.Errorf("test config = %+v, want enabled with URLs", c)
	}
	if c := ChainConfig("local"); !c.Enabled || len(c.URLs) == 0 {
		t.Errorf("local config = %+v, want enabled with URLs", c)
	}
	// main：镜像 tee-node config/main.go MainChainConfig（Asset Hub 主网）——
	// 钉住 URL/Label，tee-node 侧变更时本测试提醒同步。
	if c := ChainConfig("main"); !c.Enabled || len(c.URLs) != 1 ||
		c.URLs[0] != "wss://polkadot-asset-hub-rpc.polkadot.io" ||
		c.Label != "Polkadot (Asset Hub)" || c.Decimals != 12 {
		t.Errorf("main config = %+v, want enabled mirroring tee-node config/main.go", c)
	}
	if c := ChainConfig("staging"); c.Enabled || len(c.URLs) != 0 {
		t.Errorf("unknown env = %+v, want disabled", c)
	}
}
