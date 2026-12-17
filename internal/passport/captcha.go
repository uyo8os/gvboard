package passport

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"gvboard/internal/captcha"
	"gvboard/internal/httpx"
)

type challenge struct {
	ID    string `json:"id"`
	Image string `json:"image"`
}

func (m *Module) localCaptcha(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	st := m.Svc.Settings
	if st.String("captcha_provider") != "local" || (!st.Bool("recaptcha_enable") && !st.Bool("login_captcha_enable")) {
		httpx.NotFound(c)
		return
	}
	ch, err := m.Svc.newChallenge(c.Request.Context(), c.ClientIP())
	respond(c, ch, err)
}

var challengeLimit = redis.NewScript(`
local n = redis.call("INCR", KEYS[1])
if n == 1 then redis.call("EXPIRE", KEYS[1], 60) end
return n
`)

func (s *Service) newChallenge(ctx context.Context, ip string) (*challenge, error) {
	limitKey := s.Cache.Key("captcha:limit:" + ip)
	hits, err := challengeLimit.Run(ctx, s.Cache, []string{limitKey}).Int()
	if err != nil {
		return nil, err
	}
	if hits > 30 {
		return nil, errTooMany
	}
	image, answer, err := captcha.NewImage()
	if err != nil {
		return nil, err
	}
	var raw [16]byte
	rand.Read(raw[:])
	id := hex.EncodeToString(raw[:])
	if err := s.Cache.Set(ctx, s.Cache.Key("captcha:answer:"+id), answer, 5*time.Minute).Err(); err != nil {
		return nil, err
	}
	return &challenge{ID: id, Image: image}, nil
}

// 本地验证码沿用 captcha 字段，格式为 id:answer。用 Redis 事务取出并删除，防止并发重放。
func (s *Service) checkLocal(ctx context.Context, response string) error {
	id, answer, ok := strings.Cut(response, ":")
	if !ok || len(id) != 32 {
		return errCaptcha
	}
	if _, err := hex.DecodeString(id); err != nil {
		return errCaptcha
	}
	key := s.Cache.Key("captcha:answer:" + id)
	pipe := s.Cache.TxPipeline()
	expected := pipe.Get(ctx, key)
	pipe.Del(ctx, key)
	if _, err := pipe.Exec(ctx); err != nil {
		if errors.Is(err, redis.Nil) {
			return errCaptcha
		}
		return err
	}
	if len(answer) > 16 || subtle.ConstantTimeCompare([]byte(expected.Val()), []byte(strings.ToUpper(strings.TrimSpace(answer)))) != 1 {
		return errCaptcha
	}
	return nil
}

func (s *Service) checkCaptcha(ctx context.Context, response string) error {
	if !s.Settings.Bool("recaptcha_enable") {
		return nil
	}
	return s.verifyCaptcha(ctx, response)
}

func (s *Service) verifyCaptcha(ctx context.Context, response string) error {
	if response == "" {
		return errCaptcha
	}
	switch s.Settings.String("captcha_provider") {
	case "google":
		if s.Captcha != nil && s.Captcha.Verify(ctx, s.Settings.String("recaptcha_key"), response) {
			return nil
		}
	case "turnstile":
		if s.Turnstile != nil && len(response) <= 2048 && s.Turnstile.Verify(ctx, s.Settings.String("turnstile_secret_key"), response) {
			return nil
		}
	case "local":
		return s.checkLocal(ctx, response)
	}
	return errCaptcha
}
