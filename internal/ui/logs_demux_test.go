package ui

import (
	"bytes"
	"testing"
)

// mkFrame 构造一个 docker 复用帧：[stream][3 零字节][4 字节大端长度][载荷]
func mkFrame(stream byte, payload string) []byte {
	h := []byte{stream, 0, 0, 0,
		byte(len(payload) >> 24), byte(len(payload) >> 16), byte(len(payload) >> 8), byte(len(payload))}
	return append(h, payload...)
}

func TestTryDemuxDockerLogs(t *testing.T) {
	// tee-node 彩色日志的真实形态：每行一个帧，载荷以 ESC SGR 开头/结尾
	ansi1 := "\x1b[1;30;42m PubKey \x1b[0m RVP2t5\n"
	ansi2 := "\x1b[1;30;43m Ed25519 Key \x1b[0m 5CkY\n"
	framed := append(mkFrame(1, ansi1), mkFrame(1, ansi2)...)

	t.Run("multiplexed frames stripped", func(t *testing.T) {
		got, ok := tryDemuxDockerLogs(framed)
		if !ok {
			t.Fatal("valid muxed stream must be accepted")
		}
		if want := ansi1 + ansi2; !bytes.Equal(got, []byte(want)) {
			t.Fatalf("demux mismatch:\n got %q\nwant %q", got, want)
		}
	})

	t.Run("plain text passthrough", func(t *testing.T) {
		// TTY 容器日志：无帧头的纯文本，首字节可打印 → 必须原样返回
		plain := []byte("2026-12-31T22:40:40.123 INFO started node\nsecond line here\n")
		got, ok := tryDemuxDockerLogs(plain)
		if ok {
			t.Fatal("plain text must not be accepted as muxed")
		}
		if !bytes.Equal(got, plain) {
			t.Fatalf("plain text must pass through untouched, got %q", got)
		}
	})

	t.Run("truncated tail dropped", func(t *testing.T) {
		// LimitReader 截断：末帧只剩半截 → 丢弃残尾，保留完整帧
		full := mkFrame(1, ansi1)
		truncated := append(full, mkFrame(1, ansi2)[:20]...)
		got, ok := tryDemuxDockerLogs(truncated)
		if !ok {
			t.Fatal("truncated muxed stream must still be accepted")
		}
		if want := ansi1; !bytes.Equal(got, []byte(want)) {
			t.Fatalf("truncation mismatch:\n got %q\nwant %q", got, want)
		}
	})

	t.Run("short body passthrough", func(t *testing.T) {
		short := []byte("abc")
		got, ok := tryDemuxDockerLogs(short)
		if ok || !bytes.Equal(got, short) {
			t.Fatalf("body < 8 bytes must pass through, got %q ok=%v", got, ok)
		}
	})

	t.Run("invalid frame mid-stream rejects all", func(t *testing.T) {
		// 首帧合法、次帧头非法（stream=9）→ 整体判定非复用流，原样返回
		bad := append(mkFrame(1, ansi1), mkFrame(9, "x")...)
		got, ok := tryDemuxDockerLogs(bad)
		if ok {
			t.Fatal("invalid frame must reject muxed interpretation")
		}
		if !bytes.Equal(got, bad) {
			t.Fatalf("rejected body must pass through untouched, got %q", got)
		}
	})

	t.Run("empty frames tolerated", func(t *testing.T) {
		stream := append(mkFrame(1, ""), mkFrame(2, ansi1)...)
		got, ok := tryDemuxDockerLogs(stream)
		if !ok || string(got) != ansi1 {
			t.Fatalf("empty frame handling wrong: got %q ok=%v", got, ok)
		}
	})
}
