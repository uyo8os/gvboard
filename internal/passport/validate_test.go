package passport

import (
	"context"
	"strings"
	"testing"

	"gvboard/internal/setting"
)

func TestEmailFormat(t *testing.T) {
	good := []string{"a@example.com", "a.b+c@sub.example.co", "A_B-1@x.io"}
	for _, e := range good {
		if err := emailFormat(e, true); err != nil {
			t.Errorf("%q 应合法: %v", e, err)
		}
	}
	bad := []string{
		"plain", "@example.com", "a@", "a@localhost", "a@.com", "a@x..com", "a@x.com.",
		"名字 <a@x.com>", " a@x.com", "a b@x.com", "a@x.com\n",
	}
	for _, e := range bad {
		if err := emailFormat(e, true); err != errEmailFormat {
			t.Errorf("%q 应判定为格式错误，实际 %v", e, err)
		}
	}
	if err := emailFormat("", true); err != errEmailRequired {
		t.Errorf("空邮箱应提示不能为空，实际 %v", err)
	}
	long := strings.Repeat("a", 60) + "@x.com"
	if emailFormat(long, true) == nil {
		t.Error("注册时超过 64 个字符的邮箱应被拒绝")
	}
	if err := emailFormat(long, false); err != nil {
		t.Errorf("登录时不限制邮箱长度（与原项目一致）: %v", err)
	}
	if emailFormat("ü@x.com", true) == nil {
		t.Error("注册时非 ASCII 邮箱应被拒绝")
	}
}

func TestPasswordFormat(t *testing.T) {
	if passwordFormat("", 0) != errPasswordRequired {
		t.Error("空密码应提示不能为空")
	}
	if passwordFormat("1234567", 0) != errPasswordMin {
		t.Error("7 位密码应被拒绝")
	}
	if passwordFormat("密码密码密码密码", 0) != nil {
		t.Error("8 个中文字符应视为 8 位（与 Laravel 按字符计数一致）")
	}
	if passwordFormat(strings.Repeat("a", 65), 64) != errPasswordMin {
		t.Error("找回密码时超过 64 位应被拒绝")
	}
	if passwordFormat(strings.Repeat("a", 200), 0) != nil {
		t.Error("注册时不限制最大长度（与原项目一致）")
	}
}

func TestGmailAlias(t *testing.T) {
	cases := map[string]bool{"a.b@gmail.com": true, "a+b@x.com": true, "ab@x.com": false, "ab@x.y.com": false}
	for e, want := range cases {
		if gmailAlias(e) != want {
			t.Errorf("gmailAlias(%q) 应为 %v", e, want)
		}
	}
}

func TestQQNumericRegistration(t *testing.T) {
	svc := &Service{Settings: setting.NewStatic(nil)}
	if BuildSiteConfig(svc.Settings).Register.QQNumericOnly || svc.checkQQRegistration("alias@qq.com") != nil {
		t.Fatal("QQ restriction must be off by default")
	}
	svc.Settings = setting.NewStatic(map[string]any{"email_qq_numeric_only": 1})
	if !BuildSiteConfig(svc.Settings).Register.QQNumericOnly {
		t.Fatal("registration setting missing")
	}
	for _, email := range []string{"0@qq.com", "000123@QQ.COM", "12345678901234567890@Qq.com", "alias@vip.qq.com", "alias@notqq.com", "alias@qq.com.example", "a+b@example.com"} {
		if err := svc.checkQQRegistration(email); err != nil {
			t.Errorf("%s: %v", email, err)
		}
	}
	for _, email := range []string{"alias@qq.com", "123a@QQ.COM", "123.4@qq.com", "123+45@qQ.CoM", "123_4@qq.com", "123-4@qq.com"} {
		ctx := context.Background()
		_, err := svc.Register(ctx, RegisterInput{Email: email, Password: "password123"}, Client{})
		wantErr(t, err, errQQNumericOnly)
		for _, scene := range []string{"", SceneRegister} {
			wantErr(t, svc.SendEmailCode(ctx, EmailCodeInput{Email: email, Scene: scene}, Client{}), errQQNumericOnly)
		}
	}
	for _, email := range []string{"１２３@qq.com", "١٢٣@qq.com", "@qq.com", "12@34@qq.com"} {
		if err := emailFormat(email, true); err == nil {
			t.Errorf("invalid email accepted: %s", email)
		}
	}
}
