package nodeapi

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gvboard/internal/model"
	"gvboard/internal/scheduler"
)

type speedDetail struct {
	Node string  `json:"node"`
	Name string  `json:"name"`
	Rate float64 `json:"rate"`
	U    int64   `json:"u"`
	D    int64   `json:"d"`
	Used int64   `json:"used"`
}

type speedAlert struct {
	name   string
	record model.DynamicSpeedRecord
}

func speedNode(typ string, id int64) string { return fmt.Sprintf("%s:%d", typ, id) }

func addBytes(a, b int64) int64 {
	if b > math.MaxInt64-a {
		return math.MaxInt64
	}
	return a + b
}

// 与 Record 一致，先分方向乘倍率截断，再相加。相同节点改变倍率后分别列出。
func addSpeedTraffic(rec *model.DynamicSpeedRecord, key string, t statTask, v [2]int64) error {
	var details []speedDetail
	if len(rec.Details) > 0 {
		if err := json.Unmarshal(rec.Details, &details); err != nil {
			return err
		}
	}
	i := slices.IndexFunc(details, func(d speedDetail) bool { return d.Node == key && d.Rate == t.Rate })
	if i < 0 {
		i = len(details)
		details = append(details, speedDetail{Node: key, Name: t.NodeName, Rate: t.Rate})
	}
	weighted := func(n int64) int64 {
		x := float64(n) * t.Rate
		if x >= math.MaxInt64 {
			return math.MaxInt64
		}
		return int64(x)
	}
	used := addBytes(weighted(v[0]), weighted(v[1]))
	d := &details[i]
	d.U = addBytes(d.U, v[0])
	d.D = addBytes(d.D, v[1])
	d.Used = addBytes(d.Used, used)
	rec.Used = addBytes(rec.Used, used)
	raw, err := json.Marshal(details)
	rec.Details = raw
	return err
}

// 使用流量统计已有的事务与重试机制，按上报时间归属窗口。旧队列任务没有精确时间，不能拿来触发新规则。
func (s *Service) recordSpeed(tx *gorm.DB, t statTask, ids []int64, owners map[int64]trafficOwner) ([]speedAlert, error) {
	if t.ReportedAt == 0 || t.Rate <= 0 || math.IsNaN(t.Rate) || math.IsInf(t.Rate, 0) {
		return nil, nil
	}
	var rules []model.DynamicSpeedRule
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("enabled = 1 AND since <= ?", t.ReportedAt).Order("id").Find(&rules).Error; err != nil {
		return nil, err
	}
	key := speedNode(t.ServerType, t.ServerID)
	now := s.now()
	at := time.Unix(0, t.ReportedAt).In(now.Location())
	var alerts []speedAlert
	for _, rule := range rules {
		if !slices.Contains(rule.Nodes, key) {
			continue
		}
		end := at.Unix() + rule.Period
		if rule.Daily == 1 {
			end = time.Date(at.Year(), at.Month(), at.Day()+1, 0, 0, 0, 0, at.Location()).Unix()
		}
		if end <= now.Unix() {
			continue
		}
		for chunk := range slices.Chunk(ids, statChunk) {
			filtered := make([]int64, 0, len(chunk))
			for _, id := range chunk {
				sub, ok := owners[id]
				v := t.Data[id]
				if !ok || sub.SpeedSince > t.ReportedAt || sub.GroupID == nil || !t.Groups.Contains(*sub.GroupID) || v[0] < 0 || v[1] < 0 || v == [2]int64{} {
					continue
				}
				if len(rule.PlanIDs) > 0 && (sub.PlanID == nil || !rule.PlanIDs.Contains(*sub.PlanID)) {
					continue
				}
				filtered = append(filtered, id)
			}
			if len(filtered) == 0 {
				continue
			}
			var rows []model.DynamicSpeedRecord
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("rule_id = ? AND subscription_id IN ? AND slot = 1", rule.ID, filtered).Find(&rows).Error; err != nil {
				return nil, err
			}
			latest := map[int64]model.DynamicSpeedRecord{}
			for _, r := range rows {
				latest[r.SubscriptionID] = r
			}
			var save []model.DynamicSpeedRecord
			var archive []int64
			for _, id := range filtered {
				sub := owners[id]
				var plan int64
				if sub.PlanID != nil {
					plan = *sub.PlanID
				}
				r := latest[id]
				if r.TriggeredAt > 0 {
					if r.PlanSince == sub.SpeedSince && r.PlanID == plan && r.UserID == sub.UserID && r.ReleaseAt > at.Unix() {
						continue
					}
					if changedAt := sub.SpeedSince / 1e9; changedAt > 0 && r.PlanSince != sub.SpeedSince && r.ReleaseAt > changedAt {
						if err := tx.Model(&r).Updates(map[string]any{"release_at": changedAt, "reason": "plan"}).Error; err != nil {
							return nil, err
						}
					}
					archive = append(archive, r.ID)
					r = model.DynamicSpeedRecord{}
				}
				if r.ID == 0 || r.WindowEnd <= at.Unix() || r.PlanSince != sub.SpeedSince || r.PlanID != plan || r.UserID != sub.UserID {
					slot := 1
					r = model.DynamicSpeedRecord{
						ID: r.ID, RuleID: rule.ID, UserID: sub.UserID, SubscriptionID: id,
						PlanID: plan, PlanSince: sub.SpeedSince, Slot: &slot,
						WindowEnd: end, CreatedAt: at.Unix(), Speed: rule.Speed,
					}
				}
				if at.Unix() < r.CreatedAt || now.Unix() >= r.WindowEnd {
					continue
				}
				if err := addSpeedTraffic(&r, key, t, t.Data[id]); err != nil {
					return nil, err
				}
				r.UpdatedAt = now.Unix()
				if r.Used >= rule.Threshold {
					r.TriggeredAt = now.Unix()
					r.ReleaseAt = r.TriggeredAt + rule.Duration
					if rule.Daily == 1 {
						r.ReleaseAt = r.WindowEnd
					}
					r.Reason = "auto"
					alerts = append(alerts, speedAlert{rule.Name, r})
				}
				save = append(save, r)
			}
			if len(archive) > 0 {
				if err := tx.Model(&model.DynamicSpeedRecord{}).Where("id IN ?", archive).Update("slot", nil).Error; err != nil {
					return nil, err
				}
			}
			if len(save) > 0 {
				conflict := clause.OnConflict{
					Columns: []clause.Column{{Name: "rule_id"}, {Name: "subscription_id"}, {Name: "slot"}},
					DoUpdates: clause.AssignmentColumns([]string{
						"user_id", "plan_id", "plan_since", "window_end", "used", "details", "speed",
						"triggered_at", "release_at", "reason", "created_at", "updated_at",
					}),
				}
				if err := tx.Clauses(conflict).Create(&save).Error; err != nil {
					return nil, err
				}
			}
		}
	}
	return alerts, nil
}

// 只覆盖当前节点返回的副本，不修改订阅或套餐。到期即失效，无需等待定时任务。
func (s *Service) nodeUsers(ctx context.Context, typ string, id int64, groups model.IntList, uni bool) ([]User, error) {
	users, err := s.Users(ctx, groups)
	if err != nil || len(users) == 0 {
		return users, err
	}
	key := speedNode(typ, id)
	db := s.DB.WithContext(ctx)
	var rules []model.DynamicSpeedRule
	if err := db.Where("enabled = 1").Find(&rules).Error; err != nil {
		return nil, err
	}
	selected := map[int64]bool{}
	var ids []int64
	for _, r := range rules {
		if slices.Contains(r.Nodes, key) {
			ids = append(ids, r.ID)
			selected[r.ID] = r.Kick == 1
		}
	}
	if len(ids) == 0 {
		return users, nil
	}
	now := s.now().Unix()
	var active []model.DynamicSpeedRecord
	if err := db.Table("v2_dynamic_speed_record AS r").Select("r.id,r.subscription_id,r.rule_id,r.speed,r.triggered_at").
		Joins("JOIN v2_subscription AS s ON s.id=r.subscription_id AND s.user_id=r.user_id AND COALESCE(s.plan_id,0)=r.plan_id AND s.dynamic_speed_since=r.plan_since").
		Where("r.rule_id IN ? AND r.slot=1 AND r.release_at > ?", ids, now).Scan(&active).Error; err != nil {
		return nil, err
	}
	if len(active) == 0 {
		return users, nil
	}
	byID := make(map[int64]*User, len(users))
	for i := range users {
		byID[users[i].ID] = &users[i]
	}
	pipe := s.Cache.Pipeline()
	kicks := map[*redis.BoolCmd]*User{}
	for _, a := range active {
		u := byID[a.SubscriptionID]
		if u == nil {
			continue
		}
		if u.SpeedLimit == nil || *u.SpeedLimit <= 0 || a.Speed < *u.SpeedLimit {
			u.SpeedLimit = &a.Speed
		}
		if uni && selected[a.RuleID] && a.TriggeredAt+300 > now {
			k := s.Cache.Key(fmt.Sprintf("dynamic_speed:kick:%s:%d", key, a.ID))
			kicks[pipe.SetNX(ctx, k, 1, 5*time.Minute)] = u
		}
	}
	if len(kicks) > 0 {
		if _, err := pipe.Exec(ctx); err != nil {
			s.log().Warn("动态限速断连标记失败", zap.Error(err))
		}
		for cmd, u := range kicks {
			if cmd.Val() {
				u.Kick = true
			}
		}
	}
	return users, nil
}

// 清理仅涉及过期窗口和七天前解除的历史，不参与限速生效判断。
func (s *Service) SpeedCleanupJob() scheduler.Job {
	return scheduler.Job{Name: "dynamic_speed_cleanup", Spec: "17 3 * * *", NoOverlap: true, Run: func(ctx context.Context) error {
		now := s.now()
		cutoff := now.AddDate(0, 0, -7)
		return s.DB.WithContext(ctx).
			Where("(triggered_at = 0 AND window_end <= ?) OR (triggered_at > 0 AND release_at <= ?)", now.Unix(), cutoff.Unix()).
			Or(`EXISTS (SELECT 1 FROM v2_subscription AS s
 WHERE s.id=v2_dynamic_speed_record.subscription_id
 AND s.dynamic_speed_since>v2_dynamic_speed_record.plan_since
 AND s.dynamic_speed_since<=?)`, cutoff.UnixNano()).
			Delete(&model.DynamicSpeedRecord{}).Error
	}}
}
