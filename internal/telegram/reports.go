package telegram

import (
	"context"
	"fmt"
	"strings"

	"gvboard/internal/adminstat"
	"gvboard/internal/i18n"
	"gvboard/internal/model"
	"gvboard/internal/util"
)

// 私聊按钮可能来自旧消息，每次查询都按当前绑定和权限判断。
func canViewReports(c *Context, u *model.User) bool {
	return c.Private && c.ChatID == c.From.ID && u != nil && u.IsAdmin == 1 && u.Banned == 0
}

func (c *Context) reportKeyboard(action string) *InlineKeyboard {
	return &InlineKeyboard{Rows: [][]InlineButton{
		row(btn("🔄 "+c.T("Refresh", nil), action)), c.back(cbMenu),
	}}
}

// /px 今日和昨日的用户流量前十。
func (s *Service) showTrafficRanking(ctx context.Context, c *Context) error {
	u, err := c.User(ctx)
	if err != nil || !canViewReports(c, u) {
		return err
	}
	now := s.nowTime()
	var b strings.Builder
	b.WriteString("🏆 <b>" + esc(c.T("Traffic ranking", nil)) + "</b>\n" + separator)
	for _, period := range []struct{ day, title string }{
		{"today", "Today's top users"}, {"yesterday", "Yesterday's top users"},
	} {
		rows, err := adminstat.TrafficLeaders(ctx, s.DB, period.day, now)
		if err != nil {
			return err
		}
		b.WriteString("\n\n<b>" + esc(c.T(period.title, nil)) + "</b>")
		if len(rows) == 0 {
			b.WriteString("\n" + esc(c.T("No data", nil)))
		}
		for i, r := range rows {
			email := strings.Join(strings.Fields(r.Email), " ")
			if email == "" {
				email = c.T("Unknown user", nil)
			}
			// 20 条记录共用一条消息，限制超长邮箱，避免超出 Telegram 消息长度。
			fmt.Fprintf(&b, "\n%d. <b>%s</b> · <code>%s</code>", i+1, util.TrafficConvert(int64(r.Bytes)), esc(truncate(email, 72)))
		}
	}
	return c.Show(ctx, b.String(), c.reportKeyboard(cbRanking))
}

// /tj 收入和注册统计。
func (s *Service) showStatistics(ctx context.Context, c *Context) error {
	u, err := c.User(ctx)
	if err != nil || !canViewReports(c, u) {
		return err
	}
	r, err := adminstat.GetIncomeReport(ctx, s.DB, s.nowTime())
	if err != nil {
		return err
	}
	text := "📈 <b>" + esc(c.T("Statistics", nil)) + "</b>\n" + separator + "\n" + c.T("telegram.statistics", i18n.Params{
		"today": s.price(r.Today), "yesterday": s.price(r.Yesterday),
		"month": s.price(r.ThisMonth), "new_users": s.price(r.NewUsers), "last": s.price(r.LastMonth),
		"day_count": r.DayRegistrations, "month_count": r.MonthRegistrations,
	})
	return c.Show(ctx, text, c.reportKeyboard(cbStats))
}
