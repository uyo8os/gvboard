package nodeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vmihailenco/msgpack/v5"
	"go.uber.org/zap"

	"gvboard/internal/adminuser"
	"gvboard/internal/config"
	"gvboard/internal/httpx"
	"gvboard/internal/model"
	"gvboard/internal/server"
	"gvboard/internal/testutil"
)

func TestDynamicSpeed(t *testing.T) {
	for _, driver := range testutil.Drivers() {
		t.Run(driver, func(t *testing.T) {
			ctx := context.Background()
			e := newEnv(t, driver)
			const secure = "speedadmin123456789"
			e.set(t, map[string]any{"secure_path": secure})
			owner, sub := e.user(t, "speed@x.com", func(s *model.Subscription) { s.SpeedLimit = i64p(15) })
			extra := e.sub(t, owner.ID, nil)
			admin, _ := e.user(t, "admin@x.com", nil)
			e.DB.Model(admin).Update("is_admin", 1)
			tok, _ := e.auth.Issue(ctx, admin.ID, "", "")
			normal, _ := e.auth.Issue(ctx, owner.ID, "", "")
			a := &model.ServerVless{ServerBase: baseNode("A", 1), Network: "tcp"}
			b := &model.ServerVless{ServerBase: baseNode("B", 1), Network: "tcp"}
			b.Rate = "0.5"
			e.createNode(t, a)
			e.createNode(t, b)
			router, err := server.NewRouter(&config.Config{Server: config.ServerConfig{Mode: config.ModeAll}, API: config.APIConfig{Prefix: "/api/t1"}}, zap.NewNop())
			if err != nil {
				t.Fatal(err)
			}
			router.Mount(&Module{Svc: e.Service, Auth: e.auth})
			call := func(method, path string, body any, want int) json.RawMessage {
				t.Helper()
				data, _ := json.Marshal(body)
				req := httptest.NewRequest(method, "/api/t1/"+secure+"/dynamic-speed"+path, bytes.NewReader(data))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", tok)
				rec := httptest.NewRecorder()
				router.Engine.ServeHTTP(rec, req)
				if rec.Code != want {
					t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body.String())
				}
				var out struct {
					Data json.RawMessage `json:"data"`
				}
				json.Unmarshal(rec.Body.Bytes(), &out)
				return out.Data
			}
			original := tok
			tok = normal
			call("GET", "", nil, 404)
			tok = original
			rule := model.DynamicSpeedRule{Name: "跨节点", Nodes: model.StrList{"vless:999999"}, Period: 60, Threshold: 200, Speed: 10, Duration: 120, Kick: 1}
			call("POST", "", rule, 422)
			rule.Nodes = model.StrList{speedNode("vless", a.ID), speedNode("vless", b.ID)}
			if err := json.Unmarshal(call("POST", "", rule, 200), &rule); err != nil {
				t.Fatal(err)
			}
			path := fmt.Sprintf("/%d", rule.ID)
			var alerts int
			e.OnSpeedLimit = func(context.Context, string, model.DynamicSpeedRecord) { alerts++ }
			record := func(srv *model.ServerVless, data Traffic) {
				t.Helper()
				if err := e.Record(ctx, "vless", srv, data); err != nil {
					t.Fatal(err)
				}
			}
			check := func(typ string, nodeID, subID, want int64, kick bool) {
				t.Helper()
				list, err := e.nodeUsers(ctx, typ, nodeID, model.IntList{1}, true)
				if err != nil {
					t.Fatal(err)
				}
				for _, u := range list {
					if u.ID == subID {
						var got int64
						if u.SpeedLimit != nil {
							got = *u.SpeedLimit
						}
						if got != want || u.Kick != kick {
							t.Fatalf("sub %d got speed=%d kick=%v, want %d %v", subID, got, u.Kick, want, kick)
						}
						return
					}
				}
				t.Fatal("missing user")
			}
			record(a, Traffic{sub.ID: {100, 0}, extra.ID: {1, 0}})
			check("vless", a.ID, sub.ID, 15, false)
			record(b, Traffic{sub.ID: {0, 100}})
			if alerts != 1 {
				t.Fatal("threshold", alerts)
			}
			check("vmess", a.ID, sub.ID, 15, false)
			check("vless", a.ID, sub.ID, 10, true)
			check("vless", a.ID, sub.ID, 10, false)
			check("vless", a.ID, extra.ID, 0, false)
			req := httptest.NewRequest("GET", fmt.Sprintf("/api/v1/server/UniProxy/user?token=%s&node_type=vless&node_id=%d", token, b.ID), nil)
			req.Header.Set("X-Response-Format", "msgpack")
			rec := httptest.NewRecorder()
			router.Engine.ServeHTTP(rec, req)
			var wire struct {
				Users []User `msgpack:"users"`
			}
			if err := msgpack.Unmarshal(rec.Body.Bytes(), &wire); err != nil || len(wire.Users) == 0 || !wire.Users[0].Kick || *wire.Users[0].SpeedLimit != 10 {
				t.Fatal("msgpack", err, wire)
			}
			check("vless", b.ID, sub.ID, 10, false)
			record(a, Traffic{sub.ID: {500, 0}})
			var page struct {
				Total int
				List  []model.DynamicSpeedRecord
			}
			data := call("GET", path+"/records?email=speed", nil, 200)
			if err := json.Unmarshal(data, &page); err != nil || page.Total != 1 || page.List[0].Used != 200 || !bytes.Contains(data, []byte(owner.Email)) || alerts != 1 {
				t.Fatalf("records %s %v", data, err)
			}
			var details []speedDetail
			if err := json.Unmarshal(page.List[0].Details, &details); err != nil || len(details) != 2 || details[0].Used != 150 || details[1].Used != 50 {
				t.Fatal(details, err)
			}
			release := fmt.Sprintf("%s/release/%d", path, page.List[0].ID)
			call("POST", release, nil, 200)
			call("POST", release, nil, 404)
			check("vless", a.ID, sub.ID, 15, false)
			record(a, Traffic{sub.ID: {150, 0}})
			call("POST", path+"/clear", nil, 200)
			check("vless", a.ID, sub.ID, 10, true)
			e.now = e.now.Add(120 * time.Second)
			check("vless", a.ID, sub.ID, 15, false)
			history := call("GET", path+"/records?history=1", nil, 200)
			if !bytes.Contains(history, []byte(`"reason":"auto"`)) {
				t.Fatalf("expired: %s", history)
			}
			record(a, Traffic{sub.ID: {100, 0}})
			e.now = e.now.Add(time.Minute)
			record(a, Traffic{sub.ID: {50, 0}})
			check("vless", a.ID, sub.ID, 15, false)
			rule.Daily = 1
			rule.Kick = 0
			rule.Speed = 25
			call("PUT", path, rule, 200)
			record(a, Traffic{sub.ID: {200, 0}})
			check("vless", a.ID, sub.ID, 15, false)
			other := rule
			other.Name = "更严格"
			other.Speed = 4
			plan := model.Plan{Name: "套餐", GroupID: 1, TransferEnable: 10}
			if err := e.DB.Create(&plan).Error; err != nil {
				t.Fatal(err)
			}
			other.PlanIDs = model.IntList{plan.ID}
			if err := json.Unmarshal(call("POST", "", other, 200), &other); err != nil {
				t.Fatal(err)
			}
			otherPath := fmt.Sprintf("/%d", other.ID)
			e.DB.Model(extra).Update("plan_id", plan.ID)
			record(a, Traffic{sub.ID: {200, 0}, extra.ID: {200, 0}})
			check("vless", a.ID, sub.ID, 15, false)
			check("vless", a.ID, extra.ID, 4, false)
			call("POST", otherPath+"/toggle", map[string]int{"enabled": 0}, 200)
			check("vless", a.ID, extra.ID, 25, false)
			call("POST", otherPath+"/toggle", map[string]int{"enabled": 1}, 200)
			check("vless", a.ID, extra.ID, 25, false)
			record(a, Traffic{extra.ID: {200, 0}})
			check("vless", a.ID, extra.ID, 4, false)
			e.now = e.now.Add(time.Second)
			if err := e.DB.Model(extra).Updates(map[string]any{"plan_id": nil, "dynamic_speed_since": e.now.UnixNano()}).Error; err != nil {
				t.Fatal(err)
			}
			if data := call("GET", otherPath+"/records?history=1", nil, 200); !bytes.Contains(data, []byte(`"reason":"plan"`)) {
				t.Fatalf("missing plan change %s", data)
			}
			call("POST", otherPath+"/clear", nil, 200)
			if data := call("GET", otherPath+"/records?history=1", nil, 200); !bytes.Contains(data, []byte(`"total":0`)) {
				t.Fatalf("stale history %s", data)
			}
			check("vless", a.ID, extra.ID, 0, false)
			before := e.now
			e.now = time.Date(before.Year(), before.Month(), before.Day()+1, 0, 0, 0, 0, before.Location())
			if err := e.Stat(ctx, statTask{ReportedAt: before.UnixNano(), RecordAt: before.Unix(), Groups: model.IntList{1}, Rate: 1, ServerType: "vless", ServerID: a.ID, Data: Traffic{extra.ID: {1000, 0}}}); err != nil {
				t.Fatal(err)
			}
			check("vless", a.ID, extra.ID, 0, false)
			record(a, Traffic{extra.ID: {200, 0}})
			check("vless", a.ID, extra.ID, 25, false)
			call("DELETE", path, nil, 200)
			check("vless", a.ID, extra.ID, 0, false)
			if got := e.reload(t, sub); got.SpeedLimit == nil || *got.SpeedLimit != 15 {
				t.Fatal("changed original limit")
			}
		})
	}
}

func TestDynamicSpeedConcurrent(t *testing.T) {
	for _, driver := range testutil.Drivers() {
		t.Run(driver, func(t *testing.T) {
			ctx := context.Background()
			e := newEnv(t, driver)
			plans := []model.Plan{{Name: "A", GroupID: 1, TransferEnable: 10}, {Name: "B", GroupID: 1, TransferEnable: 10}}
			if err := e.DB.Create(&plans).Error; err != nil {
				t.Fatal(err)
			}
			_, sub := e.user(t, "concurrent@example.com", func(sub *model.Subscription) { sub.PlanID = &plans[0].ID })
			a := &model.ServerVless{ServerBase: baseNode("A", 1), Network: "tcp"}
			e.createNode(t, a)
			rule := model.DynamicSpeedRule{Name: "并发", Enabled: 1, Nodes: model.StrList{speedNode("vless", a.ID)}, Period: 3600, Threshold: 180, Speed: 9, Duration: 60, Since: e.now.UnixNano()}
			if err := e.DB.Create(&rule).Error; err != nil {
				t.Fatal(err)
			}
			var alerts atomic.Int32
			e.OnSpeedLimit = func(context.Context, string, model.DynamicSpeedRecord) { alerts.Add(1) }
			task := statTask{ReportedAt: e.now.UnixNano(), RecordAt: e.today(), ServerType: "vless", ServerID: a.ID, Rate: 1.5, NodeName: "A", Groups: model.IntList{1}, Data: Traffic{sub.ID: {10, 10}}}
			results := make(chan error, 6)
			for range 6 {
				go func() { results <- e.Stat(ctx, task) }()
			}
			for range 6 {
				if err := <-results; err != nil {
					t.Fatal(err)
				}
			}
			latest := func() model.DynamicSpeedRecord {
				t.Helper()
				var records []model.DynamicSpeedRecord
				if err := e.DB.Where("slot=1").Find(&records).Error; err != nil || len(records) != 1 {
					t.Fatal(err, records)
				}
				return records[0]
			}
			old := latest()
			if old.Used != 180 || old.TriggeredAt == 0 || alerts.Load() != 1 {
				t.Fatal(old, alerts.Load())
			}
			// 套餐切回原值，延迟到达的旧上报仍然不能让旧窗口生效。
			admin := adminuser.Service{DB: e.DB, Now: e.Now}
			for _, plan := range []int64{plans[1].ID, plans[0].ID} {
				e.now = e.now.Add(time.Second)
				if err := admin.UpdateSub(ctx, sub.ID, adminuser.SubInput{PlanID: httpx.Some(plan)}); err != nil {
					t.Fatal(err)
				}
			}
			if err := e.Stat(ctx, task); err != nil {
				t.Fatal(err)
			}
			users, err := e.nodeUsers(ctx, "vless", a.ID, task.Groups, true)
			if err != nil || len(users) != 1 || users[0].SpeedLimit != nil || latest().ID != old.ID {
				t.Fatal(users, err)
			}
			task.ReportedAt = e.now.UnixNano()
			if err := e.Stat(ctx, task); err != nil {
				t.Fatal(err)
			}
			if r := latest(); r.Used != 30 || r.TriggeredAt != 0 || alerts.Load() != 1 {
				t.Fatal(r)
			}
			// 此后不再产生流量，也应按套餐变更的时间清理已失效的长期窗口。
			if err := e.DB.Model(&model.DynamicSpeedRecord{}).Where("slot=1").Update("window_end", e.now.AddDate(0, 0, 30).Unix()).Error; err != nil {
				t.Fatal(err)
			}
			e.now = e.now.Add(time.Second)
			if err := admin.UpdateSub(ctx, sub.ID, adminuser.SubInput{PlanID: httpx.Some(plans[1].ID)}); err != nil {
				t.Fatal(err)
			}
			e.now = e.now.AddDate(0, 0, 8)
			if err := e.SpeedCleanupJob().Run(ctx); err != nil {
				t.Fatal(err)
			}
			var n int64
			if err := e.DB.Model(&model.DynamicSpeedRecord{}).Count(&n).Error; err != nil || n != 0 {
				t.Fatal(n, err)
			}
		})
	}
}
