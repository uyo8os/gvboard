package subscription

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"gvboard/internal/model"
	"gvboard/internal/testutil"
)

func TestAdvanceCalendar(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04:05", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	cases := []struct {
		name                    string
		method                  int
		now, start, end, expiry string
	}{
		{"月首31天", 0, "2026-12-31 12:00:00", "2027-01-01 00:00:00", "2027-02-01 00:00:00", "2027-06-15 00:00:00"},
		{"月首30天", 0, "2026-10-30 12:03:04", "2026-11-01 00:00:00", "2026-12-01 00:00:00", "2027-06-15 00:00:00"},
		{"到期日与月首不同", 1, "2026-10-30 12:03:04", "2026-11-15 00:00:00", "2026-12-15 00:00:00", "2027-06-15 00:00:00"},
		{"按到期日30天", 1, "2026-11-05 00:00:00", "2026-11-06 00:00:00", "2026-12-06 00:00:00", "2027-04-06 07:00:00"},
		{"按到期日31天", 1, "2026-12-05 12:00:00", "2026-12-06 00:00:00", "2027-01-06 00:00:00", "2027-04-06 07:00:00"},
		{"平年二月", 1, "2027-01-30 00:00:00", "2027-01-31 00:00:00", "2027-02-28 00:00:00", "2027-07-31 00:00:00"},
		{"闰年二月", 1, "2028-01-30 12:00:00", "2028-01-31 00:00:00", "2028-02-29 00:00:00", "2028-07-31 00:00:00"},
		{"自然年366天", 3, "2027-12-31 12:00:00", "2028-01-01 00:00:00", "2029-01-01 00:00:00", "2029-02-01 00:00:00"},
		{"周年回到闰日", 4, "2027-02-27 12:00:00", "2027-02-28 00:00:00", "2028-02-29 00:00:00", "2032-02-29 10:00:00"},
		{"恰好完整", 0, "2027-01-28 13:45:07", "2027-02-01 00:00:00", "2027-03-01 00:00:00", "2027-03-01 00:00:00"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now, start, end, exp := at(tc.now), at(tc.start), at(tc.end), at(tc.expiry)
			sub := &model.Subscription{PlanID: ptr(int64(7)), ExpiredAt: ptr(exp.Unix())}
			plan := &model.Plan{ID: 7, ResetTrafficMethod: ptr(tc.method)}
			for _, p := range []*model.Plan{plan, {ID: 7}} {
				got := NextResetAt(sub, p, int64(tc.method), now)
				if got == nil || *got != start.Unix() {
					t.Fatalf("unexpected reset: %v", got)
				}
			}
			sc, delta, err := AdvanceSchedule(sub, plan, ResetNever, now)
			if err != nil || delta != start.Unix()-now.Unix() || sc.ResetAt-now.Unix() != end.Unix()-start.Unix() {
				t.Fatalf("wrong advance: %+v delta=%d %v", sc, delta, err)
			}
			sub.TrafficSchedule = sc
			*sub.ExpiredAt -= delta
			if DailyDue(sub, tc.method, start) {
				t.Fatal("old calendar remained active")
			}
			next := NextResetAt(sub, plan, 0, now)
			if end.Equal(exp) {
				if next != nil {
					t.Fatal("extra reset on expiry")
				}
			} else if next == nil || *next != end.Unix()-delta {
				t.Fatal("incorrect translated time")
			}
			if tc.name == "平年二月" {
				MovePast(&sub.TrafficSchedule, time.Unix(sc.ResetAt, 0).In(loc))
				if sub.ResetAt != at("2027-03-30 00:00:00").Unix() {
					t.Fatal("lost day 31 anchor")
				}
			}
			if tc.name == "月首31天" {
				nextSc, extra, e := AdvanceSchedule(sub, plan, 0, now.Add(24*time.Hour))
				if e != nil || extra != 30*86400 || nextSc.ResetOffset != delta+extra || nextSc.ResetAt != at("2027-01-29 12:00:00").Unix() {
					t.Fatalf("second advance: %+v %v", nextSc, e)
				}
			}
		})
	}
}

func TestAdvanceGuards(t *testing.T) {
	now := time.Date(2027, 1, 30, 12, 0, 0, 0, time.UTC)
	exp := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC).Unix() - 1
	sub := &model.Subscription{PlanID: ptr(int64(1)), ExpiredAt: &exp}
	p := &model.Plan{ID: 1}
	if _, _, err := AdvanceSchedule(sub, p, 0, now); !errors.Is(err, errNotEnoughTime) {
		t.Fatal("short by one second", err)
	}
	exp += 100 * 86400
	sub.TrafficSchedule = model.TrafficSchedule{ResetPlanID: 1, ResetAnchor: exp, ResetAt: now.Unix(), ResetMethod: 1}
	if _, _, err := AdvanceSchedule(sub, p, 1, now); !errors.Is(err, errScheduleChanged) {
		t.Fatal("due cursor", err)
	}
	sub.ResetAt = exp - 25*86400
	if NextResetAt(sub, p, 1, now) != nil {
		t.Fatal("short tail received an extra reset")
	}
	if Personal(sub, 0) {
		t.Fatal("schedule survived rule change")
	}
	*sub.PlanID = 2
	if Personal(sub, 1) {
		t.Fatal("schedule survived plan change")
	}
	b, _ := json.Marshal(sub)
	if strings.Contains(string(b), "traffic_reset") || strings.Contains(string(b), "ResetAnchor") {
		t.Fatal(string(b))
	}
}

func TestAdvanceCAS(t *testing.T) {
	for _, driver := range testutil.Drivers() {
		t.Run(driver, func(t *testing.T) {
			s := newService(t, driver)
			ctx := context.Background()
			u, sub := createUser(t, s.DB, "advance@example.com")
			set(t, s, map[string]any{"allow_new_period": 1})
			plan := model.Plan{Name: "月付", GroupID: 1, TransferEnable: 1, ResetTrafficMethod: ptr(0)}
			if err := s.DB.Create(&plan).Error; err != nil {
				t.Fatal(err)
			}
			now := time.Date(2027, 1, 31, 12, 0, 0, 0, time.Local)
			exp := time.Date(2027, 7, 1, 0, 0, 0, 0, time.Local).Unix()
			if err := s.DB.Model(sub).Updates(map[string]any{"plan_id": plan.ID, "transfer_enable": 110, "bonus_traffic": 10, "u": 110, "expired_at": exp}).Error; err != nil {
				t.Fatal(err)
			}
			var stale model.Subscription
			s.DB.Take(&stale, sub.ID)
			ready, release := make(chan bool, 2), make(chan struct{})
			s.Now = func() time.Time { ready <- true; <-release; return now }
			result := make(chan error, 2)
			for range 2 {
				go func() { result <- s.NewPeriod(ctx, u.ID, sub.ID) }()
			}
			for range 2 {
				select {
				case <-ready:
				case <-time.After(5 * time.Second):
					close(release)
					t.Fatal("snapshot timeout")
				}
			}
			close(release)
			a, b := <-result, <-result
			if a == nil {
				a, b = b, a
			}
			if !errors.Is(a, errScheduleChanged) || b != nil {
				t.Fatalf("double click: %v / %v", a, b)
			}
			s.Now = func() time.Time { return now }
			var logs []model.TrafficAdvanceLog
			s.DB.Find(&logs)
			if len(logs) != 1 || logs[0].DeductSeconds != 43200 || logs[0].NewExpiredAt != exp-43200 || logs[0].Email != u.Email || logs[0].SubscriptionName != plan.Name {
				t.Fatal(logs)
			}
			var got model.Subscription
			s.DB.Take(&got, sub.ID)
			if got.TransferEnable != 100 || got.BonusTraffic != 0 || got.U != 0 || got.ResetOffset != 43200 {
				t.Fatal(got)
			}
			if r := Snapshot(s.DB, &stale).UpdateColumn("u", 999); r.Error != nil || r.RowsAffected != 0 {
				t.Fatal("stale reset applied", r.Error)
			}
			if err := s.DB.Model(sub).Update("u", 100).Error; err != nil {
				t.Fatal(err)
			}
			if err := s.DB.Migrator().DropTable(&model.TrafficAdvanceLog{}); err != nil {
				t.Fatal(err)
			}
			if err := s.NewPeriod(ctx, u.ID, sub.ID); err == nil {
				t.Fatal("expected log failure")
			}
			var after model.Subscription
			s.DB.Take(&after, sub.ID)
			if after.U != 100 || *after.ExpiredAt != *got.ExpiredAt || after.TrafficSchedule != got.TrafficSchedule {
				t.Fatal("log failure did not roll back")
			}
		})
	}
}
