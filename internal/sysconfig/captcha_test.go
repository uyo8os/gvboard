package sysconfig

import (
	"testing"

	"gvboard/internal/setting"
)

func TestCaptchaSettings(t *testing.T) {
	svc := Service{Settings: setting.NewStatic(map[string]any{"recaptcha_enable": 1, "recaptcha_site_key": "key", "recaptcha_key": "secret"})}
	if svc.validateCaptcha(map[string]any{"captcha_provider": "turnstile"}) == nil {
		t.Fatal("missing Turnstile keys")
	}
	if svc.validateCaptcha(map[string]any{"recaptcha_key": ""}) == nil {
		t.Fatal("missing Google secret")
	}
	if svc.validateCaptcha(map[string]any{"recaptcha_enable": 0, "login_captcha_enable": 1, "captcha_provider": "turnstile"}) == nil {
		t.Fatal("login-only Turnstile requires keys")
	}
	for _, change := range []map[string]any{
		{"captcha_provider": "google"},
		{"captcha_provider": "local"},
		{"captcha_provider": "turnstile", "turnstile_secret_key": "secret", "turnstile_site_key": "public"},
		{"recaptcha_enable": int64(0), "recaptcha_key": ""},
	} {
		if err := svc.validateCaptcha(change); err != nil {
			t.Fatal(err)
		}
	}
}
