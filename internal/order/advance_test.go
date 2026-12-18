package order

import (
	"testing"
	"time"

	"gvboard/internal/model"
)

func TestPeriodScheduleLifecycle(t *testing.T) {
	now := time.Date(2027, 1, 31, 9, 0, 0, 0, time.Local)
	plan := &model.Plan{ID: 7, TransferEnable: 2}
	exp := now.Add(3 * time.Hour).Unix()
	sc := model.TrafficSchedule{ResetAnchor: exp + 43200, ResetAt: exp, ResetOffset: 43200, ResetPlanID: 7}
	original := model.Subscription{ExpiredAt: &exp, PlanID: &plan.ID, TrafficSchedule: sc, U: 100}
	renew := model.Order{Type: model.OrderTypeRenew, Period: PeriodMonth}
	sub := original
	buyByPeriod(&sub, &renew, plan, now, 0)
	if sub.U != 0 || sub.ResetAt != time.Date(2027, 2, 28, 12, 0, 0, 0, time.Local).Unix() || sub.ResetOffset != 43200 {
		t.Fatalf("到期日续费后原边界不能再次清零: %+v", sub)
	}
	sub = original
	sub.ExpiredAt = ptr(now.AddDate(0, 5, 0).Unix())
	immediate := renew
	immediate.Immediate = 1
	at := time.Unix(exp, 0).In(time.Local)
	want := expireAfter(immediate.Period, sub.ExpiredAt, at.Unix())
	buyByPeriod(&sub, &immediate, plan, at, 0)
	if *sub.ExpiredAt != *want || sub.ResetAt <= exp || sub.U != 0 {
		t.Fatalf("已到重置点立即生效不应扣除整周期: %+v", sub)
	}
	for _, earlier := range []time.Time{now.AddDate(0, 0, -1), now.AddDate(-1, 0, 0)} {
		sub = original
		buyByPeriod(&sub, &renew, plan, earlier, 0)
		if sub.U != 100 || sub.TrafficSchedule != sc {
			t.Fatal("正常续费改变了排期或用量")
		}
	}
	for _, kind := range []int{model.OrderTypeNew, model.OrderTypeUpgrade} {
		sub = original
		buyByPeriod(&sub, &model.Order{Type: kind, Period: PeriodMonth}, plan, now, 0)
		if sub.TrafficSchedule != (model.TrafficSchedule{}) {
			t.Fatal("新购或换购遗留排期")
		}
	}
	sub = original
	buyByPeriod(&sub, &renew, plan, now.Add(4*time.Hour), 0)
	if sub.ResetAnchor != 0 || sub.U != 0 {
		t.Fatal("已过期后续费遗留排期")
	}
	sub = original
	buyByPeriod(&sub, &renew, plan, now, 1)
	if sub.ResetAnchor != 0 {
		t.Fatal("规则切换后沿用旧排期")
	}
}
