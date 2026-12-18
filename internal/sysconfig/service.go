// Package sysconfig 管理端系统配置（对应原项目 Admin/ConfigController，决策 D30、D53）。
package sysconfig

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"gvboard/internal/httpx"
	"gvboard/internal/mail"
	"gvboard/internal/model"
	"gvboard/internal/setting"
)

var (
	errUnknownGroup = httpx.Validation("配置分组不存在")
	errEmpty        = httpx.Validation("没有需要保存的配置")
)

// Service 系统配置服务。
type Service struct {
	DB       *gorm.DB
	Settings *setting.Service
	Mailer   *mail.Mailer
	Log      *zap.Logger
	// ThemeExists 检查用户端主题是否存在，为 nil 时不检查 frontend_theme。
	ThemeExists func(name string) bool
}

func (s *Service) log() *zap.Logger {
	if s.Log == nil {
		return zap.NewNop()
	}
	return s.Log
}

// Fetch 按分组返回配置（对应原项目 admin/config/fetch）。group 为空时返回全部分组。
// 敏感项与原项目一致明文返回（决策 D53）；原项目已不在管理端展示的遗留项不返回。
func (s *Service) Fetch(group string) (map[string]map[string]any, error) {
	out := map[string]map[string]any{}
	all := s.Settings.All()
	for _, d := range setting.Defs() {
		if !d.Editable() || (group != "" && d.Group != group) {
			continue
		}
		if out[d.Group] == nil {
			out[d.Group] = map[string]any{}
		}
		out[d.Group][d.Key] = all[d.Key]
	}
	if group != "" && len(out) == 0 {
		return nil, errUnknownGroup
	}
	return out, nil
}

// Save 保存配置（对应原项目 admin/config/save），只修改提交的项，任一项校验失败时全部不保存。
// 除设置项本身的类型与取值校验外，另按原项目 ConfigSave 规则校验（只在管理端保存时检查，
// 不影响读取原站已有的值）。
func (s *Service) Save(ctx context.Context, values map[string]any) error {
	if len(values) == 0 {
		return errEmpty
	}
	clean := make(map[string]any, len(values))
	for k, v := range values {
		d, ok := setting.Lookup(k)
		if !ok || !d.Editable() {
			return httpx.Validation(fmt.Sprintf("未知配置项：%s", k))
		}
		cv, err := setting.Coerce(d, v)
		if err != nil {
			return httpx.Validation(err.Error())
		}
		if check, ok := saveRules[k]; ok && cv != nil {
			if err := check(s, cv); err != nil {
				return httpx.Validation(fmt.Sprintf("设置项 %s: %s", k, err))
			}
		}
		clean[k] = cv
	}
	if err := s.validateCaptcha(clean); err != nil {
		return err
	}
	for key := range clean {
		if !strings.HasPrefix(key, "ticket_image_upload_") {
			continue
		}
		if !s.Settings.TicketImagesReady(clean) {
			return httpx.Validation("开启工单图片上传前请填写有效的 cpng 图床 API URL 和 Token")
		}
		break
	}
	mirrorSMTP(clean)
	return s.Settings.Set(ctx, clean)
}

// validateCaptcha 合并局部更新和已有配置，只校验当前启用的验证方式。
func (s *Service) validateCaptcha(clean map[string]any) error {
	keys := []string{"recaptcha_enable", "login_captcha_enable", "captcha_provider", "recaptcha_key", "recaptcha_site_key", "turnstile_site_key", "turnstile_secret_key"}
	if !slices.ContainsFunc(keys, func(k string) bool { _, ok := clean[k]; return ok }) {
		return nil
	}
	merged := make(map[string]any, len(keys))
	for _, key := range keys {
		value, ok := clean[key]
		if !ok {
			value = s.Settings.Get(key)
		}
		merged[key] = value
	}
	st := setting.NewStatic(merged)
	if st.String("captcha_provider") == "" {
		return httpx.Validation("请选择验证方式")
	}
	if !st.Bool("recaptcha_enable") && !st.Bool("login_captcha_enable") {
		return nil
	}
	filled := func(k string) bool { return strings.TrimSpace(st.String(k)) != "" }
	switch st.String("captcha_provider") {
	case "google":
		if !filled("recaptcha_key") || !filled("recaptcha_site_key") {
			return httpx.Validation("请填写 Google reCAPTCHA 的网站密钥和密钥")
		}
	case "turnstile":
		if !filled("turnstile_secret_key") || !filled("turnstile_site_key") {
			return httpx.Validation("请填写 Cloudflare Turnstile 的网站密钥和密钥")
		}
	case "local":
	default:
		return httpx.Validation("请选择验证方式")
	}
	return nil
}

// mirrorSMTP 保存多个 SMTP 服务器时，把第一个同步到原项目的单个 SMTP 设置项，兼容层与旧管理端看到的仍是可用配置；
// 保存空列表时一并清空单个配置，否则删光服务器后仍会用旧配置发信。
func mirrorSMTP(clean map[string]any) {
	raw, ok := clean["email_smtp_servers"].(string)
	if !ok {
		return
	}
	list, err := setting.ParseSMTPServers(raw)
	if err != nil {
		return
	}
	var first setting.SMTPServer
	if len(list) > 0 {
		first = list[0]
	}
	clean["email_host"] = first.Host
	clean["email_port"] = int64(first.Port)
	clean["email_encryption"] = first.Encryption
	clean["email_username"] = first.Username
	clean["email_password"] = first.Password
	clean["email_from_address"] = first.FromAddress
}

func httpURL(_ *Service, v any) error {
	str, _ := v.(string)
	if str == "" {
		return nil
	}
	u, err := url.Parse(str)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("必须是 http:// 或 https:// 开头的地址")
	}
	return nil
}

func intIn(lo, hi int64) func(*Service, any) error {
	return func(_ *Service, v any) error {
		if n, _ := v.(int64); n < lo || n > hi {
			return fmt.Errorf("取值范围为 %d～%d", lo, hi)
		}
		return nil
	}
}

func numIn(lo, hi float64) func(*Service, any) error {
	return func(_ *Service, v any) error {
		if f, _ := v.(float64); f < lo || f > hi {
			return fmt.Errorf("取值范围为 %g～%g", lo, hi)
		}
		return nil
	}
}

func strIn(opts ...string) func(*Service, any) error {
	return func(_ *Service, v any) error {
		if s, _ := v.(string); !slices.Contains(opts, s) {
			return fmt.Errorf("取值只能是 %v", opts)
		}
		return nil
	}
}

var depositTier = regexp.MustCompile(`^\d+(\.\d+)?:\d+(\.\d+)?$`)

// saveRules 管理端保存时的额外校验，与原项目 ConfigSave 一致，另加若干范围检查。
var saveRules = map[string]func(*Service, any) error{
	"logo":                       httpURL,
	"app_url":                    httpURL,
	"tos_url":                    httpURL,
	"frontend_background_url":    httpURL,
	"telegram_discuss_link":      httpURL,
	"ticket_status":              intIn(0, 2),
	"reset_traffic_method":       intIn(0, 4),
	"show_subscribe_method":      intIn(0, 2),
	"device_limit_mode":          intIn(0, 1),
	"new_order_event_id":         intIn(0, 1),
	"renew_order_event_id":       intIn(0, 1),
	"change_order_event_id":      intIn(0, 1),
	"invite_commission":          intIn(0, 100),
	"invite_gen_limit":           intIn(0, 1000),
	"subscription_limit":         intIn(1, 1000),
	"email_port":                 intIn(0, 65535),
	"server_pull_interval":       intIn(1, 86400),
	"server_push_interval":       intIn(1, 86400),
	"try_out_hour":               numIn(0, 24*3650),
	"commission_withdraw_limit":  numIn(0, 1e9),
	"commission_distribution_l1": numIn(0, 100),
	"commission_distribution_l2": numIn(0, 100),
	"commission_distribution_l3": numIn(0, 100),
	"admin_theme":                strIn("", "default", "gvboard-pro"),
	"frontend_theme_sidebar":     strIn("", "dark", "light"),
	"frontend_theme_header":      strIn("", "dark", "light"),
	"frontend_theme_color":       strIn("", "default", "darkblue", "black", "green"),
	"email_encryption": func(_ *Service, v any) error {
		// 与邮件发送一致，不区分大小写。
		if s, _ := v.(string); !slices.Contains([]string{"", "ssl", "tls"}, strings.ToLower(strings.TrimSpace(s))) {
			return fmt.Errorf("取值只能是 ssl、tls 或留空")
		}
		return nil
	},
	"server_token": func(_ *Service, v any) error {
		if s, _ := v.(string); s != "" && len(s) < 16 {
			return fmt.Errorf("通讯密钥长度不能少于 16 位")
		}
		return nil
	},
	// 节点机（决策 D83）：存在已接入的节点机时不能关闭，否则这些节点机会立即全部停止。
	"node_machine_enable": func(s *Service, v any) error {
		if n, _ := v.(int64); n != 0 {
			return nil
		}
		var cnt int64
		if err := s.DB.Model(&model.NodeMachine{}).Where("token_hash IS NOT NULL").Count(&cnt).Error; err != nil {
			return err
		}
		if cnt > 0 {
			return fmt.Errorf("还有 %d 台已接入的节点机，请先在“节点机”页面吊销或删除后再关闭", cnt)
		}
		return nil
	},
	"deposit_bounus": func(_ *Service, v any) error {
		tiers, _ := v.([]string)
		for _, tier := range tiers {
			if tier != "" && !depositTier.MatchString(tier) {
				return fmt.Errorf("充值奖励格式不正确，必须为 充值金额:奖励金额")
			}
		}
		return nil
	},
	"frontend_theme": func(s *Service, v any) error {
		// 保持原值不变时不检查（原站的主题名可能不存在，旧管理端保存时会整组提交）。
		t, _ := v.(string)
		if s.ThemeExists != nil && t != s.Settings.String("frontend_theme") && !s.ThemeExists(t) {
			return fmt.Errorf("主题不存在")
		}
		return nil
	},
	// 邮件模板只能选择内置或已新增的模板（决策 D53、D71）。
	"email_template": func(s *Service, v any) error {
		if t, _ := v.(string); !slices.Contains(s.EmailTemplates(), t) {
			return fmt.Errorf("邮件模板不存在")
		}
		return nil
	},
}

// EmailTemplates 可选的邮件模板（对应原项目 admin/config/getEmailTemplate）。
func (s *Service) EmailTemplates() []string { return s.Mailer.Themes() }

// TestMail 立即向 to 发送一封测试邮件并写入邮件日志，返回日志记录（对应原项目 admin/config/testSendMail）。
// server 不为空时只用该序号的 SMTP 服务器发送（决策 D72）。
func (s *Service) TestMail(ctx context.Context, to, subject, content string, server *int) model.MailLog {
	return s.Mailer.Deliver(ctx, s.DB, s.log(), mail.Payload{
		Email: to, Subject: subject, TemplateName: mail.TplNotify, Server: server,
		TemplateValue: map[string]any{
			"name": s.Settings.String("app_name"), "url": s.Settings.String("app_url"), "content": content,
		},
	})
}
