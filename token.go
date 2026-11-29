package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// randomToken 生成 URL 安全的随机串，用于 API_SERVER_KEY。
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	s := base64.RawURLEncoding.EncodeToString(b)
	if len(s) > 32 {
		s = s[:32]
	}
	return s, nil
}

// mustRandomHex 生成 n 字节（2n 位十六进制字符）的强随机令牌，用于本机 HTTP 会话与 CSRF 守卫。
func mustRandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}

func constantTimeEq(a, b string) bool {
	if a == "" || b == "" || len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

var _ = fmt.Sprintf
