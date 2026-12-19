package subscribe

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"net"
	"strconv"
	"strings"

	"gvboard/internal/phpx"
)

// 以用户为单位生成稳定的 240～254 段地址，订阅、节点、令牌的变更都不影响结果。
func (s *Service) decoyIP(userID int64) string {
	mac := hmac.New(sha256.New, []byte(s.AppKey))
	fmt.Fprintf(mac, "gvboard:decoy-entry:%d", userID)
	b := mac.Sum(nil)
	return fmt.Sprintf("%d.%d.%d.%d", 240+b[0]%15, 1+b[1]%254, 1+b[2]%254, 1+b[3]%254)
}

// 仅修改本次下发的深拷贝。插件可能在不同订阅之间复用节点和嵌套配置。
func decoyServers(servers []*phpx.Arr, ip string) []*phpx.Arr {
	out := make([]*phpx.Arr, len(servers))
	renamed := 0
	for i, src := range servers {
		node := src.Clone()
		originals := make(map[string]bool)
		replaceEndpoints(node, ip, originals, false)
		if originals[strings.ToLower(strings.TrimSpace(node.Str("name")))] {
			renamed++
			name := ip
			if renamed > 1 {
				name += " #" + strconv.Itoa(renamed)
			}
			node.Set("name", name)
		}
		for _, key := range []string{"tls_settings", "tlsSettings"} {
			if tls, ok := node.Get(key).(*phpx.Arr); ok {
				// ECH 的公开名称及证书信息也可能指向原入口。
				tls.Del("ech_config")
				tls.Del("tls_cert")
				tls.Del("pinned_peer_cert_sha256")
			}
		}
		// 节点表的更新时间没变，旧客户端也必须重新拉取，不能复用原 ETag。
		if key := node.Str("cache_key"); key != "" {
			node.Set("cache_key", fmt.Sprintf("%x", sha256.Sum256([]byte(key+":"+ip))))
		}
		out[i] = node
	}
	return out
}

// 只替换地址字段及 Host 数组，不能对整个配置做字符串替换，否则可能改到密码、路径或密钥。
func replaceEndpoints(a *phpx.Arr, ip string, originals map[string]bool, hostList bool) {
	a.Each(func(key, value any) {
		field, _ := key.(string)
		match := hostList
		switch strings.ToLower(field) {
		case "host", "server", "address", "listen_ip", "server_name", "servername", "server-name",
			"sni", "obfs-host", "obfs_host", "obfshost", "authority", ":authority":
			match = true
		}
		switch v := value.(type) {
		case *phpx.Arr:
			replaceEndpoints(v, ip, originals, match && v.IsList())
		case string:
			if !match || v == "" {
				return
			}
			originals[strings.ToLower(strings.TrimSpace(v))] = true
			if host, port, err := net.SplitHostPort(v); err == nil && port != "" {
				originals[strings.ToLower(host)] = true
				a.Set(key, net.JoinHostPort(ip, port))
			} else {
				a.Set(key, ip)
			}
		}
	})
}
