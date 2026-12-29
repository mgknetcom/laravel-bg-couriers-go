package bgcouriers_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/testkit"
)

func TestConvertsMoneyWithoutFloatDrift(t *testing.T) {
	for in, want := range map[string]int64{"4.21": 421, "19.99": 1999, "12.345": 1235, "0.005": 1, "-1.005": -101, "7": 700, " 3.5 ": 350} {
		if got, ok := bg.CentsFromDecimal(in); !ok || got != want {
			t.Errorf("%q: got %d %v, want %d", in, got, ok, want)
		}
	}
	if _, ok := bg.CentsFromDecimal("abc"); ok {
		t.Error("abc is not an amount")
	}
	if got := bg.CentsFromFloat(0.1 + 0.2); got != 30 {
		t.Errorf("got %d", got)
	}
	if bg.CentsToFloat(2550) != 25.5 || bg.FormatCents(5) != "0.05" || bg.FormatCents(123456) != "1234.56" || bg.FormatCents(-5) != "-0.05" {
		t.Error("formatting is wrong")
	}
}

func TestNormalisesBulgarianPhoneNumbers(t *testing.T) {
	for in, want := range map[string]string{
		"0888 123 456": "+359888123456", "00359888123456": "+359888123456", "359888123456": "+359888123456",
		"+40 722 123 456": "+40722123456",
	} {
		if got := bg.InternationalPhone(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
	if got := bg.CleanPhone("(0888) 123-456"); got != "0888123456" {
		t.Errorf("got %q", got)
	}
}

func TestHidesPhonesAndEmailsInText(t *testing.T) {
	got := bg.RedactText("Call +359 888 123 456 or 0888-123-457, write to ivan.petrov@example.test. Order 12345.")
	if got != "Call ***456 or ***457, write to [email]. Order 12345." {
		t.Fatalf("got %q", got)
	}
}

func TestHidesSecretsAndPersonalDataInMaps(t *testing.T) {
	clean := bg.RedactMap(map[string]any{
		"userName": "shop",
		"password": "secret",
		"label": map[string]any{
			"receiverClient":      map[string]any{"name": "Иван Петров", "phones": []any{"0888123456"}},
			"weight":              1.5,
			"shipmentDescription": "Call 0888123456",
			"keepUpright":         true,
		},
	})
	want := map[string]any{
		"userName": "[secret]",
		"password": "[secret]",
		"label": map[string]any{
			"receiverClient":      map[string]any{"name": "[redacted]", "phones": "[redacted]"},
			"weight":              1.5,
			"shipmentDescription": "Call ***456",
			"keepUpright":         true,
		},
	}
	if !testkit.Equal(clean, want) {
		t.Fatalf("got %v", clean)
	}
}

func TestRedactsEverySecretKeyAtAnyDepth(t *testing.T) {
	data := bg.RedactMap(map[string]any{
		"password": "p", "clientKey": "k", "api_key": "k", "X-Access-Token": "t", "authorization_code": "c",
		"nested": map[string]any{"deeper": map[string]any{"token": "t", "phone": "0888123456", "email": "a@b.bg", "ok": "Русе"}},
		"note":   "call 0888 123 456 or a@b.bg",
	})
	deeper := testkit.Get(data, "nested", "deeper").(map[string]any)
	for _, key := range []string{"password", "clientKey", "api_key", "X-Access-Token", "authorization_code"} {
		if data[key] != "[secret]" {
			t.Errorf("%s = %v", key, data[key])
		}
	}
	if deeper["token"] != "[secret]" || deeper["phone"] != "[redacted]" || deeper["email"] != "[redacted]" || deeper["ok"] != "Русе" || data["note"] != "call ***456 or [email]" {
		t.Fatalf("got %v", data)
	}
}

func TestRedactsFieldErrorsToo(t *testing.T) {
	e := bg.NewError("econt", bg.ErrValidation, "Bad phone 0888123456")
	e.Fields = []bg.FieldError{{Field: "phone", Message: "Bad phone 0888123456"}}
	if e.Error() != "[econt] Bad phone ***456" {
		t.Fatalf("got %q", e.Error())
	}
}

func TestErrorsMatchTheirKindAndContextCauses(t *testing.T) {
	e := bg.NewError("speedy", bg.ErrUnavailable, "down").WithCause(context.DeadlineExceeded)
	if !errors.Is(e, bg.ErrUnavailable) || !errors.Is(e, context.DeadlineExceeded) || errors.Is(e, bg.ErrValidation) {
		t.Fatal("wrong matching")
	}
	if e.WithCause(errors.New("dial tcp 1.2.3.4: secret in the URL")) != e || errors.Unwrap(errors.New("x")) != nil {
		t.Fatal("unexpected")
	}
	u := bg.Unsupported("boxnow", bg.CapQuote, "No price API.")
	if !errors.Is(u, bg.ErrUnsupported) || !strings.Contains(u.Error(), `"quote"`) || !strings.Contains(u.Error(), "Check Supports first") {
		t.Fatalf("got %v", u)
	}
}

func TestOnlyContextErrorsAreKeptAsCauses(t *testing.T) {
	e := bg.NewError("speedy", bg.ErrUnavailable, "down").WithCause(errors.New("Post https://api.example/?clientKey=secret"))
	for _, err := range e.Unwrap() {
		if strings.Contains(err.Error(), "secret") {
			t.Fatal("an HTTP error must never be kept")
		}
	}
}

func TestMemoryCacheExpiresAndForgets(t *testing.T) {
	ctx := context.Background()
	c := bg.NewMemoryCache()
	_ = c.Put(ctx, "a", []byte("1"), time.Hour)
	_ = c.Put(ctx, "b", []byte("2"), time.Nanosecond)
	_ = c.Put(ctx, "c", []byte("3"), 0)
	time.Sleep(time.Millisecond)
	if v, ok, _ := c.Get(ctx, "a"); !ok || string(v) != "1" {
		t.Fatal("a must be kept")
	}
	if _, ok, _ := c.Get(ctx, "b"); ok {
		t.Fatal("b must expire")
	}
	if _, ok, _ := c.Get(ctx, "c"); ok {
		t.Fatal("a zero TTL stores nothing")
	}
	_ = c.Forget(ctx, "a")
	if _, ok, _ := c.Get(ctx, "a"); ok {
		t.Fatal("a must be forgotten")
	}
}

func TestSettingsHaveThePHPDefaults(t *testing.T) {
	s := bg.NewSettings()
	if s.Timeout != 20*time.Second || s.ListTimeout != 120*time.Second || s.Retries != 2 || s.RetryWait != 300*time.Millisecond ||
		!s.CacheLists || s.CacheTTL != 24*time.Hour || s.Currency != "EUR" || s.Cache == nil {
		t.Fatalf("got %+v", s)
	}
	s = bg.NewSettings(bg.WithoutListCache(), bg.WithRetries(0, 0), bg.WithTimeout(time.Second), bg.WithCacheTTL(time.Minute))
	if s.CacheLists || s.Retries != 0 || s.Timeout != time.Second || s.CacheTTL != time.Minute {
		t.Fatalf("got %+v", s)
	}
}

func TestErrorsEncodeWithoutTheirCause(t *testing.T) {
	data, err := json.Marshal(bg.NewError("econt", bg.ErrValidation, "bad").WithCause(context.Canceled))
	if err != nil || strings.Contains(string(data), "cause") {
		t.Fatalf("got %s %v", data, err)
	}
}
