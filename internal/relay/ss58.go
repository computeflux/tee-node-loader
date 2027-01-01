// ss58.go — SS58 地址解码。
//
// 移植自 tee-node pkg/crypto/key_ss58.go（SS58Decode，算法同 paritytech/substrate
// primitives/core crypto.rs）——loader 不依赖 tee-node 模块，保持这份自包含实现；
// 上游变更时同步。仅解码需要：tee-node 账户模式输出的中继链账户即 SS58 字符串。

package relay

import (
	"bytes"
	"fmt"

	"github.com/decred/base58"
	"golang.org/x/crypto/blake2b"
)

// SS58Decode 解码 SS58 checksum 地址，返回网络前缀与公钥数据（ed25519 为 32 字节）。
func SS58Decode(address string) (uint16, []byte, error) {
	data := base58.Decode(address)
	if len(data) < 2 {
		return 0, nil, fmt.Errorf("expected at least 2 bytes in base58 decoded address")
	}

	prefixLen := int8(0)
	ident := uint16(0)
	if data[0] <= 63 {
		prefixLen = 1
		ident = uint16(data[0])
	} else if data[0] < 127 {
		lower := (data[0] << 2) | (data[1] >> 6)
		upper := data[1] & 0b00111111
		prefixLen = 2
		ident = uint16(lower) | (uint16(upper) << 8)
	} else {
		return 0, nil, fmt.Errorf("invalid address")
	}

	const checksumLen = 2
	hash := ss58Hash(data[:len(data)-checksumLen])
	checksum := hash[:checksumLen]

	givenChecksum := data[len(data)-checksumLen:]
	if !bytes.Equal(givenChecksum, checksum) {
		return 0, nil, fmt.Errorf("checksum mismatch: expected %v but got %v", checksum, givenChecksum)
	}

	return ident, data[prefixLen : len(data)-checksumLen], nil
}

// SS58Encode 把公钥编码为 SS58 checksum 地址（format=42 为通用子网前缀）。
// 移植自 tee-node pkg/crypto/key_ss58.go（算法同 paritytech/substrate）。
func SS58Encode(pubkey []byte, format uint16) string {
	ident := format & 0b0011_1111_1111_1111
	var prefix []byte
	if ident <= 63 {
		prefix = []byte{uint8(ident)}
	} else if ident <= 16_383 {
		first := uint8(ident&0b0000_0000_1111_1100) >> 2
		second := uint8(ident>>8) | uint8(ident&0b0000_0000_0000_0011)<<6
		prefix = []byte{first | 0b01000000, second}
	} else {
		panic("unreachable: masked out the upper two bits")
	}
	body := append(prefix, pubkey...)
	hash := ss58Hash(body)
	return base58.Encode(append(body, hash[:2]...))
}

func ss58Hash(data []byte) [64]byte {
	return blake2b.Sum512(append([]byte("SS58PRE"), data...))
}
