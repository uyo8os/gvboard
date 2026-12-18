package telegram

import (
	"context"
	"strings"
	"testing"
	"time"

	"gvboard/internal/cache"
	"gvboard/internal/model"
	"gvboard/internal/order"
	"gvboard/internal/usercenter"
)

// paidOrder 写入一笔开通中的已收款订单并触发收款回调。
func (e *env) paidOrder(t *testing.T, o *model.Order) *model.Order {
	t.Helper()
	if o.Period == "" {
		o.Type, o.Period = model.OrderTypeDeposit, order.PeriodDeposit
	}
	now := time.Now().Unix()
	o.Status, o.PaidAt = model.OrderStatusProcessing, &now
	if err := e.DB.Create(o).Error; err != nil {
		t.Fatal(err)
	}
	e.OnOrderSettled(context.Background(), o.TradeNo, order.SettlementGateway)
	e.NotifyPaidUser(context.Background(), o)
	return o
}

// open 模拟订单开通成功。
func (e *env) open(t *testing.T, o *model.Order, subID *int64) {
	t.Helper()
	if err := e.DB.Model(o).Updates(map[string]any{"status": model.OrderStatusCompleted, "subscription_id": subID}).Error; err != nil {
		t.Fatal(err)
	}
	o.Status, o.SubscriptionID = model.OrderStatusCompleted, subID
	e.OnOrderOpened(context.Background(), o)
}

// paid 收款并开通一笔订单。
func (e *env) paid(t *testing.T, o *model.Order) {
	t.Helper()
	e.open(t, e.paidOrder(t, o), nil)
}

func TestPaidAdminNotify(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		ctx := context.Background()
		admin, _ := e.user(t)
		e.DB.Model(admin).Update("is_admin", 1)
		e.bindDirect(t, admin, 2001)
		inviter, _ := e.user(t)
		buyer, sub := e.user(t)
		e.DB.Model(buyer).Update("invite_user_id", inviter.ID)
		e.bindDirect(t, buyer, 5005)
		plan := e.plan(t, 1999)
		pay := &model.Payment{UUID: "paid-notify", Payment: "EPay", Name: "支付<宝>", Config: model.JSON(`{}`)}
		if err := e.DB.Create(pay).Error; err != nil {
			t.Fatal(err)
		}
		coupon := &model.Coupon{Code: "SAVE<10>", Name: "立减", Type: 1, Value: 10, StartedAt: 1, EndedAt: 2}
		if err := e.DB.Create(coupon).Error; err != nil {
			t.Fatal(err)
		}
		expired := time.Date(2030, 1, 2, 3, 4, 5, 0, time.Local).Unix()
		e.DB.Model(sub).Update("expired_at", expired)

		// 今天已有一笔收款；待支付订单不计入今日收入
		e.paid(t, &model.Order{UserID: inviter.ID, TradeNo: "P0", TotalAmount: 1000})
		e.DB.Create(&model.Order{UserID: inviter.ID, TradeNo: "P00", TotalAmount: 777, Period: order.PeriodDeposit, Type: model.OrderTypeDeposit})
		e.api.reset()

		cb := "CB<1>"
		o := e.paidOrder(t, &model.Order{
			UserID: buyer.ID, PlanID: plan.ID, PaymentID: &pay.ID, CouponID: &coupon.ID, Type: model.OrderTypeNew, Period: order.PeriodMonth,
			TradeNo: "P1", CallbackNo: &cb, TotalAmount: 1999, Source: order.SourceClient + "Clash<Verge>",
		})
		if n := len(e.api.messages(2001)); n != 0 {
			t.Fatalf("开通前不应通知管理员，实际 %d 条", n)
		}

		e.open(t, o, &sub.ID)
		wantContains(t, e.api.last(2001),
			"💰 成功收款 19.99 元", "订 单 号: <code>P1</code>", "回调单号: <code>CB&lt;1&gt;</code>", "订单类型: 新购",
			"购买套餐: 标准&lt;套餐&gt;", "套餐周期: 月付", "支付接口: 支付&lt;宝&gt;", "支付渠道: EPay",
			"优 惠 券: <code>SAVE&lt;10&gt;</code>", "下单来源: 客户端（Clash&lt;Verge&gt;）",
			"用户邮箱: <code>"+buyer.Email+"</code>", "邀 请 人: <code>"+inviter.Email+"</code>",
			"注册日期: "+time.Unix(buyer.CreatedAt, 0).Format(time.DateTime),
			`绑定 TG: <a href="tg://user?id=5005">5005</a>`,
			"到期时间: "+time.Unix(expired, 0).Format(time.DateTime), "今日总收入: 29.99 元")
		if strings.Contains(e.api.last(2001), "⚠️") {
			t.Fatal("已开通的订单不应附带未开通提醒")
		}

		// 同一订单只通知一次
		e.OnOrderOpened(ctx, o)
		if err := e.flushPaidNotify(ctx, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if n := len(e.api.messages(2001)); n != 1 {
			t.Fatalf("同一订单应只通知一次，实际 %d 条", n)
		}
	})
}

func TestPaidAdminNotifyFallback(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		ctx := context.Background()
		admin, _ := e.user(t)
		e.DB.Model(admin).Update("is_admin", 1)
		e.bindDirect(t, admin, 2001)
		buyer, _ := e.user(t)

		// 收款超过 5 分钟仍未开通：附带提醒
		e.paidOrder(t, &model.Order{UserID: buyer.ID, TradeNo: "F1", TotalAmount: 100, Source: order.SourceWeb + "a.example.com"})
		if err := e.flushPaidNotify(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
		if n := len(e.api.messages(2001)); n != 0 {
			t.Fatalf("未超时不应补发，实际 %d 条", n)
		}
		if err := e.flushPaidNotify(ctx, time.Now().Add(paidNotifyDelay+time.Second)); err != nil {
			t.Fatal(err)
		}
		wantContains(t, e.api.last(2001), "⚠️ 该订单收款已超过 5 分钟仍未开通", "订单类型: 充值", "购买套餐: 充值",
			"下单来源: a.example.com", "邀 请 人: 无", "优 惠 券: 无", "支付渠道: -", "绑定 TG: 未绑定", "到期时间: -", "回调单号: -")

		// 开通先于记录待发送通知完成：定时任务立即补发，不带提醒
		e.api.reset()
		o := e.paidOrder(t, &model.Order{UserID: buyer.ID, TradeNo: "F2", TotalAmount: 100, Source: order.SourceTelegram})
		e.DB.Model(o).Update("status", model.OrderStatusCompleted)
		if err := e.flushPaidNotify(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
		got := e.api.last(2001)
		wantContains(t, got, "订 单 号: <code>F2</code>", "下单来源: Telegram 机器人")
		if strings.Contains(got, "⚠️") {
			t.Fatal("已开通的订单不应附带未开通提醒")
		}

		// 机器人关闭时不记录待发送通知
		e.set(t, map[string]any{"telegram_bot_enable": 0})
		e.paidOrder(t, &model.Order{UserID: buyer.ID, TradeNo: "F3", TotalAmount: 100})
		if n, _ := e.Cache.ZCard(ctx, e.Cache.KeyOf(cache.KeyPaidNotifyPending, nil)).Result(); n != 0 {
			t.Fatalf("机器人关闭时不应记录待发送通知，实际 %d 条", n)
		}
	})
}

func TestSettlementNotifications(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		ctx := context.Background()
		const group = -100012345
		e.set(t, map[string]any{"telegram_admin_chat_id": "-100012345", "telegram_topic_order": 7})
		e.Orders.OnSettled = e.OnOrderSettled
		e.Orders.OnOpened = e.OnOrderOpened
		plan := e.plan(t, 1250)
		buy := func(balance int64) (*model.User, string) {
			t.Helper()
			e.api.reset()
			u, _ := e.user(t)
			if err := e.DB.Model(u).Update("balance", balance).Error; err != nil {
				t.Fatal(err)
			}
			no, err := e.Orders.Create(ctx, u.ID, order.CreateInput{PlanID: plan.ID, Period: order.PeriodMonth, Source: order.SourceWeb + "shop.example"})
			if err != nil {
				t.Fatal(err)
			}
			return u, no
		}
		check := func(no string, fields ...string) string {
			t.Helper()
			if len(e.api.messages(group)) != 0 {
				t.Fatal("应在开通后才通知管理员")
			}
			for i := 0; i < 2; i++ {
				if err := e.Orders.Handle(ctx, no); err != nil {
					t.Fatal(err)
				}
			}
			if err := e.flushPaidNotify(ctx, time.Now().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			if got := e.api.messages(group); len(got) != 1 {
				t.Fatalf("每笔订单应仅发一次管理员通知: %v", got)
			}
			msg := e.api.last(group)
			wantContains(t, msg, no, "标准&lt;套餐&gt;", "月付")
			wantContains(t, msg, fields...)
			if strings.Contains(msg, "到期时间: -") || strings.Contains(msg, "⚠️") {
				t.Fatalf("开通后应展示真实到期时间: %s", msg)
			}
			return msg
		}
		exclude := func(msg string, fields ...string) {
			t.Helper()
			for _, field := range fields {
				if strings.Contains(msg, field) {
					t.Errorf("消息不应包含 %q: %s", field, msg)
				}
			}
		}

		buyer, no := buy(1250)
		e.bindDirect(t, buyer, 7654321)
		if _, err := e.Orders.Checkout(ctx, buyer.ID, no, order.PayInput{}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Orders.Checkout(ctx, buyer.ID, no, order.PayInput{}); err == nil {
			t.Fatal("重复结算不应成功")
		}
		msg := check(no, "余额支付 12.5 元", "今日总收入: 0 元", "下单来源: shop.example")
		exclude(msg, "成功收款", "回调单号", "支付渠道")
		if len(e.api.messages(7654321)) != 0 {
			t.Fatal("管理员通知不应发给普通用户")
		}

		// 自动续费没有后续开通任务，在续费事务提交后直接通知。
		var first model.Order
		if err := e.DB.Where("trade_no = ?", no).Take(&first).Error; err != nil || first.SubscriptionID == nil {
			t.Fatal(err)
		}
		if err := e.DB.Model(buyer).Update("balance", 1250).Error; err != nil {
			t.Fatal(err)
		}
		if err := e.DB.Model(&model.Subscription{}).Where("id = ?", *first.SubscriptionID).
			Updates(map[string]any{"auto_renewal": 1, "expired_at": time.Now().Unix() + 86400}).Error; err != nil {
			t.Fatal(err)
		}
		e.api.reset()
		for _, want := range []int{1, 0} {
			if n, failed, err := e.Orders.AutoRenew(ctx); err != nil || n != want || failed != 0 {
				t.Fatalf("自动续费: %d %d %v", n, failed, err)
			}
		}
		if len(e.api.messages(group)) != 1 {
			t.Fatal("自动续费应仅通知一次")
		}
		wantContains(t, e.api.last(group), "自动续费", "余额支付 12.5 元", "订单类型: 续费", "今日总收入: 0 元")

		// 全额优惠无需付款，不能当作佣金划转或余额支付。
		zero, _ := e.user(t)
		e.api.reset()
		if err := e.DB.Model(zero).Update("discount", 100).Error; err != nil {
			t.Fatal(err)
		}
		no, err := e.Orders.Create(ctx, zero.ID, order.CreateInput{PlanID: plan.ID, Period: order.PeriodMonth})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Orders.Checkout(ctx, zero.ID, no, order.PayInput{}); err != nil {
			t.Fatal(err)
		}
		msg = check(no, "零元订单", "优惠金额: 12.5 元")
		exclude(msg, "余额支付", "成功收款", "佣金划转")

		_, no = buy(250)
		// 先选过在线支付，管理员最终手动开通时不能显示为渠道回调。
		pay := &model.Payment{UUID: "manual-notify", Payment: "EPay", Name: "旧渠道", Config: model.JSON(`{}`)}
		if err := e.DB.Create(pay).Error; err != nil {
			t.Fatal(err)
		}
		if err := e.DB.Model(&model.Order{}).Where("trade_no = ?", no).Update("payment_id", pay.ID).Error; err != nil {
			t.Fatal(err)
		}
		if err := e.Orders.AdminPaid(ctx, no); err != nil {
			t.Fatal(err)
		}
		if changed, err := e.Orders.MarkPaid(ctx, no, "late"); err != nil || changed {
			t.Fatal("重复回调不应再次结算", err)
		}
		msg = check(no, "后台手动开通", "订单应付 10 元", "余额支付: 2.5 元")
		exclude(msg, "成功收款", "旧渠道", "EPay", "manual_operation", "下单来源", "shop.example")

		buyer, no = buy(150)
		if err := e.Orders.Cancel(ctx, buyer.ID, no); err != nil {
			t.Fatal(err)
		}
		if err := e.Orders.AdminRestore(ctx, 1, no, "CB<42>"); err != nil {
			t.Fatal(err)
		}
		if err := e.Orders.AdminRestore(ctx, 1, no, "again"); err == nil {
			t.Fatal("重复补单不应成功")
		}
		msg = check(no, "后台补单", "订单应付 11 元", "余额支付: 1.5 元", "回调单号: <code>CB&lt;42&gt;</code>")
		exclude(msg, "成功收款", "下单来源", "shop.example")

		_, no = buy(150)
		if changed, err := e.Orders.MarkPaid(ctx, no, "CB123"); err != nil || !changed {
			t.Fatal(err)
		}
		check(no, "成功收款 11 元", "余额支付: 1.5 元", "回调单号: <code>CB123</code>", "下单来源: shop.example")

		// 补单超时由定时任务抢占通知，后续开通不重复发送。
		buyer, no = buy(0)
		if err := e.Orders.Cancel(ctx, buyer.ID, no); err != nil {
			t.Fatal(err)
		}
		if err := e.Orders.AdminRestore(ctx, 1, no, ""); err != nil {
			t.Fatal(err)
		}
		if err := e.flushPaidNotify(ctx, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := e.Orders.Handle(ctx, no); err != nil || len(e.api.messages(group)) != 1 {
			t.Fatal("超时后不应重复发送", err)
		}
		wantContains(t, e.api.last(group), "⚠️", "后台补单", no)
		exclude(e.api.last(group), "manual_restore", "下单来源")
	})
}

func TestCommissionTransferNotification(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		ctx := context.Background()
		admin, _ := e.user(t)
		e.DB.Model(admin).Update("is_admin", 1)
		e.bindDirect(t, admin, 2001)
		buyer, _ := e.user(t)
		e.bindDirect(t, buyer, 5005)
		if err := e.DB.Model(buyer).Update("commission_balance", 789).Error; err != nil {
			t.Fatal(err)
		}
		users := &usercenter.Service{DB: e.DB, OnCommissionTransferred: e.OnCommissionTransferred}
		if err := users.TransferCommission(ctx, buyer.ID, 790); err == nil || len(e.api.messages(2001)) != 0 {
			t.Fatal("失败的佣金划转不应通知")
		}
		if err := users.TransferCommission(ctx, buyer.ID, 789); err != nil {
			t.Fatal(err)
		}
		if len(e.api.messages(2001)) != 1 || len(e.api.messages(5005)) != 0 {
			t.Fatal("划转成功仅通知管理员一次")
		}
		msg := e.api.last(2001)
		wantContains(t, msg, "佣金划转成功 7.89 元", "佣金划转至余额", buyer.Email, "今日总收入: 0 元")
		for _, v := range []string{"成功收款", "购买套餐", "回调单号", "到期时间", "支付接口", "下单来源"} {
			if strings.Contains(msg, v) {
				t.Fatalf("佣金划转不应显示 %s: %s", v, msg)
			}
		}
	})
}
