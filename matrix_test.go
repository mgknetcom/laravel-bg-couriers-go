package bgcouriers_test

import (
	"context"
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

// The rules every courier follows: reads are retried on server errors and timeouts, writes
// (create, cancel, pickup) are sent exactly once and say that the outcome is unknown, and
// HTTP failures map to the same error kinds.

var names = []string{"econt", "speedy", "boxnow", "sameday", "expressone", "evropat"}

var logins = map[string]string{
	"/auth-sessions": "boxnow/auth.json",
	"/authenticate":  "sameday/auth.json",
	"/authorize":     "expressone/authorize.json",
	"/accesstoken":   "expressone/accesstoken.json",
}

func newCourier(name, url string, retries int) bg.Courier {
	options := []bg.Option{bg.WithRetries(retries, 0), bg.WithTimeout(2 * time.Second), bg.WithCache(bg.NewMemoryCache())}
	switch name {
	case "econt":
		return econt.New(econt.Config{Username: "econt-user", Password: "econt-secret", BaseURL: url}, options...)
	case "speedy":
		return speedy.New(speedy.Config{Username: "speedy-user", Password: "speedy-secret", BaseURL: url}, options...)
	case "boxnow":
		return boxnow.New(boxnow.Config{ClientID: "boxnow-client", ClientSecret: "boxnow-secret", SandboxURL: url, OriginLocationID: "2"}, options...)
	case "sameday":
		return sameday.New(sameday.Config{
			Username: "sameday-user", Password: "sameday-secret", BaseURL: url, PickupPointID: "11", ContactPersonID: "22",
			ServiceID: "7", LockerServiceID: "15", PUDOServiceID: "16",
		}, options...)
	case "expressone":
		return expressone.New(expressone.Config{Username: "exo-user", Password: "exo-secret", BaseURL: url}, options...)
	case "evropat":
		return evropat.New(evropat.Config{APIKey: "evropat-key", BaseURL: url, SenderDestinationID: "273"}, options...)
	}
	panic(name)
}

// everythingElse answers logins with their fixtures and everything else with answer.
func everythingElse(t *testing.T, name string, retries int, answer testkit.Answer) (bg.Courier, *testkit.Server) {
	t.Helper()
	server := testkit.New(t)
	server.Handle("*", testkit.Answer{Func: func(r *testkit.Request) testkit.Answer {
		for suffix, fixture := range logins {
			if strings.HasSuffix(r.Path, suffix) {
				return testkit.JSON(t, fixture)
			}
		}

		return answer
	}})

	return newCourier(name, server.URL, retries), server
}

func nonLogin(server *testkit.Server) int {
	n := 0
	for _, r := range server.Requests() {
		login := false
		for suffix := range logins {
			login = login || strings.HasSuffix(r.Path, suffix)
		}
		if !login {
			n++
		}
	}

	return n
}

func writes(c bg.Courier) map[string]func(context.Context) error {
	receiver := bg.AtAddress("Test Receiver", "0880000002", bg.Address{CityName: "Русе", PostCode: "7000", Street: "ул. Борисова", StreetNo: "1", CityID: "35"})
	contact := bg.AtAddress("Test Sender", "0880000001", bg.Address{CityName: "Русе", PostCode: "7000", Street: "ул. Борисова", StreetNo: "2", CityID: "35"})
	request := testkit.OfficeToOffice("101", "102")
	// An address sender, so no courier has to look up an office (a read) before the write.
	request.Sender, request.Receiver = contact, receiver
	if c.Name() == "boxnow" {
		request.Sender, request.Receiver = bg.AtOffice("Test Sender", "0880000001", "101"), bg.AtLocker("Test Receiver", "0880000002", "4021")
	}
	out := map[string]func(context.Context) error{
		"create": func(ctx context.Context) error { _, err := c.CreateShipment(ctx, request); return err },
		"cancel": func(ctx context.Context) error { return c.Cancel(ctx, "X1") },
	}
	if c.Supports(bg.CapPickup) {
		out["pickup"] = func(ctx context.Context) error {
			_, err := c.RequestPickup(ctx, bg.PickupRequest{Date: time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), TrackingNumbers: []string{"X1"}, Contact: &contact})
			return err
		}
	}

	return out
}

func courierError(t *testing.T, err error) *bg.Error {
	t.Helper()
	var e *bg.Error
	if !errors.As(err, &e) {
		t.Fatalf("expected a *bgcouriers.Error, got %T %v", err, err)
	}

	return e
}

func TestEveryWriteIsSentOnceAfterAServerError(t *testing.T) {
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			c, server := everythingElse(t, name, 2, testkit.Text(503, `{"message":"down"}`, "application/json"))
			for op, write := range writes(c) {
				before := nonLogin(server)
				e := courierError(t, write(context.Background()))
				if !errors.Is(e, bg.ErrUnavailable) || !e.OutcomeUnknown {
					t.Errorf("%s: %v should be unavailable with an unknown outcome", op, e)
				}
				if sent := nonLogin(server) - before; sent > 1 {
					t.Errorf("%s was sent %d times", op, sent)
				}
			}
		})
	}
}

func TestEveryWriteIsSentOnceAfterATimeout(t *testing.T) {
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			c, server := everythingElse(t, name, 2, testkit.Fail())
			for op, write := range writes(c) {
				before := nonLogin(server)
				e := courierError(t, write(context.Background()))
				if !e.OutcomeUnknown || !strings.Contains(e.Error(), "check before sending it again") {
					t.Errorf("%s: %v", op, e)
				}
				if sent := nonLogin(server) - before; sent > 1 {
					t.Errorf("%s was sent %d times", op, sent)
				}
			}
		})
	}
}

func TestReadsAreRetriedOnServerErrorsAsOftenAsConfigured(t *testing.T) {
	for _, name := range names {
		for _, retries := range []int{0, 2} {
			t.Run(fmt.Sprintf("%s/%d", name, retries), func(t *testing.T) {
				c, server := everythingElse(t, name, retries, testkit.Text(503, `{"message":"down"}`, "application/json"))
				if _, err := c.Track(context.Background(), "X1"); !errors.Is(err, bg.ErrUnavailable) {
					t.Fatalf("got %v", err)
				}
				if n := nonLogin(server); n != retries+1 {
					t.Fatalf("sent %d, want %d", n, retries+1)
				}
			})
		}
	}
}

func TestAReadTheCourierRejectedIsNotRetried(t *testing.T) {
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			c, server := everythingElse(t, name, 2, testkit.Text(400, `{"message":"bad"}`, "application/json"))
			_, err := c.Track(context.Background(), "X1")
			courierError(t, err)
			if n := nonLogin(server); n != 1 {
				t.Fatalf("sent %d", n)
			}
		})
	}
}

func TestReadsAreRetriedAgainAfterAFailedWrite(t *testing.T) {
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			c, server := everythingElse(t, name, 2, testkit.Text(503, `{"message":"down"}`, "application/json"))
			_ = c.Cancel(context.Background(), "X1")
			before := nonLogin(server)
			_, _ = c.Track(context.Background(), "X1")
			if n := nonLogin(server) - before; n != 3 {
				t.Fatalf("sent %d", n)
			}
		})
	}
}

func TestAServerErrorIsUnavailableAndSafeToRepeatForReads(t *testing.T) {
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			c, _ := everythingElse(t, name, 0, testkit.Text(500, `{"error":"boom"}`, "application/json"))
			_, err := c.Track(context.Background(), "X123")
			e := courierError(t, err)
			if !errors.Is(e, bg.ErrUnavailable) || e.Status != 500 || e.OutcomeUnknown || e.Courier != name {
				t.Fatalf("unexpected %+v", e)
			}
		})
	}
}

func TestAnHTMLGatewayPageIsUnavailable(t *testing.T) {
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			c, _ := everythingElse(t, name, 0, testkit.Text(502, "<html><body>502 Bad Gateway</body></html>", "text/html"))
			if _, err := c.Track(context.Background(), "X123"); !errors.Is(err, bg.ErrUnavailable) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestRefusedCredentialsAreAnAuthenticationError(t *testing.T) {
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			c, _ := everythingElse(t, name, 0, testkit.Text(401, `{"message":"Unauthorized"}`, "application/json"))
			if _, err := c.Track(context.Background(), "X123"); !errors.Is(err, bg.ErrAuthentication) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestAnAnswerThatIsNotJSONIsReportedInsteadOfReadAsEmpty(t *testing.T) {
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			c, _ := everythingElse(t, name, 0, testkit.Text(200, "<html>maintenance</html>", "text/html"))
			_, err := c.Track(context.Background(), "X123")
			if !errors.Is(err, bg.ErrUnavailable) || !strings.Contains(err.Error(), "not JSON") {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestAShipmentIsNeverReportedAsCreatedFromAnEmptyAnswer(t *testing.T) {
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			c, _ := everythingElse(t, name, 0, testkit.Text(200, "", ""))
			r := testkit.OfficeToOffice("101", "102")
			if name == "boxnow" {
				r = testkit.LockerRequest("4021")
			}
			_, err := c.CreateShipment(context.Background(), r)
			courierError(t, err)
		})
	}
}

func TestAnUnclearWriteHasAnUnknownOutcome(t *testing.T) {
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			c, _ := everythingElse(t, name, 0, testkit.Text(200, "<html>maintenance</html>", "text/html"))
			e := courierError(t, c.Cancel(context.Background(), "X123"))
			if !errors.Is(e, bg.ErrUnavailable) || !e.OutcomeUnknown {
				t.Fatalf("got %+v", e)
			}
		})
	}
}

func TestAppsCanSendRawWritesWithoutRetries(t *testing.T) {
	server := testkit.New(t)
	server.Handle("*", testkit.Text(502, "", ""))
	c := speedy.New(speedy.Config{Username: "u", Password: "p", BaseURL: server.URL}, bg.WithRetries(2, 0))

	if _, err := c.Call(bg.WithoutRetries(context.Background()), "pickup", nil); !errors.Is(err, bg.ErrUnavailable) || server.Count("") != 1 {
		t.Fatalf("got %v, %d requests", err, server.Count(""))
	}
}

func TestAReadIsRetriedAfterAServerErrorAndThenSucceeds(t *testing.T) {
	server := testkit.New(t)
	server.Handle("*", testkit.Text(503, "", ""), testkit.JSON(t, "econt/cities.json"))
	c := econt.New(econt.Config{Username: "u", Password: "p", BaseURL: server.URL}, bg.WithRetries(2, 0))

	if cities, err := c.Cities(context.Background(), "Русе", 5); err != nil || len(cities) == 0 || server.Count("") != 2 {
		t.Fatalf("got %v %v, %d requests", cities, err, server.Count(""))
	}
}

func TestEveryCourierHonoursACancelledContext(t *testing.T) {
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			c, _ := everythingElse(t, name, 2, testkit.JSON(t, "econt/cities.json"))
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_, err := c.Track(ctx, "X1")
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("got %v", err)
			}
		})
	}
}
