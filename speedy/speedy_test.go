package speedy_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/testkit"
	"github.com/mgknetcom/laravel-bg-couriers-go/speedy"
)

func setup(t *testing.T, change ...func(*speedy.Config)) (*speedy.Courier, *testkit.Server) {
	t.Helper()
	server := testkit.New(t)
	cfg := speedy.Config{Username: "speedy-user", Password: "speedy-secret", BaseURL: server.URL + "/v1"}
	for _, f := range change {
		f(&cfg)
	}

	return speedy.New(cfg, testkit.Options()...), server
}

func credentials(r *testkit.Request) bool {
	body := r.JSON()

	return body["userName"] == "speedy-user" && body["password"] == "speedy-secret" && body["language"] == "BG"
}

func TestSupportsEveryOperation(t *testing.T) {
	if n := len(speedy.New(speedy.Config{}).Capabilities()); n != len(bg.AllCapabilities()) {
		t.Fatalf("got %d", n)
	}
}

func TestNeedsAPassword(t *testing.T) {
	c := speedy.New(speedy.Config{Username: "u"})
	if _, err := c.Cities(context.Background(), "Русе", 5); !errors.Is(err, bg.ErrMissingConfig) || !strings.Contains(err.Error(), "speedy.password") {
		t.Fatalf("got %v", err)
	}
}

func TestFindsSitesByNameAndByPostCode(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/location/site", testkit.JSON(t, "speedy/sites.json"))

	cities, err := c.Cities(context.Background(), "Русе", 20)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = c.Cities(context.Background(), "7000", 20)
	if len(cities) != 1 || cities[0].ID != "63427" || cities[0].Name != "РУСЕ" || cities[0].PostCode != "7000" || cities[0].Municipality != "РУСЕ" || !strings.Contains(string(cities[0].Raw), `"servingDays":"1111110"`) {
		t.Fatalf("unexpected %+v", cities)
	}
	server.Find(t, func(r *testkit.Request) bool {
		return credentials(r) && r.JSON()["countryId"] == 100.0 && r.JSON()["name"] == "Русе"
	})
	server.Find(t, func(r *testkit.Request) bool { return r.JSON()["postCode"] == "7000" && r.JSON()["name"] == nil })
}

func TestSplitsOfficesAndAPTLockersAndLoadsTheListOnce(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/location/office", testkit.JSON(t, "speedy/offices.json"))
	ctx := context.Background()

	offices, _ := c.Offices(ctx, "63427")
	lockers, _ := c.Lockers(ctx, "63427")
	none, _ := c.Offices(ctx, "1")
	want := map[string]string{"mon": "09:00-18:00", "tue": "09:00-18:00", "wed": "09:00-18:00", "thu": "09:00-18:00", "fri": "09:00-18:00", "sat": "09:00-13:00"}
	if len(offices) != 1 || offices[0].ID != "700" || offices[0].CityName != "РУСЕ" || *offices[0].Latitude != 43.8486 || *offices[0].Longitude != 25.9708 || !testkit.Equal(offices[0].WorkingHours, want) {
		t.Fatalf("unexpected %+v", offices)
	}
	if len(lockers) != 1 || lockers[0].ID != "7015" || !lockers[0].IsLocker() || lockers[0].WorkingHours["sun"] != "00:00-23:59" || len(none) != 0 {
		t.Fatalf("unexpected %+v", lockers)
	}
	if n := server.Count(""); n != 1 {
		t.Fatalf("sent %d", n)
	}
	if r := server.Last(t, "office").JSON(); r["countryId"] != 100.0 || r["siteId"] != nil {
		t.Fatalf("unexpected %v", r)
	}
}

func TestCalculatesAnOfficePriceWithItsBreakdown(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/calculate", testkit.JSON(t, "speedy/calculate.json"))
	r := testkit.OfficeToOffice("700", "7015")
	r.Payer = bg.PayerReceiver

	q, err := c.Quote(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	withVAT := func(l *bg.PriceLine) int64 { m, _ := l.WithVAT(); return m.Cents }
	if q.Total.Cents != 552 || q.Total.Currency != "EUR" || q.ServiceCode != "505" || q.ExpectedDelivery != "2026-12-30" ||
		q.Delivery.Amount.Cents != 400 || *q.Delivery.VATPercent != 20 || withVAT(q.Delivery) != 480 ||
		q.CODFee.Amount.Cents != 50 || withVAT(q.CODFee) != 60 || q.InsuranceFee.Amount.Cents != 10 || withVAT(q.InsuranceFee) != 12 || q.VAT.Cents != 92 {
		t.Fatalf("unexpected %+v", q)
	}
	body := server.Last(t, "calculate").JSON()
	if !credentials(server.Last(t, "calculate")) ||
		!testkit.Equal(body["sender"], map[string]any{"dropoffOfficeId": 700}) ||
		!testkit.Equal(body["recipient"], map[string]any{"privatePerson": true, "pickupOfficeId": 7015}) ||
		!testkit.Equal(testkit.Get(body, "service", "serviceIds"), []int{505}) ||
		!testkit.Equal(testkit.Get(body, "service", "additionalServices", "cod"), map[string]any{"amount": 25.5, "currencyCode": "EUR"}) ||
		!testkit.Equal(testkit.Get(body, "service", "additionalServices", "declaredValue"), map[string]any{"amount": 25.5}) ||
		!testkit.Equal(body["content"], map[string]any{"parcelsCount": 1, "totalWeight": 1.5}) ||
		!testkit.Equal(body["payment"], map[string]any{"courierServicePayer": "RECIPIENT"}) {
		t.Fatalf("unexpected body %v", body)
	}
}

func TestKeepsAZeroVATRateAndLeavesPartsWithoutDetailsNil(t *testing.T) {
	c, server := setup(t)
	answer := testkit.FixtureMap(t, "speedy/calculate.json")
	price := testkit.Get(answer, "calculations", 0, "price").(map[string]any)
	price["details"] = map[string]any{"net": map[string]any{"amount": 4.6, "vatPercent": 0.0}, "codPremium": map[string]any{"vatPercent": 0.2}}
	price["vat"] = 0
	server.Handle("/v1/calculate", testkit.Value(answer))

	q, _ := c.Quote(context.Background(), testkit.OfficeToOffice("700", "7015"))
	m, _ := q.Delivery.WithVAT()
	if q.Delivery.Amount.Cents != 460 || *q.Delivery.VATPercent != 0 || m.Cents != 460 || q.CODFee != nil || q.InsuranceFee != nil || q.VAT == nil || q.VAT.Cents != 0 {
		t.Fatalf("unexpected %+v", q)
	}

	delete(price, "vat")
	price["details"] = map[string]any{"net": map[string]any{"amount": 4.6}}
	server.Reset().Handle("/v1/calculate", testkit.Value(answer))
	q, _ = c.Quote(context.Background(), testkit.OfficeToOffice("700", "7015"))
	if q.Delivery.VATPercent != nil || q.VAT != nil {
		t.Fatalf("unexpected %+v", q)
	}
}

func TestUsesTheAddressLocationForDoorQuotes(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/calculate", testkit.JSON(t, "speedy/calculate.json"))
	r := testkit.AddressRequest()
	r.ServiceCode = "412"

	_, _ = c.Quote(context.Background(), r)
	body := server.Last(t, "calculate").JSON()
	if !testkit.Equal(body["recipient"], map[string]any{"privatePerson": true, "addressLocation": map[string]any{"countryId": 100, "siteId": 35}}) ||
		!testkit.Equal(testkit.Get(body, "service", "serviceIds"), []int{412}) || testkit.Get(body, "service", "additionalServices") != nil {
		t.Fatalf("unexpected %v", body)
	}
}

func TestReportsACalculationErrorWithTheFieldPath(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/calculate", testkit.JSON(t, "speedy/calculate-error.json"))

	_, err := c.Quote(context.Background(), testkit.OfficeToOffice("700", "7015"))
	var e *bg.Error
	if !errors.As(err, &e) || !errors.Is(err, bg.ErrValidation) || e.Code != "410" ||
		!testkit.Equal(e.Fields, []bg.FieldError{{Field: "$.service.additionalServices.cod.amount", Message: "Наложеният платеж надвишава позволената сума"}}) {
		t.Fatalf("got %v %+v", err, e)
	}
}

func TestCreatesAShipmentToAnAddress(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/shipment", testkit.JSON(t, "speedy/shipment.json"))
	r := testkit.AddressRequest()
	r.Reference = "ORDER-7"

	s, err := c.CreateShipment(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if s.TrackingNumber != "61234567890" || !testkit.Equal(s.ParcelIDs, []string{"61234567890"}) || s.Price.Total.Cents != 552 || s.Price.VAT.Cents != 92 || s.Price.Delivery.Amount.Cents != 400 {
		t.Fatalf("unexpected %+v", s)
	}
	body := server.Last(t, "shipment").JSON()
	checks := map[string]bool{
		"credentials": credentials(server.Last(t, "shipment")),
		"sender":      testkit.Equal(body["sender"], map[string]any{"phone1": map[string]any{"number": "0880000001"}, "privatePerson": true, "clientName": "Test Sender", "dropoffOfficeId": 9035}),
		"address":     testkit.Equal(testkit.Get(body, "recipient", "address"), map[string]any{"countryId": 100, "siteId": 35, "streetName": "ул. Александровска", "streetNo": "1", "floorNo": "2"}),
		"parcels":     testkit.Equal(testkit.Get(body, "content", "parcels"), []any{map[string]any{"seqNo": 1, "weight": 2.0, "size": map[string]any{"width": 30, "height": 20, "depth": 10}}}),
		"package":     testkit.Get(body, "content", "package") == "BOX",
		"ref1":        body["ref1"] == "ORDER-7",
		"payment":     testkit.Equal(body["payment"], map[string]any{"courierServicePayer": "RECIPIENT"}),
	}
	for name, ok := range checks {
		if !ok {
			t.Errorf("%s is wrong in %v", name, body)
		}
	}
}

func TestSendsTheContractClientAsSender(t *testing.T) {
	c, server := setup(t, func(cfg *speedy.Config) { cfg.ClientID = "123456" })
	server.Handle("/v1/shipment", testkit.JSON(t, "speedy/shipment.json"))
	r := testkit.OfficeToOffice("700", "7015")
	r.Receiver = bg.Party{Name: "Test Receiver", Phone: "0880000002", CompanyName: "Firma OOD", OfficeID: "7015"}
	r.Parcels = []bg.Parcel{{WeightKg: 1}, {WeightKg: 2}}

	if _, err := c.CreateShipment(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	body := server.Last(t, "shipment").JSON()
	if !testkit.Equal(body["sender"], map[string]any{"clientId": 123456, "phone1": map[string]any{"number": "0880000001"}, "dropoffOfficeId": 700}) ||
		testkit.Get(body, "recipient", "privatePerson") != false || testkit.Get(body, "recipient", "clientName") != "Firma OOD" ||
		testkit.Get(body, "recipient", "contactName") != "Test Receiver" || len(testkit.Get(body, "content", "parcels").([]any)) != 2 ||
		!testkit.Equal(body["payment"], map[string]any{"courierServicePayer": "SENDER"}) {
		t.Fatalf("unexpected %v", body)
	}
}

func TestSendsBuildingDetailsAndTheStreetID(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/shipment", testkit.JSON(t, "speedy/shipment.json"))
	r := testkit.AddressRequest()
	r.Receiver = bg.AtAddress("Test Receiver", "0880000002", bg.Address{CityName: "София", StreetNo: "33", Block: "12", Entrance: "Б", Floor: "3", Apartment: "45", Note: "звънец 45", CityID: "68134", StreetID: "3065"})

	_, _ = c.CreateShipment(context.Background(), r)
	address := testkit.Get(server.Last(t, "shipment").JSON(), "recipient", "address").(map[string]any)
	if address["streetId"] != 3065.0 || address["streetName"] != nil || address["blockNo"] != "12" || address["entranceNo"] != "Б" ||
		address["floorNo"] != "3" || address["apartmentNo"] != "45" || address["addressNote"] != "звънец 45" {
		t.Fatalf("unexpected %v", address)
	}
}

func TestSendsEveryParcelWithItsOwnWeight(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/shipment", testkit.JSON(t, "speedy/shipment.json"))
	r := testkit.OfficeToOffice("9035", "1127")
	r.Parcels = []bg.Parcel{{WeightKg: 1.5}, {WeightKg: 2.5, WidthCm: 30, HeightCm: 20, LengthCm: 10}}

	_, _ = c.CreateShipment(context.Background(), r)
	parcels := testkit.Get(server.Last(t, "shipment").JSON(), "content", "parcels").([]any)
	if len(parcels) != 2 || testkit.Get(parcels, 1, "weight") != 2.5 {
		t.Fatalf("unexpected %v", parcels)
	}
}

func TestSearchesStreetsOfASite(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/location/street", testkit.JSON(t, "speedy/streets.json"))

	streets, _ := c.Streets(context.Background(), "68134", "чер", 20)
	if len(streets) != 2 || streets[0].ID != "3065" || streets[0].Name != "ул. ЧЕРКОВНА" {
		t.Fatalf("unexpected %+v", streets)
	}
	if body := server.Last(t, "street").JSON(); body["siteId"] != 68134.0 || body["name"] != "чер" {
		t.Fatalf("unexpected %v", body)
	}
}

func TestDownloadsAPDFLabel(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/print", testkit.PDF(t, "speedy/label.pdf"))

	label, err := c.Label(context.Background(), "61234567890", "")
	if err != nil || !label.IsPDF() {
		t.Fatalf("got %v", err)
	}
	body := server.Last(t, "print").JSON()
	if body["paperSize"] != "A6" || !testkit.Equal(body["parcels"], []any{map[string]any{"parcel": map[string]any{"id": "61234567890"}}}) {
		t.Fatalf("unexpected %v", body)
	}
}

func TestPrintsManyLabelsInOneRequest(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/print", testkit.PDF(t, "speedy/label.pdf"))

	labels, _ := c.Labels(context.Background(), []string{"299999990", "299999991"}, bg.A4)
	if len(labels) != 1 || !labels[0].IsPDF() || !testkit.Equal(labels[0].Covers(), []string{"299999990", "299999991"}) {
		t.Fatalf("unexpected %+v", labels)
	}
	if body := server.Last(t, "print").JSON(); server.Count("") != 1 || body["paperSize"] != "A4" || len(body["parcels"].([]any)) != 2 {
		t.Fatalf("unexpected %v", body)
	}
}

func TestTurnsAJSONAnswerFromPrintIntoAnError(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/print", testkit.JSON(t, "speedy/error-validation.json"))

	if _, err := c.Label(context.Background(), "1", ""); !errors.Is(err, bg.ErrValidation) || !strings.Contains(err.Error(), "Невалидно населено място") {
		t.Fatalf("got %v", err)
	}
}

func TestMapsTrackingOperationCodes(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/track", testkit.JSON(t, "speedy/track.json"))

	events, err := c.Track(context.Background(), "61234567890")
	if err != nil {
		t.Fatal(err)
	}
	var statuses []bg.TrackingStatus
	for _, e := range events {
		statuses = append(statuses, e.Status)
	}
	if !testkit.Equal(statuses, []bg.TrackingStatus{bg.StatusCreated, bg.StatusInTransit, bg.StatusAtOffice, bg.StatusDelivered}) ||
		events[3].Code != "-14" || events[3].Location != "СОФИЯ" || events[3].OccurredAt.Format(time.RFC3339) != "2026-12-30T15:20:00+02:00" {
		t.Fatalf("unexpected %+v", events)
	}
}

func TestCancelsAShipment(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/shipment/cancel", testkit.JSON(t, "speedy/cancel.json"))

	if err := c.Cancel(context.Background(), "61234567890"); err != nil {
		t.Fatal(err)
	}
	if body := server.Last(t, "cancel").JSON(); body["shipmentId"] != "61234567890" || body["comment"] == "" {
		t.Fatalf("unexpected %v", body)
	}
}

func TestBooksAPickupForTheGivenShipments(t *testing.T) {
	c, server := setup(t)
	server.Handle("/v1/pickup", testkit.JSON(t, "speedy/pickup.json"))
	sofia, _ := time.LoadLocation("Europe/Sofia")
	contact := bg.AtAddress("Shop Ltd", "0888123456", bg.Address{CityName: "Русе", Street: "ул. Борисова", StreetNo: "10"})

	pickup, err := c.RequestPickup(context.Background(), bg.PickupRequest{
		Date: time.Date(2027, 1, 5, 0, 0, 0, 0, sofia), ReadyFrom: "13:00", ReadyUntil: "17:30",
		TrackingNumbers: []string{"299999990", "299999991"}, Contact: &contact,
	})
	if err != nil {
		t.Fatal(err)
	}
	if pickup.ID != "7001234" || !testkit.Equal(pickup.TrackingNumbers, []string{"299999990", "299999991"}) || pickup.Until != "2027-01-05T17:00:00+0200" {
		t.Fatalf("unexpected %+v", pickup)
	}
	body := server.Last(t, "pickup").JSON()
	if body["pickupDateTime"] != "2027-01-05T13:00:00+0200" || body["visitEndTime"] != "17:30" || body["pickupScope"] != "EXPLICIT_SHIPMENT_ID_LIST" ||
		body["contactName"] != "Shop Ltd" || testkit.Get(body, "phoneNumber", "number") != "0888123456" {
		t.Fatalf("unexpected %v", body)
	}
}

func TestNeverRetriesAPickupRequest(t *testing.T) {
	c, server := setup(t)
	server.Handle("*", testkit.Text(503, "", ""))

	_, err := c.RequestPickup(context.Background(), bg.PickupRequest{Date: time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), TrackingNumbers: []string{"1"}})
	var e *bg.Error
	if !errors.As(err, &e) || !e.OutcomeUnknown || !errors.Is(err, bg.ErrUnavailable) || server.Count("") != 1 {
		t.Fatalf("got %v, %d requests", err, server.Count(""))
	}
}

func TestMapsErrorsThatComeWithHTTP200(t *testing.T) {
	c, server := setup(t)
	server.Handle("*", testkit.JSON(t, "speedy/error-validation.json"))

	if _, err := c.CreateShipment(context.Background(), testkit.AddressRequest()); !errors.Is(err, bg.ErrValidation) {
		t.Fatalf("got %v", err)
	}
}

func TestDetectsWrongCredentials(t *testing.T) {
	c, server := setup(t)
	server.Handle("*", testkit.JSON(t, "speedy/error-auth.json"))

	if _, err := c.Cities(context.Background(), "Русе", 5); !errors.Is(err, bg.ErrAuthentication) {
		t.Fatalf("got %v", err)
	}
}

func TestRetries5xxAndReportsTheCourierUnavailable(t *testing.T) {
	c, server := setup(t)
	server.Handle("*", testkit.Text(503, "", ""))

	if _, err := c.Track(context.Background(), "1"); !errors.Is(err, bg.ErrUnavailable) || server.Count("") != 3 {
		t.Fatalf("got %v, %d requests", err, server.Count(""))
	}
}

func TestNeverPutsThePasswordOrPhoneInErrors(t *testing.T) {
	c, server := setup(t)
	server.Handle("*", testkit.Value(map[string]any{"error": map[string]any{"message": "Bad request for speedy-secret 0888123456", "code": 1}}))

	_, err := c.Track(context.Background(), "1")
	if !errors.Is(err, bg.ErrValidation) || strings.Contains(err.Error(), "0888123456") || strings.Contains(err.Error(), "speedy-secret") {
		t.Fatalf("got %v", err)
	}
}
