package credential

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
)

const (
	ServicePrefix = "sk_"
	UserPrefix    = "uk_"
	AgentPrefix   = "ak_"
)

func Generate(prefix string) string {
	var key [32]byte
	rand.Read(key[:])
	return prefix + base64.RawURLEncoding.EncodeToString(key[:])
}

func Hash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// NewKeyCipher 使用持久部署密钥，随机 nonce 由 GCM 生成并随密文保存。
func NewKeyCipher(encoded string) (cipher.AEAD, error) {
	key, err := hex.DecodeString(encoded)
	if err != nil || len(key) != 32 {
		return nil, errors.New("ICARUS_BACKEND_AGENT_KEY_ENCRYPTION_KEY 必须为 64 位十六进制字符串")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
