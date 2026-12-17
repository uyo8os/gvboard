package passport

import "gvboard/internal/setting"

// SiteConfig 前端需要的公开站点配置（对应原项目 guest/comm/config，字段为 Gvboard 自有命名）。
// 两种部署模式均通过原生 API 提供，内置页面还会将其注入 HTML。
type SiteConfig struct {
	Login    CaptchaInfo  `json:"login"`
	Site     SiteInfo     `json:"site"`
	Register RegisterInfo `json:"register"`
}

// SiteInfo 站点信息。
type SiteInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	URL         string `json:"url"`
	Logo        string `json:"logo"`
	TermsURL    string `json:"terms_url"`
	// Home 访客访问根路径时是否显示首页（关闭时直接进入登录页）。
	Home bool `json:"home"`
}

// RegisterInfo 注册页需要的选项。
type RegisterInfo struct {
	Closed         bool     `json:"closed"`
	EmailCode      bool     `json:"email_code"`
	InviteRequired bool     `json:"invite_required"`
	QQNumericOnly  bool     `json:"qq_numeric_only"`
	EmailSuffixes  []string `json:"email_suffixes"` // 为空表示不限制邮箱后缀
	CaptchaInfo
}

// CaptchaInfo 只公开当前验证方式和网站密钥。
type CaptchaInfo struct {
	CaptchaProvider string `json:"captcha_provider"` // 空串表示关闭
	CaptchaKey      string `json:"captcha_key"`      // 仅所选服务的公开网站密钥
}

// BuildSiteConfig 根据当前设置生成公开站点配置。
func BuildSiteConfig(s *setting.Service) SiteConfig {
	cfg := SiteConfig{
		Site: SiteInfo{
			Name:        s.String("app_name"),
			Description: s.String("app_description"),
			URL:         s.String("app_url"),
			Logo:        s.String("logo"),
			TermsURL:    s.String("tos_url"),
			Home:        s.Bool("home_enable"),
		},
		Register: RegisterInfo{
			Closed:         s.Bool("stop_register"),
			EmailCode:      s.Bool("email_verify"),
			InviteRequired: s.Bool("invite_force"),
			QQNumericOnly:  s.Bool("email_qq_numeric_only"),
			EmailSuffixes:  []string{},
		},
	}
	if s.Bool("email_whitelist_enable") {
		cfg.Register.EmailSuffixes = s.Strings("email_whitelist_suffix")
	}
	cfg.Register.CaptchaInfo = publicCaptcha(s, "recaptcha_enable")
	cfg.Login = publicCaptcha(s, "login_captcha_enable")
	return cfg
}

func publicCaptcha(s *setting.Service, flag string) CaptchaInfo {
	if !s.Bool(flag) {
		return CaptchaInfo{}
	}
	out := CaptchaInfo{CaptchaProvider: s.String("captcha_provider")}
	switch out.CaptchaProvider {
	case "google":
		out.CaptchaKey = s.String("recaptcha_site_key")
	case "turnstile":
		out.CaptchaKey = s.String("turnstile_site_key")
	}
	return out
}
