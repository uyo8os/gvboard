package telegram

import (
	"context"
	"fmt"
	"html"
	"strings"
	"testing"
	"time"

	"gvboard/internal/model"
)

const reportChat = 7101

func reportAdmin(t *testing.T, e *env) *model.User {
	t.Helper()
	admin, _ := e.user(t)
	if err := e.DB.Model(admin).Update("is_admin", 1).Error; err != nil {
		t.Fatal(err)
	}
	e.bindDirect(t, admin, reportChat)
	return admin
}

func TestReportAccess(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		admin := reportAdmin(t, e)
		for _, cmd := range e.MenuCommands("zh-CN") {
			if cmd.Command == "px" || cmd.Command == "tj" {
				t.Fatal("管理员命令不应公开")
			}
		}
		_, menu := e.shown(t, reportChat, cbMenu)
		for _, action := range []string{cbRanking, cbStats} {
			cmd := "/" + action
			if b := findButton(menu, cmd); b == nil || b.CallbackData != action {
				t.Fatalf("缺少 %s 入口", cmd)
			}
			wantContains(t, e.send(7102, "zh", cmd), "请先绑定")
			group := message(reportChat, "zh", cmd)
			group.Message.Chat = Chat{ID: -123, Type: "supergroup"}
			e.HandleUpdate(context.Background(), group)
			group = message(reportChat, "zh", cmd)
			group.Message.Chat.ID = 7103
			e.HandleUpdate(context.Background(), group)
			if len(e.api.messages(-123))+len(e.api.messages(7103)) != 0 {
				t.Fatal("报告泄露到其他会话")
			}
			_, rows := e.shown(t, reportChat, action)
			if b := findButton(rows, "刷新"); b == nil || b.CallbackData != action {
				t.Fatalf("%s 刷新错误", cmd)
			}
		}
		wantContains(t, html.UnescapeString(e.send(reportChat, "en", "/px")), "Today's top users", "Yesterday's top users", "No data")
		wantContains(t, e.send(reportChat, "en", "/tj"), "Income today: ¥0", "Income last month: ¥0")
		for _, fields := range []map[string]any{{"banned": 1}, {"is_admin": 0, "banned": 0, "is_staff": 1}, {"is_staff": 0}} {
			if err := e.DB.Model(admin).Updates(fields).Error; err != nil {
				t.Fatal(err)
			}
			_, rows := e.shown(t, reportChat, cbMenu)
			for _, action := range []string{cbRanking, cbStats} {
				if findButton(rows, "/"+action) != nil || e.send(reportChat, "zh", "/"+action) != "" {
					t.Errorf("权限错误 %v %s", fields, action)
				}
				if calls, _ := e.click(reportChat, action); len(calls) != 0 {
					t.Errorf("旧按钮可绕过权限 %v %s", fields, action)
				}
			}
		}
	})
}

func TestReportTraffic(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		admin := reportAdmin(t, e)
		if err := e.DB.Model(admin).Update("email", "a&b@example.net").Error; err != nil {
			t.Fatal(err)
		}
		today := time.Date(2028, 3, 1, 0, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
		e.now = func() time.Time { return today.Add(time.Hour) }
		var rows []model.StatUser
		add := func(uid int64, offset int, rate float64, mb int64, kind string) {
			subID := int64(len(rows) + 1)
			rows = append(rows, model.StatUser{UserID: uid, SubscriptionID: &subID, ServerRate: rate, U: mb << 19, D: mb << 19, RecordType: kind, RecordAt: today.AddDate(0, 0, offset).Unix()})
		}
		// 这些单行都比管理员的大，先截取再汇总就会漏掉第一名。
		for i := 0; i < 31; i++ {
			add(int64(100+i), 0, 1, 120, "d")
		}
		add(admin.ID, 0, 0.5, 100, "d")
		add(admin.ID, 0, 2, 75, "d")
		add(admin.ID, 0, 1, 999, "m")
		add(admin.ID, -1, 1, 9, "d")
		add(admin.ID, -2, 1, 999, "d")
		add(admin.ID, 1, 1, 999, "d")
		if err := e.DB.Create(&rows).Error; err != nil {
			t.Fatal(err)
		}
		got := e.send(reportChat, "zh", "/px@gvb_test_bot")
		wantContains(t, got, "今日用户流量排行", "1. <b>200 MB</b> · <code>a&amp;b@example.net</code>", "昨日用户流量排行", "1. <b>9 MB</b>")
		if strings.Count(got, "未知用户") != 9 || strings.Count(got, "a&amp;b") != 2 || strings.Contains(got, "999 MB") {
			t.Fatal(got)
		}
	})
}

func TestReportStatistics(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		admin := reportAdmin(t, e)
		month := time.Date(2028, 3, 1, 0, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
		day := month.AddDate(0, 0, 30)
		now := day.Add(time.Hour)
		e.now = func() time.Time { return now }
		fresh, _ := e.user(t)
		other, _ := e.user(t)
		for id, created := range map[int64]time.Time{admin.ID: month.AddDate(0, -1, 0), fresh.ID: month, other.ID: day} {
			if err := e.DB.Model(&model.User{}).Where("id = ?", id).Update("created_at", created.Unix()).Error; err != nil {
				t.Fatal(err)
			}
		}
		var orders []model.Order
		add := func(uid int64, at time.Time, amount int64, status int) {
			paid := day.Unix()
			orders = append(orders, model.Order{UserID: uid, TradeNo: fmt.Sprintf("report%d", len(orders)), TotalAmount: amount, CreatedAt: at.Unix(), PaidAt: &paid, Status: status})
		}
		add(admin.ID, month.AddDate(0, -1, -1), 9999, 3)
		add(admin.ID, month.AddDate(0, -1, 0), 500, 3)
		add(admin.ID, month.Add(-time.Second), 20, 3)
		add(fresh.ID, month, 300, 3)
		add(admin.ID, day.AddDate(0, 0, -1), 400, 4)
		add(other.ID, day, 105, 1)
		add(admin.ID, day, 600, 3)
		add(admin.ID, day, 9999, 0)
		add(admin.ID, day, 9999, 2)
		add(admin.ID, now.Add(time.Hour), 9999, 3)
		if err := e.DB.Create(&orders).Error; err != nil {
			t.Fatal(err)
		}
		got := e.send(reportChat, "zh", "/tj")
		wantContains(t, got, "今日收入：¥7.05", "昨日收入：¥4\n", "本月收入：¥14.05", "本月新增收入（本月注册用户）：¥4.05", "上月收入：¥5.2", "今日注册：1", "本月注册：2")
		now = month.Add(time.Hour)
		wantContains(t, e.send(reportChat, "zh", "/tj"), "昨日收入：¥0.2", "本月收入：¥3", "上月收入：¥5.2", "本月注册：1")
	})
}
