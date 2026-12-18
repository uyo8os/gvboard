package adminuser

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gvboard/internal/httpx"
	"gvboard/internal/model"
	"gvboard/internal/util"
)

func (s *Service) advanceScope(ctx context.Context, email string) (*gorm.DB, error) {
	db := s.DB.WithContext(ctx).Model(&model.TrafficAdvanceLog{})
	email = strings.TrimSpace(email)
	if email != "" {
		if !util.EmailValid(email, false) {
			return nil, errInvalid
		}
		db = db.Where("email = ?", email)
	}
	return db, nil
}

func (s *Service) AdvanceLogs(ctx context.Context, email string, page Page) (*PageResult[model.TrafficAdvanceLog], error) {
	db, err := s.advanceScope(ctx, email)
	if err != nil {
		return nil, err
	}
	var result PageResult[model.TrafficAdvanceLog]
	if err = db.Count(&result.Total).Error; err != nil {
		return nil, err
	}
	offset, limit := page.normalize()
	err = db.Order("id DESC").Limit(limit).Offset(offset).Find(&result.Data).Error
	return &result, err
}

// ClearAdvanceLogs 只按本次选中的历史主键删除，保留并发写入的记录和所有订阅状态。
func (s *Service) ClearAdvanceLogs(ctx context.Context, email string) (int64, error) {
	db, err := s.advanceScope(ctx, email)
	if err != nil {
		return 0, err
	}
	var ids []int64
	if err = db.Order("id ASC").Limit(1000).Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
		return 0, err
	}
	result := s.DB.WithContext(ctx).Where("id IN ?", ids).Delete(&model.TrafficAdvanceLog{})
	return result.RowsAffected, result.Error
}

func (m *Module) advanceLogs(c *gin.Context) {
	var q struct {
		Email    string `form:"email"`
		Current  int    `form:"current"`
		PageSize int    `form:"page_size"`
	}
	if c.ShouldBindQuery(&q) != nil {
		httpx.Fail(c, errInvalid)
		return
	}
	v, err := m.Svc.AdvanceLogs(c.Request.Context(), q.Email, Page{Current: q.Current, PageSize: q.PageSize})
	respond(c, v, err)
}

func (m *Module) clearAdvanceLogs(c *gin.Context) {
	var q struct {
		Email string `json:"email"`
		All   bool   `json:"all"`
	}
	if c.ShouldBindJSON(&q) != nil || (strings.TrimSpace(q.Email) == "") != q.All {
		httpx.Fail(c, errInvalid)
		return
	}
	n, err := m.Svc.ClearAdvanceLogs(c.Request.Context(), q.Email)
	respond(c, gin.H{"deleted": n}, err)
}
