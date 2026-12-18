package subscription

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"gvboard/internal/model"
	"gvboard/internal/pubid"
	"gvboard/internal/util"
)

func ptr[T any](v T) *T { return &v }

func TestResetDayNil(t *testing.T) {
	now := time.Unix(1784044800, 0)
	planID := int64(1)
	future := now.Unix() + 86400*40
	cases := map[string]struct {
		sub  *model.Subscription
		plan *model.Plan
	}{
		"无套餐":    {&model.Subscription{ExpiredAt: &future}, nil},
		"一次性套餐":  {&model.Subscription{PlanID: &planID}, &model.Plan{}},
		"已到期":    {&model.Subscription{PlanID: &planID, ExpiredAt: ptr(now.Unix())}, &model.Plan{}},
		"到期为 0":  {&model.Subscription{PlanID: &planID, ExpiredAt: ptr(int64(0))}, &model.Plan{}},
		"套餐不重置":  {&model.Subscription{PlanID: &planID, ExpiredAt: &future}, &model.Plan{ResetTrafficMethod: ptr(ResetNever)}},
		"未知重置方式": {&model.Subscription{PlanID: &planID, ExpiredAt: &future}, &model.Plan{ResetTrafficMethod: ptr(9)}},
	}
	for name, c := range cases {
		if d := ResetDay(c.sub, c.plan, 0, now); d != nil {
			t.Errorf("%s 不应有重置日，实际 %d", name, *d)
		}
	}
	sub := &model.Subscription{PlanID: &planID, ExpiredAt: &future}
	if d := ResetDay(sub, &model.Plan{}, ResetNever, now); d != nil {
		t.Error("系统设置为不重置时不应有重置日")
	}
}

func TestCycleEnd(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	at := func(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, loc) }
	now := at(2026, 1, 31, 10)
	planID := int64(1)
	cases := []struct {
		name   string
		method int
		expire time.Time
		want   time.Time
	}{
		{"每月 1 日", ResetMonthFirstDay, at(2026, 6, 15, 12), at(2026, 2, 1, 0)},
		{"按到期日每月：顺延到下月最后一天", ResetExpireDay, at(2026, 6, 30, 12), at(2026, 2, 28, 0)},
		{"按到期日每月：当天 0 点已重置", ResetExpireDay, at(2026, 7, 31, 12), at(2026, 2, 28, 0)},
		{"每年 1 月 1 日", ResetYearFirstDay, at(2027, 6, 1, 0), at(2027, 1, 1, 0)},
		{"按到期日每年", ResetYearExpireDay, at(2027, 3, 5, 8), at(2026, 3, 5, 0)},
		{"不重置时为到期时间", ResetNever, at(2026, 3, 5, 8), at(2026, 3, 5, 8)},
		{"到期早于重置日", ResetMonthFirstDay, at(2026, 1, 31, 20), at(2026, 1, 31, 20)},
	}
	for _, c := range cases {
		exp := c.expire.Unix()
		sub := &model.Subscription{PlanID: &planID, ExpiredAt: &exp}
		if got := CycleEnd(sub, &model.Plan{ResetTrafficMethod: ptr(c.method)}, 0, now); !got.Equal(c.want) {
			t.Errorf("%s：期望 %s，实际 %s", c.name, c.want, got)
		}
	}
}

// 签名与原项目 PHP 一致（PHP 的 token 为 base64url("123:21a1b4…")），订阅 ID 改为订阅编号。
func TestTOTPTokenMatchesPHP(t *testing.T) {
	got := TOTPToken(123, "f0e1d2c3b4a5968778695a4b3c2d1e0f", 5, time.Unix(1794563356, 0))
	raw, err := util.Base64DecodeURLSafe(got)
	if err != nil {
		t.Fatal(err)
	}
	idStr, hash, _ := strings.Cut(string(raw), ":")
	if hash != "21a1b4041db004801ad0e8096834c3c365a983aa" {
		t.Errorf("时效 token 签名与 PHP 不一致：%s", raw)
	}
	n, _ := strconv.ParseInt(idStr, 10, 64)
	if id, ok := pubid.Decode(pubid.Subscription, n); idStr == "123" || !ok || id != 123 {
		t.Errorf("时效 token 应包含订阅编号而不是订阅 ID：%s", raw)
	}
}
