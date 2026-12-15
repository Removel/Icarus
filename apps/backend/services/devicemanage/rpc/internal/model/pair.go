package model

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/redis/go-redis/v9"
)

const PairTTL = 5 * time.Minute

type Pairs struct{ cache *redis.Client }

func NewPairs(cache *redis.Client) *Pairs { return &Pairs{cache: cache} }

func pairID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "devicemanage:pair:" + hex.EncodeToString(sum[:])
}

func (p *Pairs) Issue(ctx context.Context) (string, error) {
	limit := big.NewInt(1_000_000)
	for range 10 {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		key := fmt.Sprintf("%06d", n.Int64())
		// 碰到仍有效的码就重新生成，不能覆盖它或刷新其有效期。
		ok, err := p.cache.SetNX(ctx, pairID(key), "1", PairTTL).Result()
		if err != nil {
			return "", err
		}
		if ok {
			return key, nil
		}
	}
	return "", errors.New("未能分配可用的配对码")
}

// ValidPairCode 仅验证配对码，不删除也不续期。
func (p *Pairs) ValidPairCode(ctx context.Context, key string) (bool, error) {
	n, err := p.cache.Exists(ctx, pairID(key)).Result()
	return n == 1, err
}

var ErrInvalidPairCode = errors.New("配对码无效或已过期")

func (p *Pairs) ConsumePairCode(ctx context.Context, code string) error {
	v, err := p.cache.GetDel(ctx, pairID(code)).Result()
	if errors.Is(err, redis.Nil) || (err == nil && v != "1") {
		return ErrInvalidPairCode
	}
	return err
}
