package model

import (
	"strings"
	"testing"
)

func TestUserCredentials(t *testing.T) {
	user, err := NewUser(" alice ", " test ")
	if err != nil {
		t.Fatal(err)
	}
	if !user.CheckPassword("alice", " test ") || user.CheckPassword("alice", "test") || user.CheckPassword("other", " test ") {
		t.Fatal("应匹配配置的账号并保留密码首尾空格")
	}
	long := strings.Repeat("a", 72)
	user, err = NewUser("alice", long)
	if err != nil || user.CheckPassword("alice", long+"b") {
		t.Fatal("不能只比较密码前 72 字节")
	}
}

func TestInvalidUserConfig(t *testing.T) {
	for _, tc := range []struct{ username, password string }{
		{"", "test"}, {"  ", "test"}, {strings.Repeat("名", 65), "test"},
		{"alice", ""}, {"alice", strings.Repeat("密", 25)},
	} {
		if _, err := NewUser(tc.username, tc.password); err == nil {
			t.Fatal("启动时应拒绝无法使用的账号配置")
		}
	}
}
