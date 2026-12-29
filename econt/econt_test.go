package econt_test

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/econt"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/testkit"
)

const prefix = "/ee/services/"

func setup(t *testing.T, options ...bg.Option) (*econt.Courier, *testkit.Server) {
	t.Helper()
	server := testkit.New(t)
	c := econt.New(econt.Config{Username: "econt-user", Password: "econt-secret", BaseURL: server.URL + "/ee/services"}, testkit.Options(options...)...)

	return c, server
}

func TestSupportsEveryOperationAndUsesTheDemoByDefault(t *testing.T) {
	c := econt.New(econt.Config{})
	if c.Name() != "econt" || len(c.Capabilities()) != len(bg.AllCapabilities()) || !c.Supports(bg.CapLockers) {
		t.Fatal("econt should support every operation")
	}
	if !strings.Contains(econt.Config{Password: "p4ss"}.String(), "[secret]") || strings.Contains(econt.Config{Password: "p4ss"}.String(), "p4ss") {
		t.Fatal("the config must hide the password")
	}
}

func TestSearchesCitiesWithExactMatchesFirstAndSendsBasicAuth(t *testing.T) {
	c, server := setup(t)
	server.Handle(prefix+"*", testkit.JSON(t, "econt/cities.json"))

	cities, err := c.Cities(context.Background(), "Со", 20)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, city := range cities {
		got = append(got, city.Name+" "+city.PostCode)
	}
	if strings.Join(got, ",") != "Созопол 8130,Сопот 4330,Сопот 5571,София 1000" {
		t.Fatalf("got %v", got)
	}
	sofia := cities[3]
	if sofia.ID != "41" || sofia.NameEn != "Sofia" || sofia.Region != "София" || !strings.Contains(string(sofia.Raw), "zoneName") || strings.Contains(string(sofia.Raw), "servingOffices") {
		t.Fatalf("unexpected %+v", sofia)
	}
	r := server.Last(t, "getCities.json")
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("econt-user:econt-secret"))
	if r.Method != "POST" || r.Path != prefix+"Nomenclatures/NomenclaturesService.getCities.json" || r.JSON()["countryCode"] != "BGR" || r.Header.Get("Authorization") != auth {
		t.Fatalf("unexpected request %+v", r)
	}
}

func TestFindsACityByPostCodeAndCachesTheList(t *testing.T) {
	c, server := setup(t)
	server.Handle(prefix+"*", testkit.JSON(t, "econt/cities.json"))
	ctx := context.Background()

	ruse, _ := c.Cities(ctx, "7000", 20)
	varna, _ := c.Cities(ctx, "Varna", 20)
	empty, _ := c.Cities(ctx, "   ", 20)
	if ruse[0].Name != "Русе" || varna[0].Name != "Варна" || len(empty) != 0 {
		t.Fatalf("got %v %v %v", ruse, varna, empty)
	}
	if n := server.Count(""); n != 1 {
		t.Fatalf("sent %d requests, want 1", n)
	}
}

func TestSkipsTheCacheWhenDisabled(t *testing.T) {
	c, server := setup(t, bg.WithoutListCache())
	server.Handle(prefix+"*", testkit.JSON(t, "econt/cities.json"))

	_, _ = c.Cities(context.Background(), "Русе", 20)
	_, _ = c.Cities(context.Background(), "Русе", 20)
	if n := server.Count(""); n != 2 {
		t.Fatalf("sent %d requests, want 2", n)
	}
}

func TestListsOfficesAndLockersSeparatelyWithHoursAndCoordinates(t *testing.T) {
	c, server := setup(t)
	server.Handle(prefix+"*", testkit.JSON(t, "econt/offices.json"))
	ctx := context.Background()

	offices, _ := c.Offices(ctx, "41")
	lockers, _ := c.Lockers(ctx, "")
	all, _ := c.Offices(ctx, "")
	if len(offices) != 2 || offices[0].Type != bg.OfficeTypeOffice || offices[0].ID != "1127" || offices[0].CityID != "41" || offices[0].CityName != "София" || offices[0].Latitude == nil {
		t.Fatalf("unexpected offices %+v", offices)
	}
	hours := offices[0].WorkingHours
	if hours["mon"] == "" || hours["fri"] == "" || hours["sat"] == "" || len(hours["mon"]) != len("09:00-18:00") {
		t.Fatalf("unexpected hours %v", hours)
	}
	if len(lockers) != 1 || lockers[0].ID != "9999" || !lockers[0].IsLocker() || len(all) != 4 {
		t.Fatalf("unexpected lockers %+v / %d offices", lockers, len(all))
	}
	if n := server.Count(""); n != 1 {
		t.Fatalf("sent %d requests, want 1", n)
	}
}

func TestCalculatesAPriceInCentsWithItsBreakdown(t *testing.T) {
	c, server := setup(t)
	server.Handle(prefix+"*", testkit.JSON(t, "econt/calculate.json"))

	q, err := c.Quote(context.Background(), testkit.OfficeToOffice("9035", "1127"))
	if err != nil {
		t.Fatal(err)
	}
	if q.Total != (bg.Money{Cents: 421, Currency: "EUR"}) || q.Courier != "econt" || len(q.ExpectedDelivery) != 10 {
		t.Fatalf("unexpected quote %+v", q)
	}
	if q.Delivery.Amount.Cents != 378 || q.Delivery.VATPercent != nil || q.InsuranceFee.Amount.Cents != 4 || q.CODFee.Amount.Cents != 39 || q.VAT != nil {
		t.Fatalf("unexpected breakdown %+v", q)
	}
	r := server.Last(t, "createLabel.json").JSON()
	label := r["label"].(map[string]any)
	checks := map[string]bool{
		"mode":           r["mode"] == "calculate",
		"sender office":  label["senderOfficeCode"] == "9035",
		"receiver":       label["receiverOfficeCode"] == "1127",
		"sender client":  testkit.Equal(label["senderClient"], map[string]any{"name": "Test Sender", "phones": []string{"0880000001"}}),
		"receiver email": testkit.Get(label, "receiverClient", "email") == "receiver@example.test",
		"weight":         label["weight"] == 1.5,
		"packs":          label["packCount"] == 1.0,
		"cod":            testkit.Get(label, "services", "cdAmount") == 25.5 && testkit.Get(label, "services", "cdType") == "get" && testkit.Get(label, "services", "cdCurrency") == "EUR",
		"declared":       testkit.Get(label, "services", "declaredValueAmount") == 25.5,
		"payer":          label["paymentSenderMethod"] == "cash",
		"order":          label["orderNumber"] == "ORDER-1",
	}
	for name, ok := range checks {
		if !ok {
			t.Errorf("%s is wrong in %v", name, label)
		}
	}
}

func TestSumsServiceLinesOfOneTypeAndLeavesMissingPartsNil(t *testing.T) {
	c, server := setup(t)
	answer := testkit.FixtureMap(t, "econt/calculate.json")
	label := answer["label"].(map[string]any)
	label["totalPrice"] = 6.0
	label["services"] = []any{
		map[string]any{"type": "C", "price": 3.0, "currency": "EUR"},
		map[string]any{"type": "C", "price": 2.5, "currency": "EUR"},
		map[string]any{"type": "CD", "price": 0.5, "currency": "BGN"},
		map[string]any{"type": "DC", "price": 0.5},
	}
	server.Handle(prefix+"*", testkit.Value(answer))

	q, _ := c.Quote(context.Background(), testkit.OfficeToOffice("9035", "1127"))
	if q.Delivery == nil || q.Delivery.Amount.Cents != 550 || q.CODFee != nil || q.InsuranceFee != nil || !q.HasBreakdown() {
		t.Fatalf("unexpected %+v", q)
	}
}

func TestHasNoBreakdownWithoutServices(t *testing.T) {
	c, server := setup(t)
	answer := testkit.FixtureMap(t, "econt/calculate.json")
	delete(answer["label"].(map[string]any), "services")
	server.Handle(prefix+"*", testkit.Value(answer))

	q, _ := c.Quote(context.Background(), testkit.OfficeToOffice("9035", "1127"))
	if q.HasBreakdown() {
		t.Fatal("expected no breakdown")
	}
}

func TestSendsADoorAddressAndLetsTheReceiverPay(t *testing.T) {
	c, server := setup(t)
	server.Handle(prefix+"*", testkit.JSON(t, "econt/calculate.json"))
	r := testkit.AddressRequest()
	r.Options = map[string]any{"shipmentType": "document"}

	if _, err := c.Quote(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	label := server.Last(t, "createLabel").JSON()["label"].(map[string]any)
	want := map[string]any{"city": map[string]any{"id": 35}, "street": "ул. Александровска", "num": "1", "other": "ет. 2"}
	if !testkit.Equal(label["receiverAddress"], want) || label["paymentReceiverMethod"] != "cash" || label["paymentSenderMethod"] != nil ||
		label["services"] != nil || label["shipmentDimensionsL"] != 10.0 || label["shipmentType"] != "document" {
		t.Fatalf("unexpected label %v", label)
	}
}

func TestPutsTheBuildingDetailsIntoOtherAndAddsTheCODAgreement(t *testing.T) {
	server := testkit.New(t)
	c := econt.New(econt.Config{Username: "u", Password: "p", BaseURL: server.URL, CDAgreement: "CD12345"}, testkit.Options()...)
	server.Handle("*", testkit.JSON(t, "econt/calculate.json"))
	r := testkit.AddressRequest()
	r.Receiver = bg.AtAddress("Test Receiver", "0880000002", bg.Address{CityName: "Русе", PostCode: "7000", Street: "ул. Борисова", StreetNo: "10", Block: "5", Floor: "3", CityID: "35"})
	r.CODCents = 100

	_, _ = c.Quote(context.Background(), r)
	label := server.Last(t, "createLabel").JSON()["label"]
	if testkit.Get(label, "receiverAddress", "other") != "бл. 5, ет. 3" || testkit.Get(label, "services", "cdPayOptionsTemplate") != "CD12345" {
		t.Fatalf("unexpected label %v", label)
	}

	r.CODCents = 0
	_, _ = c.Quote(context.Background(), r)
	if testkit.Get(server.Last(t, "createLabel").JSON(), "label", "services", "cdPayOptionsTemplate") != nil {
		t.Fatal("the agreement needs cash on delivery")
	}
}

func TestCreatesAShipment(t *testing.T) {
	c, server := setup(t)
	server.Handle(prefix+"*", testkit.JSON(t, "econt/create.json"))

	s, err := c.CreateShipment(context.Background(), testkit.OfficeToOffice("9035", "1127"))
	if err != nil {
		t.Fatal(err)
	}
	if s.TrackingNumber != "1051604705784" || len(s.ParcelIDs) != 1 || s.ParcelIDs[0] != s.TrackingNumber ||
		!strings.HasPrefix(s.LabelURL, "http://demo.econt.com/ee/api_export.php") || s.Price.Total.Cents != 421 || !strings.Contains(string(s.Raw), `"label"`) {
		t.Fatalf("unexpected %+v", s)
	}
	if server.Last(t, "createLabel").JSON()["mode"] != "create" {
		t.Fatal("expected create mode")
	}
}

func TestDownloadsTheLabelPDF(t *testing.T) {
	c, server := setup(t)
	status := testkit.FixtureMap(t, "econt/status.json")
	row := status["shipmentStatuses"].([]any)[0].(map[string]any)["status"].(map[string]any)
	row["pdfURL"] = server.URL + "/ee/api_export.php?exportMethod=printLoading&loading_num=1051604705784"
	server.Handle(prefix+"Shipments/ShipmentService.getShipmentStatuses.json", testkit.Value(status))
	server.Handle("/ee/api_export.php*", testkit.PDF(t, "econt/label.pdf"))

	label, err := c.Label(context.Background(), "1051604705784", "")
	if err != nil {
		t.Fatal(err)
	}
	if !label.IsPDF() || label.MimeType != "application/pdf" || label.TrackingNumber != "1051604705784" {
		t.Fatalf("unexpected %+v", label)
	}
	if r := server.Last(t, "api_export"); r.Header.Get("Authorization") != "" {
		t.Fatal("the label link must not get the credentials")
	}
}

func TestTracksAShipmentOldestEventFirst(t *testing.T) {
	c, server := setup(t)
	server.Handle(prefix+"*", testkit.JSON(t, "econt/status-delivered.json"))

	events, err := c.Track(context.Background(), "1051604705784")
	if err != nil {
		t.Fatal(err)
	}
	var statuses []bg.TrackingStatus
	for _, e := range events {
		statuses = append(statuses, e.Status)
	}
	if !testkit.Equal(statuses, []bg.TrackingStatus{bg.StatusCreated, bg.StatusInTransit, bg.StatusDelivered}) {
		t.Fatalf("got %v", statuses)
	}
	if events[0].Description != "Очаква предаване към Еконт" || events[0].Code != "prepared" || events[0].OccurredAt.Location().String() != "Europe/Sofia" ||
		events[2].Location != "София Хаджи Димитър" || !events[2].Status.Final() {
		t.Fatalf("unexpected events %+v", events)
	}
	if !testkit.Equal(server.Last(t, "").JSON()["shipmentNumbers"], []string{"1051604705784"}) {
		t.Fatal("expected the shipment number")
	}
}

func TestCancelsAShipmentAndReportsARefusal(t *testing.T) {
	c, server := setup(t)
	server.Handle(prefix+"*", testkit.JSON(t, "econt/delete.json"))
	if err := c.Cancel(context.Background(), "1051604705784"); err != nil {
		t.Fatal(err)
	}
	r := server.Last(t, "deleteLabels")
	if r.Path != prefix+"Shipments/LabelService.deleteLabels.json" || !testkit.Equal(r.JSON()["shipmentNumbers"], []string{"1051604705784"}) {
		t.Fatalf("unexpected %+v", r)
	}

	server.Reset().Handle(prefix+"*", testkit.Value(map[string]any{"results": []any{map[string]any{
		"shipmentNum": "1",
		"error":       map[string]any{"type": "ExInvalidParam", "message": "Пратката е приета и не може да се изтрие.", "innerErrors": []any{}},
	}}}))
	err := c.Cancel(context.Background(), "1")
	if !errors.Is(err, bg.ErrValidation) || !strings.Contains(err.Error(), "не може да се изтрие") {
		t.Fatalf("got %v", err)
	}
}

func TestTurnsNestedErrorsIntoFieldMessagesAndDoesNotRetryThem(t *testing.T) {
	c, server := setup(t)
	server.Handle(prefix+"*", testkit.JSON(t, "econt/error-validation.json", 517))

	_, err := c.Quote(context.Background(), testkit.OfficeToOffice("9035", "1127"))
	var e *bg.Error
	if !errors.As(err, &e) || !errors.Is(err, bg.ErrValidation) {
		t.Fatalf("got %v", err)
	}
	if len(e.Fields) != 1 || e.Fields[0].Message != "получател: Необходим е телефон на клиента." || e.Courier != "econt" || e.Code != "ExInvalidParam" || e.Status != 517 {
		t.Fatalf("unexpected %+v", e)
	}
	if n := server.Count(""); n != 1 {
		t.Fatalf("sent %d, want 1", n)
	}
}

func TestDetectsWrongCredentials(t *testing.T) {
	c, server := setup(t)
	server.Handle(prefix+"*", testkit.JSON(t, "econt/error-auth.json", 517))

	if _, err := c.Cities(context.Background(), "Русе", 5); !errors.Is(err, bg.ErrAuthentication) {
		t.Fatalf("got %v", err)
	}
}

func TestNeedsCredentials(t *testing.T) {
	c := econt.New(econt.Config{BaseURL: "http://127.0.0.1:1"})
	_, err := c.Cities(context.Background(), "Русе", 5)
	if !errors.Is(err, bg.ErrMissingConfig) || !strings.Contains(err.Error(), "econt.username") {
		t.Fatalf("got %v", err)
	}
}

func TestRetries5xxAnswersAndThenGivesUp(t *testing.T) {
	c, server := setup(t)
	server.Handle(prefix+"*", testkit.Text(502, "Bad gateway", "text/plain"))

	if _, err := c.Cities(context.Background(), "Русе", 5); !errors.Is(err, bg.ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
	if n := server.Count(""); n != 3 {
		t.Fatalf("sent %d, want 3", n)
	}
}

func TestDoesNotLeakPhoneNumbersIntoErrors(t *testing.T) {
	c, server := setup(t)
	server.Handle(prefix+"*", testkit.Value(map[string]any{"type": "ExInvalidParam", "message": "Невалиден телефон 0888 123 456 за test@example.com", "innerErrors": []any{}}, 517))
	r := testkit.OfficeToOffice("9035", "1127")
	r.Payer = bg.PayerReceiver

	_, err := c.CreateShipment(context.Background(), r)
	var e *bg.Error
	if !errors.As(err, &e) {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), "0888 123 456") || !strings.Contains(err.Error(), "***456") || !strings.Contains(err.Error(), "[email]") || strings.Contains(e.Fields[0].Message, "test@example.com") {
		t.Fatalf("leaked: %v %+v", err, e.Fields)
	}
}

func TestListsStreetsAndQuartersOfACityAndFiltersThemLocally(t *testing.T) {
	c, server := setup(t)
	server.Handle("*getStreets.json", testkit.JSON(t, "econt/streets.json"))
	server.Handle("*getQuarters.json", testkit.JSON(t, "econt/quarters.json"))
	ctx := context.Background()

	streets, _ := c.Streets(ctx, "35", "борисова", 20)
	quarters, _ := c.Streets(ctx, "35", "дружба", 20)
	three, _ := c.Streets(ctx, "35", "", 3)
	if len(streets) != 1 || streets[0].Name != "ул. Борисова" || streets[0].Type != bg.StreetTypeStreet || quarters[0].Type != bg.StreetTypeQuarter || len(three) != 3 {
		t.Fatalf("unexpected %v %v %v", streets, quarters, three)
	}
	if n := server.Count(""); n != 2 {
		t.Fatalf("sent %d, want 2", n)
	}
	if server.Last(t, "getStreets").JSON()["cityID"] != 35.0 {
		t.Fatal("expected the city id as a number")
	}
}

func TestBooksACourierVisitWithTheContactAddress(t *testing.T) {
	c, server := setup(t)
	server.Handle(prefix+"*", testkit.JSON(t, "econt/request-courier.json"))
	contact := bg.AtAddress("Shop Ltd", "0888123456", bg.Address{CityName: "Русе", PostCode: "7000", Street: "ул. Борисова", StreetNo: "10", CityID: "35"})

	pickup, err := c.RequestPickup(context.Background(), bg.PickupRequest{
		Date: date(t, "2027-01-05"), ReadyFrom: "13:00", ReadyUntil: "17:00",
		TrackingNumbers: []string{"1051602000001"}, Parcels: 2, WeightKg: 3.5, Contact: &contact,
	})
	if err != nil {
		t.Fatal(err)
	}
	if pickup.ID != "2018040000000954" || pickup.From != "2027-01-05 13:00:00" {
		t.Fatalf("unexpected %+v", pickup)
	}
	r := server.Last(t, "requestCourier.json").JSON()
	if r["requestTimeFrom"] != "2027-01-05 13:00:00" || r["requestTimeTo"] != "2027-01-05 17:00:00" || r["shipmentPackCount"] != 2.0 ||
		!testkit.Equal(r["attachShipments"], []string{"1051602000001"}) || testkit.Get(r, "senderAddress", "city", "id") != 35.0 ||
		!testkit.Equal(testkit.Get(r, "senderClient", "phones"), []string{"0888123456"}) {
		t.Fatalf("unexpected %v", r)
	}

	_, err = c.RequestPickup(context.Background(), bg.PickupRequest{Date: date(t, "2027-01-05")})
	if !errors.Is(err, bg.ErrValidation) {
		t.Fatalf("a pickup without a contact address must fail, got %v", err)
	}
}

func TestSyncReloadsListsThatAreStillCached(t *testing.T) {
	c, server := setup(t)
	server.Handle("*getCities.json", testkit.JSON(t, "econt/cities.json"))
	server.Handle("*getOffices.json", testkit.JSON(t, "econt/offices.json"))
	ctx := context.Background()

	_, _ = c.Offices(ctx, "")
	counts, err := c.Sync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !testkit.Equal(counts, []bg.ListCount{{List: "cities", Count: 6}, {List: "offices", Count: 4}, {List: "lockers", Count: 1}}) {
		t.Fatalf("got %v", counts)
	}
	if n := server.Count(""); n != 3 {
		t.Fatalf("sent %d, want 3", n)
	}
	_, _ = c.Offices(ctx, "35")
	_, _ = c.Cities(ctx, "Русе", 5)
	if n := server.Count(""); n != 3 {
		t.Fatalf("lookups after a sync must come from the cache, sent %d", n)
	}
}

func TestMapsEveryStatusType(t *testing.T) {
	for raw, want := range map[string]bg.TrackingStatus{
		"prepared": bg.StatusCreated, "in_pickup_office": bg.StatusInTransit, "instruction": bg.StatusInTransit, "redirect": bg.StatusInTransit,
		"in_delivery_courier": bg.StatusOutForDelivery, "in_delivery_office": bg.StatusAtOffice, "client": bg.StatusDelivered,
		"first_try": bg.StatusFailedAttempt, "second_try": bg.StatusFailedAttempt, "failed_delivery": bg.StatusFailedAttempt,
		"return": bg.StatusReturned, "is_returning_to_sender": bg.StatusReturned, "returned_to_sender": bg.StatusReturned,
		"destroy": bg.StatusCancelled, "something_new": bg.StatusUnknown, "": bg.StatusUnknown,
	} {
		if got := econt.MapStatus(raw); got != want {
			t.Errorf("%q: got %s, want %s", raw, got, want)
		}
	}
}
