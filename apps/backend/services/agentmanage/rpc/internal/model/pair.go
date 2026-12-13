package model

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

const PairTTL = 5 * time.Minute

type Pairs struct{ cache *redis.Client }

func NewPairs(cache *redis.Client) *Pairs { return &Pairs{cache: cache} }

func pairID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "agentmanage:pair:" + hex.EncodeToString(sum[:])
}

func (p *Pairs) Issue(ctx context.Context) (string, error) {
	key := rand.Text()
	return key, p.cache.Set(ctx, pairID(key), "1", PairTTL).Err()
}

func (p *Pairs) ConsumePairKey(ctx context.Context, key string) (bool, error) {
	v, err := p.cache.GetDel(ctx, pairID(key)).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	return v == "1", err
}
