package nodeapi

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gvboard/internal/httpx"
	"gvboard/internal/model"
	"gvboard/internal/node"
	"gvboard/internal/server"
)

func (m *Module) registerSpeed(r *server.Router) {
	a := m.Auth.AdminGroup(r.API, func() string { return m.Svc.Settings.String("secure_path") }).Group("/dynamic-speed")
	a.GET("", m.speedList)
	a.POST("", m.speedSave)
	a.PUT("/:id", m.speedSave)
	a.POST("/:id/toggle", m.speedChange)
	a.DELETE("/:id", m.speedChange)
	a.GET("/:id/records", m.speedRecords)
	a.POST("/:id/release/:record", m.speedRelease)
	a.POST("/:id/clear", m.speedClear)
}

func (m *Module) speedList(c *gin.Context) {
	rules := []model.DynamicSpeedRule{}
	if err := m.Svc.DB.WithContext(c.Request.Context()).Order("id DESC").Find(&rules).Error; err != nil {
		fail(c, err)
		return
	}
	httpx.OK(c, rules)
}

func speedID(c *gin.Context, key string) int64 {
	id, err := strconv.ParseInt(c.Param(key), 10, 32)
	if err != nil || id <= 0 {
		httpx.Fail(c, httpx.Validation("编号无效"))
		return 0
	}
	return id
}

func validateSpeed(tx *gorm.DB, r *model.DynamicSpeedRule) error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || utf8.RuneCountInString(r.Name) > 100 {
		return httpx.Validation("请输入不超过 100 字的规则名称")
	}
	if len(r.Nodes) == 0 {
		return httpx.Validation("请至少选择一个节点")
	}
	for _, v := range []int{r.Enabled, r.Daily, r.Kick} {
		if v != 0 && v != 1 {
			return httpx.Validation("开关参数无效")
		}
	}
	if r.Threshold < 1 || r.Threshold > 1<<53-1 || r.Speed < 1 || r.Speed > 2147483647 {
		return httpx.Validation("流量阈值和限速值必须为正整数且在有效范围内")
	}
	if r.Period < 60 || r.Duration < 60 || r.Period > 2147483647 || r.Duration > 2147483647 {
		return httpx.Validation("统计周期和限速时长至少为 60 秒")
	}
	slices.Sort(r.Nodes)
	r.Nodes = slices.Compact(r.Nodes)
	slices.Sort(r.PlanIDs)
	r.PlanIDs = slices.Compact(r.PlanIDs)
	byType := map[string][]int64{}
	for _, key := range r.Nodes {
		typ, raw, _ := strings.Cut(key, ":")
		id, err := strconv.ParseInt(raw, 10, 32)
		if node.New(typ) == nil || err != nil || id <= 0 || speedNode(typ, id) != key {
			return httpx.Validation("节点编号无效")
		}
		byType[typ] = append(byType[typ], id)
	}
	check := func(t any, ids []int64) error {
		var n int64
		if err := tx.Model(t).Where("id IN ?", ids).Count(&n).Error; err != nil {
			return err
		}
		if n != int64(len(ids)) {
			return httpx.Validation("所选节点或套餐已不存在")
		}
		return nil
	}
	for typ, ids := range byType {
		if err := check(node.New(typ), ids); err != nil {
			return err
		}
	}
	if len(r.PlanIDs) > 0 {
		return check(&model.Plan{}, r.PlanIDs)
	}
	return nil
}

func (m *Module) speedSave(c *gin.Context) {
	var input model.DynamicSpeedRule
	if c.ShouldBindJSON(&input) != nil {
		httpx.Fail(c, httpx.Validation("规则参数无效"))
		return
	}
	input.ID = 0
	input.CreatedAt = 0
	input.UpdatedAt = 0
	if c.Request.Method == http.MethodPost {
		input.Enabled = 1
		if input.Daily == 1 {
			input.Period = 7200
			input.Duration = 3600
		}
		err := m.Svc.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
			if err := validateSpeed(tx, &input); err != nil {
				return err
			}
			input.Since = m.Svc.now().UnixNano()
			return tx.Create(&input).Error
		})
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		httpx.OK(c, input)
		return
	}
	m.changeSpeed(c, &input)
}

func (m *Module) speedChange(c *gin.Context) { m.changeSpeed(c, nil) }

// 规则变更与流量统计按规则行加锁。停用或改条件立即结束旧窗口，重新启用不会复活旧限速。
func (m *Module) changeSpeed(c *gin.Context, input *model.DynamicSpeedRule) {
	id := speedID(c, "id")
	if id == 0 {
		return
	}
	var req struct {
		Enabled *int `json:"enabled"`
	}
	if input == nil && c.Request.Method == http.MethodPost && (c.ShouldBindJSON(&req) != nil || req.Enabled == nil || (*req.Enabled != 0 && *req.Enabled != 1)) {
		httpx.Fail(c, httpx.Validation("开关参数无效"))
		return
	}
	err := m.Svc.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var r model.DynamicSpeedRule
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&r, id).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return httpx.NotFoundErr("规则不存在")
		}
		if err != nil {
			return err
		}
		records := func() *gorm.DB { return tx.Model(&model.DynamicSpeedRecord{}).Where("rule_id = ?", id) }
		if c.Request.Method == http.MethodDelete {
			if err := records().Delete(&model.DynamicSpeedRecord{}).Error; err != nil {
				return err
			}
			return tx.Delete(&r).Error
		}
		if input == nil {
			if r.Enabled == *req.Enabled {
				return nil
			}
			r.Enabled = *req.Enabled
		} else {
			input.ID = id
			input.CreatedAt = r.CreatedAt
			input.Enabled = r.Enabled
			if input.Daily == 1 {
				input.Period = r.Period
				input.Duration = r.Duration
			}
			if err := validateSpeed(tx, input); err != nil {
				return err
			}
			if slices.Equal(input.Nodes, r.Nodes) && slices.Equal(input.PlanIDs, r.PlanIDs) &&
				input.Daily == r.Daily && input.Period == r.Period && input.Duration == r.Duration &&
				input.Speed == r.Speed && input.Threshold == r.Threshold && input.Kick == r.Kick {
				return tx.Model(&r).Update("name", input.Name).Error
			}
			r = *input
		}
		now := m.Svc.now()
		r.Since = now.UnixNano()
		if err := records().Where("triggered_at = 0").Delete(&model.DynamicSpeedRecord{}).Error; err != nil {
			return err
		}
		if err := records().Where("release_at > ?", now.Unix()).Updates(map[string]any{"release_at": now.Unix(), "reason": "rule"}).Error; err != nil {
			return err
		}
		return tx.Save(&r).Error
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, true)
}

// 套餐往返变更时也不能恢复旧窗口。
const currentSpeedPlan = "s.id IS NOT NULL AND COALESCE(s.plan_id,0)=r.plan_id AND s.dynamic_speed_since=r.plan_since"

func (m *Module) speedRecords(c *gin.Context) {
	id := speedID(c, "id")
	if id == 0 {
		return
	}
	var q struct {
		History bool   `form:"history"`
		Email   string `form:"email" binding:"max=128"`
		Current int    `form:"current,default=1" binding:"min=1,max=1000000"`
		Size    int    `form:"page_size,default=20" binding:"min=1,max=100"`
	}
	if c.ShouldBindQuery(&q) != nil {
		httpx.Fail(c, httpx.Validation("查询参数无效"))
		return
	}
	now := m.Svc.now().Unix()
	db := m.Svc.DB.WithContext(c.Request.Context()).Table("v2_dynamic_speed_record AS r").
		Joins("LEFT JOIN v2_user AS u ON u.id=r.user_id").
		Joins("LEFT JOIN v2_subscription AS s ON s.id=r.subscription_id AND s.user_id=r.user_id").
		Joins("LEFT JOIN v2_plan AS p ON p.id=r.plan_id").
		Where("r.rule_id = ? AND r.triggered_at > 0", id)
	if q.History {
		db = db.Where("(r.release_at <= ? OR NOT ("+currentSpeedPlan+"))", now)
	} else {
		db = db.Where("r.release_at > ? AND "+currentSpeedPlan, now)
	}
	if email := strings.TrimSpace(q.Email); email != "" {
		email = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(email)
		db = db.Where("u.email LIKE ? ESCAPE '!'", "%"+email+"%")
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		fail(c, err)
		return
	}
	type view struct {
		model.DynamicSpeedRecord
		ChangedAt        int64  `json:"-"`
		Email            string `json:"email"`
		SubscriptionName string `json:"subscription_name"`
	}
	list := []view{}
	if err := db.Select("r.*, u.email, s.dynamic_speed_since AS changed_at, COALESCE(NULLIF(s.name,''),p.name,'') AS subscription_name").
		Order("r.triggered_at DESC, r.id DESC").
		Offset((q.Current - 1) * q.Size).Limit(q.Size).Scan(&list).Error; err != nil {
		fail(c, err)
		return
	}
	for i := range list {
		r := &list[i]
		if r.ChangedAt > r.PlanSince && r.ChangedAt/1e9 < r.ReleaseAt {
			r.ReleaseAt, r.Reason = r.ChangedAt/1e9, "plan"
		} else if q.History && r.ReleaseAt > now {
			r.ReleaseAt, r.Reason = now, "plan"
		}
	}
	httpx.OK(c, gin.H{"total": total, "list": list})
}

const speedPlanExists = `EXISTS (
 SELECT 1 FROM v2_subscription AS s
 WHERE s.id=v2_dynamic_speed_record.subscription_id AND s.user_id=v2_dynamic_speed_record.user_id
 AND COALESCE(s.plan_id,0)=v2_dynamic_speed_record.plan_id
 AND s.dynamic_speed_since=v2_dynamic_speed_record.plan_since
)`

func (m *Module) speedRelease(c *gin.Context) {
	id := speedID(c, "id")
	if id == 0 {
		return
	}
	rid := speedID(c, "record")
	if rid == 0 {
		return
	}
	now := m.Svc.now().Unix()
	result := m.Svc.DB.WithContext(c.Request.Context()).Model(&model.DynamicSpeedRecord{}).
		Where("id = ? AND rule_id = ? AND release_at > ? AND "+speedPlanExists, rid, id, now).
		Updates(map[string]any{"release_at": now, "reason": "manual"})
	if result.Error != nil {
		fail(c, result.Error)
		return
	}
	if result.RowsAffected == 0 {
		httpx.Fail(c, httpx.NotFoundErr("限速已解除或记录不存在"))
		return
	}
	httpx.OK(c, true)
}

func (m *Module) speedClear(c *gin.Context) {
	id := speedID(c, "id")
	if id == 0 {
		return
	}
	db := m.Svc.DB.WithContext(c.Request.Context())
	result := db.Where("rule_id = ? AND triggered_at > 0 AND (release_at <= ? OR NOT "+speedPlanExists+")", id, m.Svc.now().Unix()).Delete(&model.DynamicSpeedRecord{})
	if result.Error != nil {
		fail(c, result.Error)
		return
	}
	httpx.OK(c, gin.H{"deleted": result.RowsAffected})
}
