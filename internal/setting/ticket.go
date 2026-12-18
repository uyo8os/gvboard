package setting

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

var (
	defaultTicketImageTypes = []string{"image/jpeg", "image/png"}
	imageField              = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$`)
	imageDomain             = regexp.MustCompile(`(?i)^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{1,62}$`)
)

// TicketImageLimits 仅将这三个字段发给用户端。
type TicketImageLimits struct {
	Enabled      bool     `json:"ticket_image_upload_enable"`
	MaxFileSize  int64    `json:"ticket_image_upload_max_file_size"`
	AllowedTypes []string `json:"ticket_image_upload_allowed_types"`
}

type TicketImageConfig struct {
	TicketImageLimits
	APIURL        string `json:"-"`
	Token         string `json:"-"`
	ResponseField string `json:"-"`
}

// TicketImages 在同一个设置快照中取地址和 Token，避免切换图床时错发凭据。
func (s *Service) TicketImages() TicketImageConfig {
	cfg := s.ticketImages(nil)
	cfg.Enabled = cfg.Enabled && cfg.valid()
	return cfg
}

// TicketImagesReady 校验局部保存后是否具备启用条件，关闭时允许分步填写。
func (s *Service) TicketImagesReady(changes map[string]any) bool {
	cfg := s.ticketImages(changes)
	return !cfg.Enabled || cfg.valid()
}

func (s *Service) ticketImages(changes map[string]any) TicketImageConfig {
	values := map[string]any{}
	s.mu.RLock()
	for k, v := range s.vals {
		if strings.HasPrefix(k, "ticket_image_upload_") {
			values[k] = v
		}
	}
	s.mu.RUnlock()
	for k, v := range changes {
		if strings.HasPrefix(k, "ticket_image_upload_") {
			values[k] = v
		}
	}
	if values["ticket_image_upload_max_file_size"] == nil {
		delete(values, "ticket_image_upload_max_file_size")
	}
	st := NewStatic(values)
	var cfg TicketImageConfig
	cfg.APIURL = st.String("ticket_image_upload_api_url")
	cfg.Token = strings.TrimSpace(st.String("ticket_image_upload_token"))
	cfg.ResponseField = strings.TrimSpace(st.String("ticket_image_upload_response_field"))
	if cfg.ResponseField == "" {
		cfg.ResponseField = "url"
	}
	cfg.MaxFileSize = st.Int("ticket_image_upload_max_file_size")
	for _, raw := range st.Strings("ticket_image_upload_allowed_types") {
		typ := strings.ToLower(strings.TrimSpace(raw))
		if typ != "" && !slices.Contains(cfg.AllowedTypes, typ) {
			cfg.AllowedTypes = append(cfg.AllowedTypes, typ)
		}
	}
	if len(cfg.AllowedTypes) == 0 {
		cfg.AllowedTypes = slices.Clone(defaultTicketImageTypes)
	}
	cfg.Enabled = st.Bool("ticket_image_upload_enable")
	return cfg
}

func (cfg TicketImageConfig) valid() bool {
	return cfg.APIURL != "" && validateTicketImageAPI(cfg.APIURL) == nil &&
		cfg.Token != "" && validateTicketImageToken(cfg.Token) == nil &&
		validateTicketImageSize(cfg.MaxFileSize) == nil &&
		validateTicketImageTypes(cfg.AllowedTypes) == nil &&
		validateTicketImageField(cfg.ResponseField) == nil
}

// ValidImageURL 地址只接受 HTTPS 域名。发起请求时还要检查实际连接的 IP。
func ValidImageURL(raw string) bool {
	if strings.Contains(raw, "?") || len(raw) > 2048 || strings.ContainsAny(raw, " \t\r\n\\#") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || (u.Port() != "" && u.Port() != "443") || strings.HasSuffix(u.Host, ":") || u.User != nil || !imageDomain.MatchString(u.Hostname()) {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return !strings.HasSuffix(host, ".localhost") && !strings.HasSuffix(host, ".local")
}

func validateTicketImageAPI(v any) error {
	raw := v.(string)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || !ValidImageURL(raw) || u.EscapedPath() != "/api/upload" {
		return fmt.Errorf("请填写 cpng 的 HTTPS 公网地址，例如 https://img.example.com/api/upload")
	}
	return nil
}

func validateTicketImageToken(v any) error {
	token := strings.TrimSpace(v.(string))
	if len(token) > 128 || strings.IndexFunc(token, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return fmt.Errorf("图床 Token 格式不正确")
	}
	return nil
}

func validateTicketImageSize(v any) error {
	if size := v.(int64); size < 1 || size > 5<<20 {
		return fmt.Errorf("单张图片大小应在 1 到 5242880 字节之间")
	}
	return nil
}

func validateTicketImageTypes(v any) error {
	for _, raw := range v.([]string) {
		if typ := strings.ToLower(strings.TrimSpace(raw)); typ != "" && !slices.Contains(defaultTicketImageTypes, typ) {
			return fmt.Errorf("仅支持 JPEG、PNG 的 MIME 类型")
		}
	}
	return nil
}

func validateTicketImageField(v any) error {
	if key := strings.TrimSpace(v.(string)); key != "" && (len(key) > 128 || !imageField.MatchString(key)) {
		return fmt.Errorf("请输入有效的图片地址字段，如 data.url")
	}
	return nil
}
