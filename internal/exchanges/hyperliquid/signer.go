package hyperliquid

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"

	"github.com/decred/dcrd/dcrec/secp256k1/v4"
	decredEcdsa "github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
	"golang.org/x/crypto/sha3"
)

const (
	hlMainnetSource = "a"
	hlTestnetSource = "b"

	hlChainID = 1337
)

var (
	eip712DomainTypeHash [32]byte
	agentTypeHash        [32]byte
	domainSeparatorHash  [32]byte
)

func init() {

	copy(eip712DomainTypeHash[:], keccak256([]byte(
		"EIP712Domain(string name,string version,uint256 chainId,address verifyingContract)",
	)))

	copy(agentTypeHash[:], keccak256([]byte(
		"Agent(string source,bytes32 connectionId)",
	)))

	nameHash := keccak256([]byte("Exchange"))
	versionHash := keccak256([]byte("1"))
	chainIDBytes := padLeft32(big.NewInt(hlChainID).Bytes())
	var verifyingContract [32]byte

	domainData := make([]byte, 0, 160)
	domainData = append(domainData, eip712DomainTypeHash[:]...)
	domainData = append(domainData, nameHash...)
	domainData = append(domainData, versionHash...)
	domainData = append(domainData, chainIDBytes[:]...)
	domainData = append(domainData, verifyingContract[:]...)

	copy(domainSeparatorHash[:], keccak256(domainData))
}

type hlSignature struct {
	R string `json:"r"`
	S string `json:"s"`
	V int    `json:"v"`
}

func (c *Client) signL1Action(actionBytes []byte, nonce uint64, vaultAddress *string) (*hlSignature, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("未配置私钥，无法签名交易")
	}

	nonceBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(nonceBytes, nonce)

	hashInput := make([]byte, 0, len(actionBytes)+9)
	hashInput = append(hashInput, actionBytes...)
	hashInput = append(hashInput, nonceBytes...)

	if vaultAddress != nil && *vaultAddress != "" {
		hashInput = append(hashInput, 0x01)
		vaultBytes, err := hexToBytes(*vaultAddress)
		if err != nil {
			return nil, fmt.Errorf("无效的 vault 地址: %w", err)
		}
		hashInput = append(hashInput, vaultBytes...)
	} else {
		hashInput = append(hashInput, 0x00)
	}

	connectionId := keccak256(hashInput)

	sourceHash := keccak256([]byte(hlMainnetSource))

	structData := make([]byte, 0, 96)
	structData = append(structData, agentTypeHash[:]...)
	structData = append(structData, sourceHash...)
	structData = append(structData, connectionId...)
	structHash := keccak256(structData)

	digestInput := make([]byte, 0, 66)
	digestInput = append(digestInput, 0x19, 0x01)
	digestInput = append(digestInput, domainSeparatorHash[:]...)
	digestInput = append(digestInput, structHash...)
	digest := keccak256(digestInput)

	return c.signDigest(digest)
}

func (c *Client) signDigest(hash []byte) (*hlSignature, error) {
	privKeyBytes, err := hexToBytes(c.apiKey)
	if err != nil {
		return nil, fmt.Errorf("无效的私钥格式: %w", err)
	}

	if len(privKeyBytes) != 32 {
		return nil, fmt.Errorf("私钥长度错误: 期望 32 字节，实际 %d 字节", len(privKeyBytes))
	}

	privKey := secp256k1.PrivKeyFromBytes(privKeyBytes)

	sig := decredEcdsa.SignCompact(privKey, hash, false)

	v := int(sig[0])
	r := sig[1:33]
	s := sig[33:65]

	return &hlSignature{
		R: "0x" + hex.EncodeToString(r),
		S: "0x" + hex.EncodeToString(s),
		V: v,
	}, nil
}

func keccak256(data []byte) []byte {
	h := sha3.NewLegacyKeccak256()
	h.Write(data)
	return h.Sum(nil)
}

func padLeft32(b []byte) [32]byte {
	var result [32]byte
	if len(b) > 32 {
		copy(result[:], b[:32])
	} else {
		copy(result[32-len(b):], b)
	}
	return result
}

func hexToBytes(s string) ([]byte, error) {
	s = strings.TrimPrefix(s, "0x")
	s = strings.TrimPrefix(s, "0X")
	if len(s)%2 != 0 {
		s = "0" + s
	}
	return hex.DecodeString(s)
}
