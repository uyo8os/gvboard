package subscribe

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"

	"gorm.io/gorm"

	"gvboard/internal/model"
	"gvboard/internal/phpx"
	"gvboard/internal/subscription"
	"gvboard/internal/testutil"
)

func TestDecoyFields(t *testing.T) {
	svc := &Service{AppKey: "test-key"}
	ip := svc.decoyIP(21)
	if ip != svc.decoyIP(21) || ip == svc.decoyIP(22) {
		t.Fatal("用户地址不一致", ip)
	}
	for id := int64(1); id < 4096; id++ {
		addr, err := netip.ParseAddr(svc.decoyIP(id))
		if err != nil || !addr.Is4() || addr.As4()[0] < 240 || addr.As4()[0] > 254 {
			t.Fatal(addr, err)
		}
	}
	tls := phpx.Map("server_name", "sni.example", "ech_config", "old", "pinned_peer_cert_sha256", "old", "public_key", "abc")
	src := phpx.Map("host", "origin.example", "name", "origin.example", "tls_settings", tls,
		"obfs-host", "obfs.example", "obfs_settings", phpx.Map("host", "obfs.example"), "sni", "tls.example", "serverName", "",
		"port", int64(14567), "password", "origin.example", "obfs_password", "origin.example", "network_settings", phpx.Map("headers", phpx.Map("hOsT", phpx.Strings("a.example", "b.example:443"))))
	nodes := decoyServers([]*phpx.Arr{src, src}, ip)
	n := nodes[0]
	if n.Str("host") != ip || n.Str("sni") != ip || n.Str("tls_settings", "server_name") != ip || n.Str("obfs-host") != ip || n.Str("obfs_settings", "host") != ip ||
		n.Str("network_settings", "headers", "hOsT", 0) != ip || n.Str("network_settings", "headers", "hOsT", 1) != ip+":443" ||
		n.Str("name") != ip || n.Str("name") == nodes[1].Str("name") || n.Isset("tls_settings", "ech_config") || n.Isset("tls_settings", "pinned_peer_cert_sha256") {
		t.Fatal("地址替换不完整", string(phpx.JSONEncode(n, 0)))
	}
	if src.Str("host") != "origin.example" || tls.Str("server_name") != "sni.example" || n.Str("password") != "origin.example" || n.Str("obfs_password") != "origin.example" || n.Str("tls_settings", "public_key") != "abc" || n.Get("port") != int64(14567) || n.Str("serverName") != "" {
		t.Fatal("改变了原节点、凭据或端口")
	}
}

func TestDecoyAccount(t *testing.T) {
	for _, driver := range testutil.Drivers() {
		t.Run(driver, func(t *testing.T) {
			ctx := context.Background()
			e := newEnv(t, driver)
			svc := e.svc
			svc.AppKey = "test"
			user, sub := e.newSub(t, "decoy@test.example")
			_, independent := e.newSub(t, "independent@test.example")
			userSubs := subscription.Service{DB: svc.DB, Cache: svc.Cache, Settings: svc.Settings, Linker: svc.Linker}
			plan := model.Plan{Name: "test", GroupID: 1, TransferEnable: 100}
			e.create(t, &plan)
			createSub := func() *model.Subscription {
				t.Helper()
				var created *model.Subscription
				if err := svc.DB.Transaction(func(tx *gorm.DB) error {
					var err error
					created, err = userSubs.Create(tx, subscription.NewSubscription{UserID: user.ID, Plan: &plan, IgnoreLimit: true})
					return err
				}); err != nil {
					t.Fatal(err)
				}
				return created
			}
			second := createSub()
			e.create(t, &model.ServerVmess{ServerBase: base("ws", []int64{1}, ptr[int64](1), "1443"), Network: "ws", TLS: 1,
				TLSSettings: model.JSON(`{"serverName":"real-sni.example"}`), NetworkSettings: model.JSON(`{"headers":{"Host":"real-ws.example"},"path":"/ws"}`)})
			e.create(t, &model.ServerShadowsocks{ServerBase: base("ss", []int64{1}, ptr[int64](2), "8080"), Cipher: "aes-128-gcm", Obfs: ptr("http"), ObfsSettings: model.JSON(`{"host":"real-obfs.example"}`)})
			e.create(t, &model.ServerTrojan{ServerBase: base("trojan", []int64{1}, ptr[int64](3), "443"), ServerName: ptr("real-tls.example")})
			ip := svc.decoyIP(user.ID)
			if err := svc.DB.Model(user).Update("decoy_entry", 1).Error; err != nil {
				t.Fatal(err)
			}
			third := createSub()
			if raw, err := json.Marshal(user); err != nil || strings.Contains(string(raw), "decoy_entry") {
				t.Fatal("用户资料暴露开关", err)
			}
			list, err := userSubs.List(ctx, user.ID, "https://panel.example")
			if err != nil || len(list) != 3 {
				t.Fatal("用户订阅列表", err)
			}
			if body, err := json.Marshal(list); err != nil || strings.Contains(string(body), "decoy_entry") {
				t.Fatal("用户列表暴露开关", err)
			}
			fetch := func(token string, masked bool) {
				t.Helper()
				s, err := svc.Resolve(ctx, token)
				if err != nil {
					t.Fatal(err)
				}
				raw, _ := json.Marshal(s)
				if strings.Contains(string(raw), "decoy_entry") {
					t.Fatal("用户订阅暴露内部开关")
				}
				for _, flag := range []string{"clash", "meta", "sing-box 1.11.0", "app", "general"} {
					var r *Response
					if flag == "app" {
						r, err = svc.AppConfig(ctx, s)
					} else {
						r, err = svc.Subscribe(ctx, s, Request{Flag: flag, BaseURL: "https://panel.example"})
					}
					if err != nil {
						t.Fatal(flag, err)
					}
					body := string(r.Body)
					if flag == "general" {
						b, err := base64.StdEncoding.DecodeString(body)
						if err != nil {
							t.Fatal(err)
						}
						body = string(b)
					}
					if strings.Contains(body, ip) != masked || strings.Contains(body, "trojan.example.com") == masked || !strings.Contains(body, s.UUID) || strings.Contains(body, "decoy_entry") {
						t.Fatalf("%s 入口或凭据错误: %.240s", flag, body)
					}
					if masked && (strings.Contains(body, "real-") || strings.Contains(body, "ws.example.com") || strings.Contains(body, "ss.example.com")) {
						t.Fatal(flag, "残留真实地址")
					}
					if (flag == "clash" || flag == "app") && (!strings.Contains(body, "port: 1443") || !strings.Contains(body, "port: 8080") || (masked && strings.Count(body, ip) < 7)) {
						t.Fatal(flag, "端口、SNI 或 Host 错误")
					}
				}
			}
			fetch(sub.Token, true)
			fetch(second.Token, true)
			fetch(third.Token, true)
			fetch(independent.Token, false)
			if err := svc.DB.Model(user).Update("banned", 1).Error; err != nil {
				t.Fatal(err)
			}
			if r, err := svc.Subscribe(ctx, third, Request{}); err != nil || len(r.Body) > 0 {
				t.Fatal("账号封禁应优先生效", err)
			}
			if err := svc.DB.Model(user).Updates(map[string]any{"banned": 0, "decoy_entry": 0}).Error; err != nil {
				t.Fatal(err)
			}
			fetch(sub.Token, false)
			fetch(second.Token, false)
			fetch(third.Token, false)
			if err := svc.DB.Model(user).Update("subscription_excluded_nodes", model.StrList{"trojan:1"}).Error; err != nil {
				t.Fatal(err)
			}
			for _, target := range []*model.Subscription{sub, third, independent} {
				for _, flag := range []string{"clash", "app"} {
					var resp *Response
					var err error
					if flag == "app" {
						resp, err = svc.AppConfig(ctx, target)
					} else {
						resp, err = svc.Subscribe(ctx, target, Request{Flag: flag})
					}
					if err != nil {
						t.Fatal(err)
					}
					body := string(resp.Body)
					if strings.Contains(body, "trojan.example.com") != (target == independent) || !strings.Contains(body, "ws.example.com") {
						t.Fatalf("%s 未按账号、协议和节点 ID 排除节点", flag)
					}
				}
			}
		})
	}
}
