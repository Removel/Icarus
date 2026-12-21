package logic_test

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/testutil"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"
)

func digest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func checkKey(t *testing.T, key, prefix string) {
	t.Helper()
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(key, prefix))
	if !strings.HasPrefix(key, prefix) || err != nil || len(data) != 32 {
		t.Fatalf("%s 凭据格式错误", prefix)
	}
}

func TestManagementKeys(t *testing.T) {
	s, c, _ := testutil.ManagementFixture(t)
	ctx := t.Context()
	created, err := s.CreateService(ctx, &pb.CreateServiceRequest{ServiceName: " weather ", Url: "https://example.test", AllowUserControl: true, AllowAgentControl: true})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Service.ServiceId
	if !created.Service.Enabled || created.Service.Online || created.Service.ServiceName != "weather" || id == "" {
		t.Fatal("注册信息错误")
	}
	keys := created.Keys
	checkKey(t, keys.ServiceKey, "sk_")
	checkKey(t, keys.UserKey, "uk_")
	checkKey(t, keys.AgentKey, "ak_")
	block, err := aes.NewCipher(bytes.Repeat([]byte{0xab}, 32))
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		t.Fatal(err)
	}
	checkStored := func() {
		t.Helper()
		row, err := c.Services.Get(ctx, id)
		if err != nil || row.UserKeyHash == nil || *row.UserKeyHash != digest(keys.UserKey) || row.ServiceKeyHash != digest(keys.ServiceKey) {
			t.Fatalf("入站凭据摘要不符：%v", err)
		}
		userKey, err := gcm.Open(nil, nil, row.UserKeyEncrypted, []byte("user:"+id))
		if err != nil || string(userKey) != keys.UserKey {
			t.Fatal("User Key 密文应与本次签发的凭据和摘要一致")
		}
		if _, err := gcm.Open(nil, nil, row.UserKeyEncrypted, []byte(id)); err == nil {
			t.Fatal("User Key 密文不能当作 Agent Key 解密")
		}
		plain, err := gcm.Open(nil, nil, row.AgentKeyEncrypted, []byte(id))
		if err != nil || string(plain) != keys.AgentKey {
			t.Fatal("Agent Key 必须可解密且绑定服务 ID")
		}
	}
	checkStored()
	for _, tc := range []struct {
		kind pb.KeyType
		key  *string
	}{
		{pb.KeyType_KEY_TYPE_SERVICE, &keys.ServiceKey},
		{pb.KeyType_KEY_TYPE_USER, &keys.UserKey},
		{pb.KeyType_KEY_TYPE_AGENT, &keys.AgentKey},
	} {
		reset, err := s.ResetServiceKey(ctx, &pb.ResetServiceKeyRequest{ServiceId: id, KeyType: tc.kind})
		if err != nil || reset.Key == *tc.key {
			t.Fatalf("重置 %s 失败：%v", tc.kind, err)
		}
		checkKey(t, reset.Key, (*tc.key)[:3])
		*tc.key = reset.Key
		checkStored()
	}
}
