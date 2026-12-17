package passport

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"

	"gvboard/internal/cache"
	"gvboard/internal/captcha"
	"gvboard/internal/config"
	"gvboard/internal/server"
	"gvboard/internal/setting"
	"gvboard/internal/testutil"
)

func TestCaptchaProviders(t *testing.T) {
	ctx := context.Background()
	svc := &Service{Settings: setting.NewStatic(nil)}
	if svc.checkCaptcha(ctx, "") != nil || BuildSiteConfig(svc.Settings).Register.CaptchaProvider != "" {
		t.Fatal("disabled captcha")
	}

	st := map[string]any{"recaptcha_enable": 1, "recaptcha_key": "google-secret", "recaptcha_site_key": "google-public", "turnstile_secret_key": "cf-secret", "turnstile_site_key": "cf-public"}
	svc.Settings = setting.NewStatic(st)
	svc.Captcha = &fakeCaptcha{ok: true}
	reg := BuildSiteConfig(svc.Settings).Register
	if reg.CaptchaProvider != "google" || reg.CaptchaKey != "google-public" || svc.checkCaptcha(ctx, "old-token") != nil {
		t.Fatal("existing Google configuration should continue working")
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.PostFormValue("secret") != "cf-secret" {
			t.Error("incorrect verification request")
		}
		json.NewEncoder(w).Encode(map[string]bool{"success": r.PostFormValue("response") == "valid"})
	}))
	defer upstream.Close()
	verifier := captcha.NewTurnstile()
	verifier.Endpoint = upstream.URL
	svc.Turnstile = verifier
	st["captcha_provider"] = "turnstile"
	svc.Settings = setting.NewStatic(st)
	reg = BuildSiteConfig(svc.Settings).Register
	if reg.CaptchaKey != "cf-public" || reg.CaptchaProvider != "turnstile" {
		t.Fatal(reg)
	}
	if svc.checkCaptcha(ctx, "valid") != nil || svc.checkCaptcha(ctx, "old-token") != errCaptcha || svc.checkCaptcha(ctx, "") != errCaptcha {
		t.Fatal("wrong provider or token accepted")
	}
	upstream.Close()
	if svc.checkCaptcha(ctx, "valid") != errCaptcha {
		t.Fatal("verification unavailable must fail closed")
	}

	st["captcha_provider"] = "local"
	svc.Settings = setting.NewStatic(st)
	reg = BuildSiteConfig(svc.Settings).Register
	if reg.CaptchaKey != "" || reg.CaptchaProvider != "local" || svc.checkCaptcha(ctx, "old-token") != errCaptcha {
		t.Fatal(reg)
	}
	st["captcha_provider"] = "unknown"
	svc.Settings = setting.NewStatic(st)
	if svc.checkCaptcha(ctx, "valid") != errCaptcha {
		t.Fatal("unknown provider must fail closed")
	}
}

func TestLoginCaptchaSwitches(t *testing.T) {
	for _, register := range []bool{false, true} {
		for _, login := range []bool{false, true} {
			st := setting.NewStatic(map[string]any{"recaptcha_enable": register, "login_captcha_enable": login, "captcha_provider": "turnstile", "turnstile_site_key": "site-key", "turnstile_secret_key": "private"})
			site := BuildSiteConfig(st)
			if (site.Login.CaptchaProvider == "turnstile") != login || (site.Login.CaptchaKey == "site-key") != login ||
				(site.Register.CaptchaProvider == "turnstile") != register || (site.Register.CaptchaKey == "site-key") != register {
				t.Fatalf("register=%t login=%t: %+v", register, login, site)
			}
			svc := Service{Settings: st, Turnstile: &fakeCaptcha{ok: true}}
			if (svc.checkCaptcha(context.Background(), "") == errCaptcha) != register {
				t.Fatal("registration toggle")
			}
			if login {
				_, err := svc.Login(context.Background(), LoginInput{Email: "test@example.org", Password: "password123"}, Client{})
				wantErr(t, err, errCaptcha)
			}
		}
	}
}

func TestLocalCaptcha(t *testing.T) {
	ctx := context.Background()
	svc := &Service{Settings: setting.NewStatic(nil), Cache: testutil.Redis(t)}
	r, err := server.NewRouter(&config.Config{API: config.APIConfig{Prefix: "/api"}}, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	r.Mount(&Module{Svc: svc})
	request := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.Engine.ServeHTTP(w, httptest.NewRequest("GET", "/api/auth/captcha", nil))
		return w
	}
	if request().Code != 404 {
		t.Fatal("local challenge enabled while disabled")
	}
	svc.Settings = setting.NewStatic(map[string]any{"captcha_provider": "local", "recaptcha_enable": 1})
	issue := func() (string, string) {
		t.Helper()
		w := request()
		var result struct{ Data challenge }
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("challenge: %d %.160s", w.Code, w.Body.String())
		}
		ch := result.Data
		img, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ch.Image, "data:image/png;base64,"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = png.Decode(bytes.NewReader(img)); err != nil {
			t.Fatal(err)
		}
		key := svc.Cache.Key("captcha:answer:" + ch.ID)
		ttl := svc.Cache.TTL(ctx, key).Val()
		answer, err := svc.Cache.Get(ctx, key).Result()
		if err != nil || len(answer) != 5 || len(ch.ID) != 32 || ttl > 5*time.Minute || ttl < 4*time.Minute {
			t.Fatalf("invalid challenge %v %v", ttl, err)
		}
		return ch.ID + ":" + strings.ToLower(answer), key
	}
	first, _ := issue()
	second, _ := issue()
	if svc.checkCaptcha(ctx, first[:33]+"00000") != errCaptcha || svc.checkCaptcha(ctx, first) != errCaptcha {
		t.Fatal("wrong guess must consume challenge")
	}
	var wg sync.WaitGroup
	var success atomic.Int32
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := svc.checkCaptcha(ctx, second); err == nil {
				success.Add(1)
			} else if err != errCaptcha {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if success.Load() != 1 {
		t.Fatalf("concurrent verifications: %d", success.Load())
	}
	third, key := issue()
	svc.Cache.Expire(ctx, key, 0)
	if svc.checkCaptcha(ctx, third) != errCaptcha {
		t.Fatal("expired challenge accepted")
	}
	// 仅开启密码登录验证，正确答案才可进入后续密码限流检查。
	svc.Settings = setting.NewStatic(map[string]any{"captcha_provider": "local", "login_captcha_enable": 1, "password_limit_enable": 1, "password_limit_count": 5})
	input := LoginInput{Email: "test@example.org", Password: "password123"}
	if err := svc.Cache.Set(ctx, svc.Cache.KeyOf(cache.KeyPasswordErrorLimit, cacheEmail(input.Email)), 5, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	_, err = svc.Login(ctx, input, Client{})
	wantErr(t, err, errCaptcha)
	input.Captcha, _ = issue()
	_, err = svc.Login(ctx, input, Client{})
	wantErr(t, err, errPasswordLimit)
	_, err = svc.Login(ctx, input, Client{})
	wantErr(t, err, errCaptcha)
	svc.Settings = setting.NewStatic(map[string]any{"captcha_provider": "local", "recaptcha_enable": 1, "password_limit_enable": 1, "password_limit_count": 5})
	input.Captcha = ""
	_, err = svc.Login(ctx, input, Client{})
	wantErr(t, err, errPasswordLimit)
	svc.Cache.Set(ctx, svc.Cache.Key("captcha:limit:192.0.2.1"), 30, time.Minute)
	if w := request(); w.Code != 429 {
		t.Fatalf("expected rate limit, got %d", w.Code)
	}
}
