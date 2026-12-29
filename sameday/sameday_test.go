package sameday_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/testkit"
	"github.com/mgknetcom/laravel-bg-couriers-go/sameday"
)

func setup(t *testing.T, change ...func(*sameday.Config)) (*sameday.Courier, *testkit.Server) {
	t.Helper()
	server := testkit.New(t)
	cfg := sameday.Config{
		Username: "sameday-user", Password: "sameday-secret", BaseURL: server.URL,
		PickupPointID: "11", ContactPersonID: "22", ServiceID: "7", LockerServiceID: "15", PUDOServiceID: "16",
	}
	for _, f := range change {
		f(&cfg)
	}
	server.Handle("/api/authenticate", testkit.JSON(t, "sameday/auth.json"))

	return sameday.New(cfg, testkit.Options()...), server
}

func TestSupportsEverythingButStreetsAndASeparatePickup(t *testing.T) {
	c := sameday.New(sameday.Config{})
	if len(c.Capabilities()) != len(bg.AllCapabilities())-2 || c.Supports(bg.CapStreets) || !c.Limits().PickupWithShipment {
		t.Fatal("wrong capabilities")
	}
	_, err := c.RequestPickup(context.Background(), bg.PickupRequest{Date: time.Now()})
	if !errors.Is(err, bg.ErrUnsupported) || !strings.Contains(err.Error(), "Creating the AWB already books the collection") {
		t.Fatalf("got %v", err)
	}
}

func TestAuthenticatesWithHeadersAndSearchesCities(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/geolocation/city*", testkit.JSON(t, "sameday/cities.json"))

	cities, err := c.Cities(context.Background(), "Русе", 5)
	if err != nil || cities[0].ID != "2231" || cities[0].Region != "Русе" || cities[0].PostCode != "7000" {
		t.Fatalf("got %+v %v", cities, err)
	}
	login := server.Last(t, "authenticate")
	if login.Method != "POST" || login.Header.Get("X-AUTH-USERNAME") != "sameday-user" || login.Header.Get("X-AUTH-PASSWORD") != "sameday-secret" || login.Form().Get("remember_me") != "1" {
		t.Fatalf("unexpected login %+v", login)
	}
	search := server.Last(t, "city")
	if search.Query.Get("name") != "Русе" || search.Query.Get("countPerPage") != "5" || search.Header.Get("X-AUTH-TOKEN") != "fixture-token" {
		t.Fatalf("unexpected search %s", search.URL())
	}
}

func TestSearchesByPostCode(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/geolocation/city*", testkit.JSON(t, "sameday/cities.json"))

	_, _ = c.Cities(context.Background(), "7000", 20)
	if q := server.Last(t, "city").Query; q.Get("postalCode") != "7000" || q.Has("name") {
		t.Fatalf("got %v", q)
	}
}

func TestUsesTheLiveHostWhenSandboxIsOff(t *testing.T) {
	if !strings.Contains(sameday.LiveURL, "api.sameday.bg") || sameday.FromEnv(func(k string) string {
		return map[string]string{"SAMEDAY_SANDBOX": "false"}[k]
	}).Live != true {
		t.Fatal("SAMEDAY_SANDBOX=false must switch to the live host")
	}
}

func TestReadsAllPagesOfOOHLocationsAndSplitsPUDOAndEasybox(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/client/ooh-locations*", testkit.JSON(t, "sameday/ooh-page1.json"), testkit.JSON(t, "sameday/ooh-page2.json"))
	ctx := context.Background()

	lockers, _ := c.Lockers(ctx, "")
	offices, _ := c.Offices(ctx, "Русе")
	byPostCode, _ := c.Offices(ctx, "7000")
	none, _ := c.Offices(ctx, "Варна")
	if len(lockers) != 1 || lockers[0].ID != "1001" || !lockers[0].IsLocker() || !testkit.Equal(lockers[0].WorkingHours, map[string]string{"mon": "00:00-23:59", "sun": "00:00-23:59"}) {
		t.Fatalf("unexpected %+v", lockers)
	}
	if len(offices) != 1 || offices[0].ID != "2002" || !testkit.Equal(offices[0].WorkingHours, map[string]string{"mon": "09:00-19:00", "sat": "10:00-14:00"}) || len(byPostCode) != 1 || len(none) != 0 {
		t.Fatalf("unexpected %+v", offices)
	}
	if n := server.Count(""); n != 3 {
		t.Fatalf("sent %d", n)
	}
}

func TestEstimatesTheCostOfALockerShipment(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/awb/estimate-cost", testkit.JSON(t, "sameday/estimate.json"))
	r := testkit.OfficeToOffice("9035", "1127")
	r.Receiver = bg.AtLocker("Test Receiver", "0880000002", "1001")

	q, err := c.Quote(context.Background(), r)
	if err != nil || q.Total.Cents != 490 || q.ServiceCode != "15" || q.HasBreakdown() {
		t.Fatalf("got %+v %v", q, err)
	}
	req := server.Last(t, "estimate-cost")
	form := req.Form()
	if !strings.HasPrefix(req.Header.Get("Content-Type"), "application/x-www-form-urlencoded") || form.Get("pickupPoint") != "11" || form.Get("contactPerson") != "22" ||
		form.Get("service") != "15" || form.Get("cashOnDelivery") != "25.5" || form.Get("insuredValue") != "25.5" || form.Get("awbPayment") != "1" || form.Has("lockerLastMile") {
		t.Fatalf("unexpected %v", form)
	}
}

func TestCreatesAnAWBToALocker(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/awb", testkit.JSON(t, "sameday/awb.json"))
	r := testkit.OfficeToOffice("9035", "1127")
	r.Receiver = bg.AtLocker("Test Receiver", "0880000002", "1001")
	r.Receiver.Email = "r@example.test"

	s, err := c.CreateShipment(context.Background(), r)
	if err != nil || s.TrackingNumber != "4EMGBG1234567" || !testkit.Equal(s.ParcelIDs, []string{"4EMGBG1234567001"}) || s.Price.Total.Cents != 490 || !strings.Contains(s.LabelURL, "/api/awb/download/") {
		t.Fatalf("got %+v %v", s, err)
	}
	form := server.Last(t, "/api/awb").Form()
	if form.Get("lockerLastMile") != "1001" || form.Get("clientInternalReference") != "ORDER-1" || form.Get("awbRecipient[name]") != "Test Receiver" ||
		form.Get("awbRecipient[phoneNumber]") != "0880000002" || form.Get("awbRecipient[email]") != "r@example.test" || form.Get("parcels[0][weight]") != "1.5" || form.Has("parcels[0][width]") {
		t.Fatalf("unexpected %v", form)
	}
}

func TestCreatesAnAWBToAPUDOPointAndToAnAddress(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/awb", testkit.JSON(t, "sameday/awb.json"))
	ctx := context.Background()
	pudo := testkit.OfficeToOffice("9035", "1127")
	pudo.Receiver = bg.AtOffice("R", "0880000002", "2002")
	door := testkit.AddressRequest()
	door.Receiver = bg.AtAddress("R", "0880000002", bg.Address{CityName: "Русе", PostCode: "7000", Street: "ул. Борисова", StreetNo: "10", Region: "Русе"})

	_, _ = c.CreateShipment(ctx, pudo)
	if form := server.Last(t, "/api/awb").Form(); form.Get("oohLastMile") != "2002" || form.Get("service") != "16" {
		t.Fatalf("unexpected %v", form)
	}
	_, _ = c.CreateShipment(ctx, door)
	form := server.Last(t, "/api/awb").Form()
	if form.Get("service") != "7" || form.Get("awbRecipient[cityString]") != "Русе" || form.Get("awbRecipient[countyString]") != "Русе" ||
		form.Get("awbRecipient[address]") != "ул. Борисова 10" || form.Get("awbRecipient[postalCode]") != "7000" ||
		form.Get("parcels[0][weight]") != "2" || form.Get("parcels[0][width]") != "30" || form.Get("parcels[0][length]") != "10" || form.Get("parcels[0][height]") != "20" {
		t.Fatalf("unexpected %v", form)
	}
}

func TestNeedsThePickupPointID(t *testing.T) {
	c, _ := setup(t, func(cfg *sameday.Config) { cfg.PickupPointID = "" })

	if _, err := c.CreateShipment(context.Background(), testkit.AddressRequest()); !errors.Is(err, bg.ErrMissingConfig) || !strings.Contains(err.Error(), "pickup_point_id") {
		t.Fatalf("got %v", err)
	}
}

func TestDownloadsTheLabel(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/awb/download/4EMGBG1234567/A6", testkit.PDF(t, "sameday/label.pdf"))

	if label, err := c.Label(context.Background(), "4EMGBG1234567", ""); err != nil || !label.IsPDF() {
		t.Fatalf("got %v", err)
	}
}

func TestDownloadsOneLabelPerAWBInTheSizeAskedFor(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/awb/download/*", testkit.PDF(t, "sameday/label.pdf"))

	labels, _ := c.Labels(context.Background(), []string{"AWB1", "AWB2"}, bg.A4)
	if len(labels) != 2 || !testkit.Equal(labels[1].Covers(), []string{"AWB2"}) || server.Last(t, "download").Path != "/api/awb/download/AWB2/A4" {
		t.Fatalf("got %+v", labels)
	}
}

func TestTracksAnAWBOldestFirst(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/client/awb/4EMGBG1234567/status", testkit.JSON(t, "sameday/status.json"))

	events, err := c.Track(context.Background(), "4EMGBG1234567")
	if err != nil {
		t.Fatal(err)
	}
	var statuses []bg.TrackingStatus
	for _, e := range events {
		statuses = append(statuses, e.Status)
	}
	if !testkit.Equal(statuses, []bg.TrackingStatus{bg.StatusCreated, bg.StatusInTransit, bg.StatusOutForDelivery, bg.StatusDelivered}) ||
		events[3].Description != "Пратката е доставена" || events[3].Code != "9" || events[1].Location != "София хъб" {
		t.Fatalf("unexpected %+v", events)
	}
}

func TestCancelsAnAWB(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/awb/4EMGBG1234567", testkit.Text(204, "", ""))

	if err := c.Cancel(context.Background(), "4EMGBG1234567"); err != nil {
		t.Fatal(err)
	}
	if r := server.Last(t, "/api/awb/"); r.Method != "DELETE" || r.Path != "/api/awb/4EMGBG1234567" {
		t.Fatalf("got %s %s", r.Method, r.Path)
	}
}

func TestFlattensFormErrorsAndHidesPhoneNumbers(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/awb", testkit.JSON(t, "sameday/error-validation.json", 400))

	_, err := c.CreateShipment(context.Background(), testkit.AddressRequest())
	var e *bg.Error
	if !errors.As(err, &e) || !errors.Is(err, bg.ErrValidation) {
		t.Fatalf("got %v", err)
	}
	if len(e.Fields) != 2 || e.Fields[0].Field != "awbRecipient.phoneNumber" || e.Fields[1].Field != "service" ||
		strings.Contains(e.Fields[0].Message, "0880000002") || !strings.Contains(err.Error(), "Validation Failed") || strings.Contains(err.Error(), "0880000002") {
		t.Fatalf("unexpected %+v", e)
	}
}

func TestLogsInAgainWhenTheTokenExpired(t *testing.T) {
	c, server := setup(t)
	server.Reset()
	server.Handle("/api/authenticate",
		testkit.Value(map[string]any{"token": "old", "expire_at": "2099-01-01 00:00"}),
		testkit.Value(map[string]any{"token": "new", "expire_at": "2099-01-01 00:00"}))
	server.Handle("/api/geolocation/city*", testkit.Value(map[string]any{"message": "Expired token"}, 401), testkit.JSON(t, "sameday/cities.json"))

	cities, err := c.Cities(context.Background(), "Русе", 20)
	if err != nil || len(cities) != 1 || server.Last(t, "city").Header.Get("X-AUTH-TOKEN") != "new" {
		t.Fatalf("got %v %v", cities, err)
	}
}

func TestFailsClearlyOnWrongCredentials(t *testing.T) {
	c, server := setup(t)
	server.Reset()
	server.Handle("/api/authenticate", testkit.Value(map[string]any{"code": 401, "message": "Bad credentials"}, 401))

	if _, err := c.Cities(context.Background(), "Русе", 20); !errors.Is(err, bg.ErrAuthentication) {
		t.Fatalf("got %v", err)
	}
}

func TestMapsStatusesByTheirWords(t *testing.T) {
	cases := map[[3]string]bg.TrackingStatus{
		{"AWB анулиран"}:                bg.StatusCancelled,
		{"", "Returned to sender"}:      bg.StatusReturned,
		{"Отказана от получател"}:       bg.StatusRefused,
		{"Неуспешна доставка"}:          bg.StatusFailedAttempt,
		{"Livrat"}:                      bg.StatusDelivered,
		{"Пратката е в easybox"}:        bg.StatusAtOffice,
		{"", "", "Out for delivery"}:    bg.StatusOutForDelivery,
		{"AWB created"}:                 bg.StatusCreated,
		{"Пратката е напуснала склада"}: bg.StatusInTransit,
		{}: bg.StatusUnknown,
	}
	for in, want := range cases {
		if got := sameday.MapStatus(in[0], in[1], in[2]); got != want {
			t.Errorf("%v: got %s, want %s", in, got, want)
		}
	}
}
