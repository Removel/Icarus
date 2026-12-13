package config

import (
	"net/url"
	"strings"
)

// 仅允许部署者指定的 HTTP(S) 根地址，不能由配对方扩展探测范围。
func Root(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 512 || u.Hostname() == "" || u.User != nil {
		return ""
	}
	if (u.Scheme != "http" && u.Scheme != "https") || (u.Path != "" && u.Path != "/") {
		return ""
	}
	if strings.ContainsAny(raw, "?#%\\") {
		return ""
	}
	return u.Scheme + "://" + strings.ToLower(u.Host)
}
