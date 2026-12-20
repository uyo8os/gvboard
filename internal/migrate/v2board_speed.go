package migrate

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	"gorm.io/gorm"

	"gvboard/internal/model"
)

// fix 的限速规则使用 [{type,id}]，时长以秒存储。旧版可缺少套餐、每日模式及断连开关。
type fixSpeedRule struct {
	ID, Threshold, SpeedLimit, TriggerPeriod, Period, LimitDuration       int64
	Enable, DailyEnabled, PlanLimitEnabled, DisconnectExistingConnections int
	Name, NodeIDs, PlanIDs                                                string
	CreatedAt, UpdatedAt                                                  int64
}

type fixNode struct {
	Type string
	ID   json.Number
}

func (n fixNode) key() (string, error) {
	id, err := n.ID.Int64()
	if err != nil || id <= 0 || n.Type == "" {
		return "", fmt.Errorf("节点类型或 ID 无效")
	}
	return fmt.Sprintf("%s:%d", n.Type, id), nil
}

func (old fixSpeedRule) convert() (model.DynamicSpeedRule, error) {
	r := model.DynamicSpeedRule{
		ID: old.ID, Name: old.Name, Enabled: old.Enable, Daily: old.DailyEnabled,
		Period: old.TriggerPeriod, Duration: old.LimitDuration, Kick: old.DisconnectExistingConnections,
		Threshold: old.Threshold, Speed: old.SpeedLimit, CreatedAt: old.CreatedAt, UpdatedAt: old.UpdatedAt,
		Since: time.Unix(old.UpdatedAt, 0).UnixNano(),
	}
	if r.Period == 0 {
		r.Period = old.Period
	}
	if r.Duration == 0 {
		r.Duration = 3600
	}
	if r.Period < 60 || r.Duration < 60 || r.Threshold < 1 || r.Speed < 1 {
		return r, fmt.Errorf("周期、时长、阈值或限速值无效")
	}
	var nodes []fixNode
	if err := json.Unmarshal([]byte(old.NodeIDs), &nodes); err != nil || len(nodes) == 0 {
		return r, fmt.Errorf("node_ids 无效")
	}
	for _, n := range nodes {
		key, err := n.key()
		if err != nil {
			return r, err
		}
		r.Nodes = append(r.Nodes, key)
	}
	slices.Sort(r.Nodes)
	r.Nodes = slices.Compact(r.Nodes)
	if old.PlanLimitEnabled == 1 {
		// Gvboard 的空列表表示全部套餐，不能把无效的限定范围放宽。
		if err := r.PlanIDs.Scan(old.PlanIDs); err != nil || len(r.PlanIDs) == 0 {
			return r, fmt.Errorf("已开启套餐限制但 plan_ids 无效")
		}
		slices.Sort(r.PlanIDs)
		r.PlanIDs = slices.Compact(r.PlanIDs)
	}
	return r, nil
}

func importFixSpeed(tx *gorm.DB, m *Migrator) error {
	if ok, err := m.tableExists(tx, "v2_speed_limit_rule"); err != nil || !ok {
		return err
	}
	var old []fixSpeedRule
	if err := tx.Table("v2_speed_limit_rule").Order("id").Find(&old).Error; err != nil || len(old) == 0 {
		return err
	}
	// 旧版 Gvboard 已配置的限速优先，不能把原站记录挂到碰巧同 ID 的新规则上。
	var occupied bool
	if err := tx.Raw("SELECT EXISTS(SELECT 1 FROM v2_dynamic_speed_rule) OR EXISTS(SELECT 1 FROM v2_dynamic_speed_record)").Scan(&occupied).Error; err != nil {
		return err
	}
	if occupied {
		m.report.Notices = append(m.report.Notices, "已有 Gvboard 动态限速数据，未合并原站 v2_speed_limit_rule / record，请核对两套规则")
		return nil
	}
	rules := make(map[int64]model.DynamicSpeedRule)
	for _, src := range old {
		r, err := src.convert()
		if err != nil {
			m.report.Notices = append(m.report.Notices, fmt.Sprintf("已跳过原站限速规则 ID %d，%v，请在原表核对", src.ID, err))
			continue
		}
		if name := []rune(r.Name); len(name) > 100 {
			r.Name = string(name[:100])
			m.report.Notices = append(m.report.Notices, fmt.Sprintf("限速规则 ID %d 的名称只取前 100 个字，完整名称保留在原表", r.ID))
		}
		if err := tx.Create(&r).Error; err != nil {
			return err
		}
		rules[r.ID] = r
	}
	m.report.Notices = append(m.report.Notices, fmt.Sprintf("已导入 %d 条动态限速规则", len(rules)))
	if ok, err := m.tableExists(tx, "v2_speed_limit_record"); err != nil || !ok {
		return err
	}
	return importFixSpeedRecords(tx, m, rules)
}

type fixSpeedRecord struct {
	ID, RuleID, UserID, SubscriptionID, PlanID, PlanSince                     int64
	WindowStartAt, WindowEndAt, TriggeredAt, ReleaseAt, ReleasedAt, UpdatedAt int64
	U, D                                                                      int64
	Triggered                                                                 int
	NodeTraffic, ReleaseType                                                  string
}

// 按主键分批读取，保留已触发的历史和仍有效的统计窗口。顶层 u/d 已乘倍率，不能重复计算。
func importFixSpeedRecords(tx *gorm.DB, m *Migrator, rules map[int64]model.DynamicSpeedRule) error {
	now := time.Now().Unix()
	var lastID, count, badDetails int64
	for {
		var rows []fixSpeedRecord
		if err := tx.Table("v2_speed_limit_record r").
			Select("r.*,s.id AS subscription_id,s.plan_id,s.dynamic_speed_since AS plan_since").
			Joins("JOIN v2_subscription s ON s.user_id=r.user_id AND s.is_primary=1").
			Where("r.id>? AND (r.triggered=1 OR (r.released_at IS NULL AND r.window_end_at>?))", lastID, now).
			Order("r.id").Limit(500).Scan(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		lastID = rows[len(rows)-1].ID
		var batch []model.DynamicSpeedRecord
		for _, old := range rows {
			rule, ok := rules[old.RuleID]
			if !ok {
				continue
			}
			r := model.DynamicSpeedRecord{
				ID: old.ID, RuleID: old.RuleID, SubscriptionID: old.SubscriptionID, UserID: old.UserID,
				PlanID: old.PlanID, PlanSince: old.PlanSince, WindowEnd: old.WindowEndAt,
				Used: old.U + old.D, Speed: rule.Speed, CreatedAt: old.WindowStartAt, UpdatedAt: old.UpdatedAt,
			}
			active := rule.Enabled == 1 && old.ReleasedAt == 0 && old.PlanSince == 0 &&
				(len(rule.PlanIDs) == 0 || rule.PlanIDs.Contains(old.PlanID))
			if old.Triggered == 1 {
				r.TriggeredAt, r.ReleaseAt, r.Reason = old.TriggeredAt, old.ReleaseAt, "auto"
				if r.ReleaseAt == 0 {
					r.ReleaseAt = r.TriggeredAt + rule.Duration
				}
				if rule.Daily == 1 {
					r.ReleaseAt = min(r.ReleaseAt, r.WindowEnd)
				}
				if old.ReleasedAt > 0 {
					r.ReleaseAt = min(old.ReleasedAt, now)
					if old.ReleaseType == "manual" {
						r.Reason = "manual"
					}
				} else if !active && r.ReleaseAt > now {
					r.ReleaseAt, r.Reason = now, "plan"
				}
				active = active && r.ReleaseAt > now
			} else if !active {
				continue
			}
			if active {
				slot := 1
				r.Slot = &slot
			}
			r.Details = fixSpeedDetails(old.NodeTraffic)
			if r.Details == nil {
				r.Details = model.JSON("[]")
				badDetails++
			}
			batch = append(batch, r)
		}
		if len(batch) > 0 {
			if err := tx.Create(&batch).Error; err != nil {
				return fmt.Errorf("迁移 v2_speed_limit_record 失败，请核对同规则同用户是否存在多个未解除的窗口: %w", err)
			}
			count += int64(len(batch))
		}
	}
	m.report.Notices = append(m.report.Notices, fmt.Sprintf("已转换 %d 条限速记录，原表保留", count))
	if badDetails > 0 {
		m.report.Notices = append(m.report.Notices, fmt.Sprintf("%d 条限速记录的节点明细无法解析，已保留流量合计", badDetails))
	}
	return nil
}

func fixSpeedDetails(src string) model.JSON {
	if src == "" || src == "[]" {
		return model.JSON("[]")
	}
	var nodes map[string]struct {
		fixNode
		Name string
		Rate float64
		U, D int64
	}
	if err := json.Unmarshal([]byte(src), &nodes); err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(nodes))
	for _, n := range nodes {
		key, err := n.key()
		if err != nil {
			return nil
		}
		out = append(out, map[string]any{"node": key, "name": n.Name, "rate": n.Rate, "u": n.U, "d": n.D,
			"used": int64(math.Round(float64(n.U)*n.Rate) + math.Round(float64(n.D)*n.Rate))})
	}
	b, _ := json.Marshal(out)
	return b
}
