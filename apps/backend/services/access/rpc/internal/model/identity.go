package model

import (
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

// User 在 Access 启动时创建，不保存明文密码。
type User struct {
	username     string
	passwordHash []byte
}

func NewUser(username, password string) (*User, error) {
	username = strings.TrimSpace(username)
	if username == "" || utf8.RuneCountInString(username) > 64 {
		return nil, errors.New("ICARUS_BACKEND_USERNAME 不能为空或超过 64 个字符")
	}
	if password == "" || len(password) > 72 {
		return nil, errors.New("ICARUS_BACKEND_PASSWORD 不能为空或超过 72 字节")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	return &User{username: username, passwordHash: hash}, nil
}

func (u *User) CheckPassword(username, password string) bool {
	return strings.TrimSpace(username) == u.username && len(password) <= 72 &&
		bcrypt.CompareHashAndPassword(u.passwordHash, []byte(password)) == nil
}
