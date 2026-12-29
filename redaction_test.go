package bgcouriers_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/boxnow"
	"github.com/mgknetcom/laravel-bg-couriers-go/econt"
	"github.com/mgknetcom/laravel-bg-couriers-go/evropat"
	"github.com/mgknetcom/laravel-bg-couriers-go/expressone"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/testkit"
	"github.com/mgknetcom/laravel-bg-couriers-go/sameday"
	"github.com/mgknetcom/laravel-bg-couriers-go/speedy"
)

// No secret and no personal value may reach an error: its message, its fields or anything
// else it exposes. Errors end up in logs and error trackers.

var leaks = []string{"0888123456", "888123456", "+359888123456", "ivan.petrov@example.bg", "top-secret-password", "secret-user", "secret-api-key"}

func leakyCourier(name, url string) bg.Courier {
	options := []bg.Option{bg.WithRetries(0, 0), bg.WithTimeout(2 * time.Second), bg.WithCache(bg.NewMemoryCache())}
	switch name {
	case "econt":
		return econt.New(econt.Config{Username: "secret-user", Password: "top-secret-password", BaseURL: url}, options...)
	case "speedy":
		return speedy.New(speedy.Config{Username: "secret-user", Password: "top-secret-password", BaseURL: url}, options...)
	case "boxnow":
		return boxnow.New(boxnow.Config{ClientID: "client", ClientSecret: "top-secret-password", SandboxURL: url, OriginLocationID: "2"}, options...)
	case "sameday":
		return sameday.New(sameday.Config{Username: "secret-user", Password: "top-secret-password", BaseURL: url, PickupPointID: "1", ContactPersonID: "2", PUDOServiceID: "3", LockerServiceID: "4"}, options...)
	case "expressone":
		return expressone.New(expressone.Config{Username: "secret-user", Password: "top-secret-password", BaseURL: url}, options...)
	}

	return evropat.New(evropat.Config{APIKey: "secret-api-key", BaseURL: url, SenderDestinationID: "273"}, options...)
}

func exposed(err error) string {
	data, _ := json.Marshal(err)

	return err.Error() + " " + fmt.Sprintf("%+v %#v", err, err) + " " + string(data)
}

func echoingAnswer(status int) testkit.Answer {
	text := "Invalid receiver phone 0888123456 (+359 888 123 456) or email ivan.petrov@example.bg"

	return testkit.Value(map[string]any{
		"message": text, "errorMessage": text, "error": map[string]any{"message": text, "context": text},
		"errors": map[string]any{"phone": []string{text}, "email": []string{text}, "children": map[string]any{"phone": map[string]any{"errors": []string{text}}}},
		"type":   "ExInvalidParam", "status": 0, "error_code": "E1",
		"innerErrors": []any{map[string]any{"message": text, "fields": []string{"receiver.phone"}}},
	}, status)
}

func TestKeepsPhonesAndEmailsOutOfValidationErrors(t *testing.T) {
	for _, name := range names {
		for _, status := range []int{400, 422, 517, 200} {
			t.Run(fmt.Sprintf("%s/%d", name, status), func(t *testing.T) {
				server := testkit.New(t)
				server.Handle("*", testkit.Answer{Func: func(r *testkit.Request) testkit.Answer {
					for suffix, fixture := range logins {
						if strings.HasSuffix(r.Path, suffix) {
							return testkit.JSON(t, fixture)
						}
					}

					return echoingAnswer(status)
				}})
				request := testkit.OfficeToOffice("101", "102")
				request.Sender = bg.AtOffice("Иван Петров", "0888123456", "101")
				request.Sender.Email = "ivan.petrov@example.bg"
				request.Receiver = bg.AtOffice("Иван Петров", "0888123456", "102")
				if name == "boxnow" {
					request.Receiver = bg.AtLocker("Иван Петров", "0888123456", "4021")
				}
				request.Receiver.Email = "ivan.petrov@example.bg"

				_, err := leakyCourier(name, server.URL).CreateShipment(context.Background(), request)
				var e *bg.Error
				if !errors.As(err, &e) {
					t.Fatalf("expected an error, got %v", err)
				}
				for _, leak := range leaks {
					if strings.Contains(exposed(err), leak) {
						t.Fatalf("%q leaked: %s", leak, exposed(err))
					}
				}
			})
		}
	}
}

func TestKeepsCredentialsOutOfLoginErrors(t *testing.T) {
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			server := testkit.New(t)
			server.Handle("*", testkit.Value(map[string]any{"message": "Wrong login secret-user / top-secret-password / secret-api-key"}, 401))

			_, err := leakyCourier(name, server.URL).Track(context.Background(), "X1")
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, leak := range leaks {
				if strings.Contains(exposed(err), leak) {
					t.Fatalf("%q leaked: %s", leak, exposed(err))
				}
			}
		})
	}
}

func TestConfigsHideTheirSecrets(t *testing.T) {
	for _, cfg := range []any{
		econt.Config{Password: "top-secret-password"}, speedy.Config{Password: "top-secret-password"},
		boxnow.Config{ClientSecret: "top-secret-password"}, sameday.Config{Password: "top-secret-password"},
		expressone.Config{Password: "top-secret-password"}, evropat.Config{APIKey: "top-secret-password"},
	} {
		for _, text := range []string{fmt.Sprint(cfg), fmt.Sprintf("%v %+v %#v %s", cfg, cfg, cfg, cfg)} {
			if strings.Contains(text, "top-secret-password") || !strings.Contains(text, "[secret]") {
				t.Errorf("%T leaks: %s", cfg, text)
			}
		}
	}
}

func TestPrintingACourierNeverShowsItsSettings(t *testing.T) {
	for _, name := range names {
		c := leakyCourier(name, "http://127.0.0.1:1")
		text := fmt.Sprintf("%v %+v %#v %s", c, c, c, c)
		for _, leak := range leaks {
			if strings.Contains(text, leak) {
				t.Errorf("%s leaks %q: %s", name, leak, text)
			}
		}
	}
}
