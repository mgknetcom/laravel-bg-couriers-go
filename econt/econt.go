// Package econt is the Econt courier: the JSON API at https://ee.econt.com/services/.
//
// Every call is a POST with Basic auth. Business errors come back with HTTP 517 and a nested
// error object; they are never retried.
package econt

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/core"
)

// Name is the courier name.
const Name = "econt"

const (
	// SandboxURL is the public Econt demo.
	SandboxURL = "https://demo.econt.com/ee/services"
	// LiveURL is the production API.
	LiveURL = "https://ee.econt.com/services"
	// errorStatus is the HTTP status Econt uses for business errors.
	errorStatus = 517
)

// Config holds the Econt settings. The zero value talks to the demo.
type Config struct {
	Username string
	Password string
	// Live switches from the demo to the production API (ECONT_SANDBOX=false).
	Live bool
	// BaseURL replaces both hosts, for tests and proxies.
	BaseURL string
	// SenderPaymentMethod is "cash" (default) or "credit" (needs a contract with Econt).
	SenderPaymentMethod string
	// ShipmentType is "pack" by default.
	ShipmentType string
	// CDAgreement is your cash on delivery pay-out agreement, sent as cdPayOptionsTemplate.
	CDAgreement string
}

// String hides the password.
func (c Config) String() string {
	return fmt.Sprintf("econt.Config{Username:%q Password:%s Live:%t BaseURL:%q}", c.Username, core.Secret(c.Password), c.Live, c.BaseURL)
}

// GoString hides the password.
func (c Config) GoString() string { return c.String() }

// LogValue hides the password in slog records.
func (c Config) LogValue() slog.Value { return slog.StringValue(c.String()) }

// FromEnv reads the settings with the names of the PHP package: ECONT_USERNAME,
// ECONT_PASSWORD, ECONT_SANDBOX (true unless set to false), ECONT_SENDER_PAYMENT_METHOD and
// ECONT_CD_AGREEMENT.
func FromEnv(getenv func(string) string) Config {
	return Config{
		Username:            getenv("ECONT_USERNAME"),
		Password:            getenv("ECONT_PASSWORD"),
		Live:                core.False(getenv("ECONT_SANDBOX")),
		SenderPaymentMethod: getenv("ECONT_SENDER_PAYMENT_METHOD"),
		CDAgreement:         getenv("ECONT_CD_AGREEMENT"),
	}
}

// Courier is the Econt courier. It is safe for concurrent use.
type Courier struct {
	core.Base
	cfg  Config
	http *core.Client
}

var _ bg.Courier = (*Courier)(nil)
var _ bg.Syncer = (*Courier)(nil)

// New returns the Econt courier. Missing credentials are reported by the first call.
func New(cfg Config, options ...bg.Option) *Courier {
	c := &Courier{
		Base: core.Base{Courier: Name, Caps: bg.AllCapabilities()},
		cfg:  cfg,
	}
	c.http = &core.Client{
		Name:     Name,
		Settings: bg.NewSettings(options...),
		BaseURL:  c.baseURL,
		Retry:    func(status int) bool { return status >= 500 && status != errorStatus },
		Secrets:  func() []string { return []string{cfg.Username, cfg.Password} },
	}

	return c
}

func (c *Courier) baseURL() (string, error) {
	switch {
	case c.cfg.BaseURL != "":
		return strings.TrimRight(c.cfg.BaseURL, "/"), nil
	case c.cfg.Live:
		return LiveURL, nil
	}

	return SandboxURL, nil
}

// Cities searches the whole-country city list, which is loaded once and cached.
func (c *Courier) Cities(ctx context.Context, query string, limit int) ([]bg.City, error) {
	if strings.TrimSpace(query) == "" {
		return []bg.City{}, nil
	}
	all, err := c.allCities(ctx)
	if err != nil {
		return nil, err
	}

	return core.SearchCities(all, query, limit), nil
}

// Streets lists streets and quarters of a city (getStreets and getQuarters), cached per city.
func (c *Courier) Streets(ctx context.Context, cityID, query string, limit int) ([]bg.Street, error) {
	all, err := core.Remember(ctx, c.http, "streets:"+cityID, func(ctx context.Context) ([]bg.Street, error) {
		streets, err := c.Call(ctx, "Nomenclatures/NomenclaturesService.getStreets.json", core.M{"cityID": core.Atoi(cityID)})
		if err != nil {
			return nil, err
		}
		quarters, err := c.Call(ctx, "Nomenclatures/NomenclaturesService.getQuarters.json", core.M{"cityID": core.Atoi(cityID)})
		if err != nil {
			return nil, err
		}
		var out []bg.Street
		for _, row := range core.Rows(streets["streets"]) {
			out = append(out, c.street(row, bg.StreetTypeStreet, cityID))
		}
		for _, row := range core.Rows(quarters["quarters"]) {
			out = append(out, c.street(row, bg.StreetTypeQuarter, cityID))
		}

		return out, nil
	})
	if err != nil {
		return nil, err
	}

	return core.FilterStreets(all, query, limit), nil
}

func (c *Courier) street(row core.M, kind bg.StreetType, cityID string) bg.Street {
	return bg.Street{
		Courier: Name,
		ID:      core.Str(row["id"]),
		Name:    core.Str(row["name"]),
		CityID:  core.Or(core.Str(row["cityID"]), cityID),
		Type:    kind,
		NameEn:  core.Str(row["nameEn"]),
		Raw:     core.Raw(row),
	}
}

// Offices lists staffed offices, from the cached country list.
func (c *Courier) Offices(ctx context.Context, cityID string) ([]bg.Office, error) {
	return c.filterOffices(ctx, bg.OfficeTypeOffice, cityID)
}

// Lockers lists Econtomats, from the cached country list.
func (c *Courier) Lockers(ctx context.Context, cityID string) ([]bg.Office, error) {
	return c.filterOffices(ctx, bg.OfficeTypeLocker, cityID)
}

// Quote calculates the price of a shipment.
func (c *Courier) Quote(ctx context.Context, r bg.ShipmentRequest) (bg.Quote, error) {
	if err := r.Validate(); err != nil {
		return bg.Quote{}, err
	}
	data, err := c.Call(ctx, "Shipments/LabelService.createLabel.json", core.M{"label": c.buildLabel(r), "mode": "calculate"})
	if err != nil {
		return bg.Quote{}, err
	}

	return c.quote(core.Obj(data["label"]), r.ServiceCode), nil
}

// CreateShipment creates the label. It is sent once.
func (c *Courier) CreateShipment(ctx context.Context, r bg.ShipmentRequest) (bg.Shipment, error) {
	if err := r.Validate(); err != nil {
		return bg.Shipment{}, err
	}
	ctx = bg.WithoutRetries(ctx)
	data, err := c.Call(ctx, "Shipments/LabelService.createLabel.json", core.M{"label": c.buildLabel(r), "mode": "create"})
	if err != nil {
		return bg.Shipment{}, err
	}
	label := core.Obj(data["label"])
	number := core.Str(label["shipmentNumber"])
	if number == "" {
		return bg.Shipment{}, c.http.Error(ctx, bg.ErrValidation, "Econt did not return a shipment number.", 0)
	}
	price := c.quote(label, r.ServiceCode)

	return bg.Shipment{
		Courier:        Name,
		TrackingNumber: number,
		ParcelIDs:      []string{number},
		Price:          &price,
		LabelURL:       core.Str(label["pdfURL"]),
		Raw:            core.Raw(data),
	}, nil
}

// Label downloads the PDF of a shipment. Econt prints its own format, so size is not used.
func (c *Courier) Label(ctx context.Context, trackingNumber string, _ bg.PaperSize) (bg.Label, error) {
	status, err := c.status(ctx, trackingNumber)
	if err != nil {
		return bg.Label{}, err
	}
	url := core.Str(status["pdfURL"])
	if url == "" {
		return bg.Label{}, c.http.Error(ctx, bg.ErrValidation, "Econt has no label for this shipment.", 0)
	}
	resp, err := c.http.Do(ctx, core.Request{Method: "GET", Path: url, Accept: "application/pdf"})
	if err != nil {
		return bg.Label{}, err
	}
	if !resp.OK() {
		return bg.Label{}, c.http.Error(ctx, bg.ErrUnavailable, "Could not download the label.", resp.Status)
	}

	return bg.Label{Courier: Name, TrackingNumber: trackingNumber, Contents: resp.Body, MimeType: "application/pdf"}, nil
}

// Labels downloads one PDF per shipment.
func (c *Courier) Labels(ctx context.Context, trackingNumbers []string, size bg.PaperSize) ([]bg.Label, error) {
	return core.Labels(trackingNumbers, func(n string) (bg.Label, error) { return c.Label(ctx, n, size) })
}

// Track returns the events of a shipment, oldest first.
func (c *Courier) Track(ctx context.Context, trackingNumber string) ([]bg.TrackingEvent, error) {
	status, err := c.status(ctx, trackingNumber)
	if err != nil {
		return nil, err
	}
	events := []bg.TrackingEvent{}
	for _, e := range core.Rows(status["trackingEvents"]) {
		code := core.Str(e["destinationType"])
		events = append(events, bg.TrackingEvent{
			Courier:     Name,
			Status:      MapStatus(code),
			Description: core.Or(core.Str(e["destinationDetails"]), core.Str(e["destinationDetailsEn"])),
			OccurredAt:  core.Millis(e["time"], core.Sofia),
			Location:    core.Or(core.Str(e["officeName"]), core.Str(e["cityName"])),
			Code:        code,
			Raw:         core.Raw(e),
		})
	}

	return core.OldestFirst(events), nil
}

// Cancel deletes the label. It is sent once.
func (c *Courier) Cancel(ctx context.Context, trackingNumber string) error {
	ctx = bg.WithoutRetries(ctx)
	data, err := c.Call(ctx, "Shipments/LabelService.deleteLabels.json", core.M{"shipmentNumbers": []string{trackingNumber}})
	if err != nil {
		return err
	}
	for _, result := range core.Rows(data["results"]) {
		if e := core.Obj(result["error"]); len(e) > 0 {
			return c.rowError(ctx, e, "Econt could not cancel the shipment.")
		}
	}

	return nil
}

// RequestPickup books a courier visit. Econt needs the contact with an address.
func (c *Courier) RequestPickup(ctx context.Context, r bg.PickupRequest) (bg.Pickup, error) {
	if err := r.Validate(); err != nil {
		return bg.Pickup{}, err
	}
	if r.Contact == nil || r.Contact.Address == nil {
		return bg.Pickup{}, c.http.Error(ctx, bg.ErrValidation, "Econt needs a contact with an address for a courier request.", 0,
			bg.FieldError{Field: "senderAddress", Message: "required"})
	}
	payload := core.Filled(core.M{
		"requestTimeFrom":   r.FromTime(),
		"requestTimeTo":     r.UntilTime(),
		"shipmentType":      strings.ToUpper(core.Or(c.cfg.ShipmentType, "pack")),
		"shipmentPackCount": core.Positive(r.Parcels),
		"shipmentWeight":    core.PositiveFloat(r.WeightKg),
		"senderClient":      client(*r.Contact),
		"senderAddress":     place("sender", *r.Contact)["senderAddress"],
		"attachShipments":   r.TrackingNumbers,
	})
	ctx = bg.WithoutRetries(ctx)
	data, err := c.Call(ctx, "Shipments/ShipmentService.requestCourier.json", core.Merge(payload, r.Options))
	if err != nil {
		return bg.Pickup{}, err
	}
	id := core.Str(data["courierRequestID"])
	if id == "" {
		return bg.Pickup{}, c.http.Error(ctx, bg.ErrValidation, "Econt did not return a courier request id.", 0)
	}

	return bg.Pickup{Courier: Name, ID: id, TrackingNumbers: r.TrackingNumbers, From: r.FromTime(), Until: r.UntilTime(), Raw: core.Raw(data)}, nil
}

// Sync reloads cities, offices and lockers into the cache.
func (c *Courier) Sync(ctx context.Context) ([]bg.ListCount, error) {
	return core.Sync(ctx, append([]core.List{{Name: "cities", Load: core.Count(c.allCities)}}, core.SyncLists(c)...))
}

// Call sends any Econt method, for operations this package does not wrap. Credentials and error
// handling are applied. Wrap ctx with bg.WithoutRetries for methods that change data.
func (c *Courier) Call(ctx context.Context, method string, payload map[string]any) (map[string]any, error) {
	return c.call(ctx, method, payload, false)
}

func (c *Courier) call(ctx context.Context, method string, payload core.M, list bool) (core.M, error) {
	user, err := core.Require(Name, "username", "ECONT_USERNAME", c.cfg.Username)
	if err != nil {
		return nil, err
	}
	pass, err := core.Require(Name, "password", "ECONT_PASSWORD", c.cfg.Password)
	if err != nil {
		return nil, err
	}
	var body any = payload
	if len(payload) == 0 {
		body = struct{}{}
	}
	req := core.Request{Method: "POST", Path: strings.TrimLeft(method, "/"), JSON: body, User: user, Pass: pass}
	if list {
		req.Timeout = c.http.Settings.ListTimeout
	}
	resp, err := c.http.Do(ctx, req)
	if err != nil {
		return nil, err
	}

	return c.handle(ctx, resp)
}

var authError = regexp.MustCompile(`(?i)парола|password|потребителско име|not authori[sz]ed`)

func (c *Courier) handle(ctx context.Context, resp *core.Response) (core.M, error) {
	data, err := c.http.Decode(ctx, resp)
	if err != nil {
		return nil, err
	}
	json := core.Obj(data)
	if resp.OK() {
		return json, nil
	}
	if _, typed := json["type"]; resp.Status != errorStatus && !typed {
		if err := c.http.Transport(ctx, resp, false); err != nil {
			return nil, err
		}
	}
	messages := messages(json, "")
	message := fmt.Sprintf("Econt rejected the request (HTTP %d).", resp.Status)
	if len(messages) > 0 {
		message = messages[0]
	}
	code := core.Str(json["type"])
	if resp.Status == 401 || authError.MatchString(message) {
		return nil, c.http.Coded(ctx, bg.ErrAuthentication, "Econt rejected the username or password.", resp.Status, code)
	}
	if joined := strings.Join(messages, " "); joined != "" {
		message = joined
	}

	return nil, c.http.Coded(ctx, bg.ErrValidation, message, resp.Status, code, fields(messages)...)
}

func (c *Courier) rowError(ctx context.Context, e core.M, fallback string) error {
	messages := messages(e, "")
	message := fallback
	if len(messages) > 0 {
		message = messages[0]
	}

	return c.http.Coded(ctx, bg.ErrValidation, message, 0, core.Str(e["type"]), fields(messages)...)
}

func fields(messages []string) []bg.FieldError {
	out := make([]bg.FieldError, 0, len(messages))
	for _, m := range messages {
		out = append(out, bg.FieldError{Message: m})
	}

	return out
}

// messages walks Econt's nested errors: the useful text is usually in the deepest innerErrors.
func messages(e core.M, prefix string) []string {
	path := strings.TrimSpace(prefix + " " + core.Str(e["message"]))
	inner := core.Rows(e["innerErrors"])
	if len(inner) == 0 {
		if path == "" {
			return nil
		}

		return []string{path}
	}
	var out []string
	for _, child := range inner {
		out = append(out, messages(child, path)...)
	}

	return out
}

func (c *Courier) status(ctx context.Context, trackingNumber string) (core.M, error) {
	data, err := c.Call(ctx, "Shipments/ShipmentService.getShipmentStatuses.json", core.M{"shipmentNumbers": []string{trackingNumber}})
	if err != nil {
		return nil, err
	}
	rows := core.Rows(data["shipmentStatuses"])
	if len(rows) == 0 {
		return nil, c.http.Error(ctx, bg.ErrValidation, "Unknown shipment.", 0)
	}
	if e := core.Obj(rows[0]["error"]); len(e) > 0 {
		return nil, c.rowError(ctx, e, "Unknown shipment.")
	}
	status := core.Obj(rows[0]["status"])
	if len(status) == 0 {
		return nil, c.http.Error(ctx, bg.ErrValidation, "Unknown shipment.", 0)
	}

	return status, nil
}

func (c *Courier) allCities(ctx context.Context) ([]bg.City, error) {
	return core.Remember(ctx, c.http, "cities:BGR", func(ctx context.Context) ([]bg.City, error) {
		data, err := c.call(ctx, "Nomenclatures/NomenclaturesService.getCities.json", core.M{"countryCode": "BGR"}, true)
		if err != nil {
			return nil, err
		}
		cities := []bg.City{}
		for _, row := range core.Rows(data["cities"]) {
			delete(row, "servingOffices")
			cities = append(cities, bg.City{
				Courier:     Name,
				ID:          core.Str(row["id"]),
				Name:        core.Str(row["name"]),
				NameEn:      core.Str(row["nameEn"]),
				PostCode:    core.Str(row["postCode"]),
				Region:      core.Str(row["regionName"]),
				CountryCode: core.Or(core.Str(core.Obj(row["country"])["code2"]), "BG"),
				Raw:         core.Raw(row),
			})
		}

		return cities, nil
	})
}

func (c *Courier) allOffices(ctx context.Context) ([]bg.Office, error) {
	return core.Remember(ctx, c.http, "offices:BGR", func(ctx context.Context) ([]bg.Office, error) {
		data, err := c.call(ctx, "Nomenclatures/NomenclaturesService.getOffices.json", core.M{"countryCode": "BGR"}, true)
		if err != nil {
			return nil, err
		}
		offices := []bg.Office{}
		for _, row := range core.Rows(data["offices"]) {
			offices = append(offices, office(row))
		}

		return offices, nil
	})
}

func (c *Courier) filterOffices(ctx context.Context, kind bg.OfficeType, cityID string) ([]bg.Office, error) {
	all, err := c.allOffices(ctx)
	if err != nil {
		return nil, err
	}
	out := []bg.Office{}
	for _, o := range all {
		if o.Type == kind && (cityID == "" || o.CityID == cityID) {
			out = append(out, o)
		}
	}

	return out, nil
}

func office(row core.M) bg.Office {
	address := core.Obj(row["address"])
	city := core.Obj(address["city"])
	location := core.Obj(address["location"])
	kind := bg.OfficeTypeOffice
	if aps, _ := row["isAPS"].(bool); aps {
		kind = bg.OfficeTypeLocker
	}

	return bg.Office{
		Courier:   Name,
		ID:        core.Str(row["code"]),
		Type:      kind,
		Name:      core.Str(row["name"]),
		CityID:    core.Str(city["id"]),
		CityName:  core.Str(city["name"]),
		PostCode:  core.Str(city["postCode"]),
		Address:   core.Str(address["fullAddress"]),
		Latitude:  core.FloatPtr(location["latitude"]),
		Longitude: core.FloatPtr(location["longitude"]),
		WorkingHours: core.WeekHours(
			hours(row["normalBusinessHoursFrom"], row["normalBusinessHoursTo"]),
			hours(row["halfDayBusinessHoursFrom"], row["halfDayBusinessHoursTo"]),
			"",
		),
		Raw: core.Raw(row),
	}
}

func hours(from, to any) string {
	start, end := core.Millis(from, core.Sofia), core.Millis(to, core.Sofia)
	if start.IsZero() || end.IsZero() {
		return ""
	}

	return start.Format("15:04") + "-" + end.Format("15:04")
}

func (c *Courier) quote(label core.M, serviceCode string) bg.Quote {
	currency := core.Or(core.Str(label["currency"]), c.http.Settings.Currency)
	total, _ := core.Cents(label["totalPrice"])
	services := core.Rows(label["services"])
	q := bg.Quote{
		Courier:      Name,
		Total:        bg.Money{Cents: total, Currency: currency},
		ServiceCode:  serviceCode,
		Raw:          core.Raw(label),
		Delivery:     servicePrice(services, "C", currency),
		CODFee:       servicePrice(services, "CD", currency),
		InsuranceFee: servicePrice(services, "OC", currency),
	}
	if expected := core.Millis(label["expectedDeliveryDate"], core.Sofia); !expected.IsZero() {
		q.ExpectedDelivery = expected.Format("2006-01-02")
	}

	return q
}

// servicePrice sums the label's service lines of one type: C is the courier service, CD the
// cash on delivery fee and OC the declared value. Nil when there is no such line in the quote
// currency.
func servicePrice(services []core.M, kind, currency string) *bg.PriceLine {
	var cents int64
	found := false
	for _, s := range services {
		if core.Str(s["type"]) == kind && strings.EqualFold(core.Or(core.Str(s["currency"]), currency), currency) {
			amount, _ := core.Cents(s["price"])
			cents += amount
			found = true
		}
	}
	if !found {
		return nil
	}

	return &bg.PriceLine{Amount: bg.Money{Cents: cents, Currency: currency}}
}

// MapStatus maps an Econt destinationType to the shared status.
func MapStatus(kind string) bg.TrackingStatus {
	switch kind {
	case "prepared":
		return bg.StatusCreated
	case "courier", "courier_direction", "office", "arrival_departure_from_hub", "in_pickup_courier",
		"in_pickup_office", "instruction", "redirect":
		return bg.StatusInTransit
	case "in_delivery_courier":
		return bg.StatusOutForDelivery
	case "in_delivery_office":
		return bg.StatusAtOffice
	case "client":
		return bg.StatusDelivered
	case "first_try", "second_try", "failed_delivery":
		return bg.StatusFailedAttempt
	case "return", "is_returning_to_sender", "returned_to_sender":
		return bg.StatusReturned
	case "destroy":
		return bg.StatusCancelled
	}

	return bg.StatusUnknown
}

func (c *Courier) buildLabel(r bg.ShipmentRequest) core.M {
	label := core.M{
		"senderClient":        client(r.Sender),
		"receiverClient":      client(r.Receiver),
		"packCount":           len(r.Parcels),
		"shipmentType":        core.Or(c.cfg.ShipmentType, "pack"),
		"weight":              r.TotalWeightKg(),
		"shipmentDescription": r.ContentsOrDefault(),
	}
	for k, v := range place("sender", r.Sender) {
		label[k] = v
	}
	for k, v := range place("receiver", r.Receiver) {
		label[k] = v
	}
	if r.Reference != "" {
		label["orderNumber"] = r.Reference
	}
	if r.Receiver.Email != "" {
		label["emailOnDelivery"] = r.Receiver.Email
	}
	services := core.M{}
	if r.HasCOD() {
		services["cdAmount"] = bg.CentsToFloat(r.CODCents)
		services["cdType"] = "get"
		services["cdCurrency"] = r.CurrencyOrDefault()
		if c.cfg.CDAgreement != "" {
			services["cdPayOptionsTemplate"] = c.cfg.CDAgreement
		}
	}
	if r.HasDeclaredValue() {
		services["declaredValueAmount"] = bg.CentsToFloat(r.DeclaredValueCents)
		services["declaredValueCurrency"] = r.CurrencyOrDefault()
	}
	if len(services) > 0 {
		label["services"] = services
	}
	if r.Payer == bg.PayerSender {
		label["paymentSenderMethod"] = core.Or(c.cfg.SenderPaymentMethod, "cash")
	} else {
		label["paymentReceiverMethod"] = "cash"
	}
	if p := r.Parcels[0]; len(r.Parcels) == 1 && p.HasSize() {
		label["shipmentDimensionsL"] = p.LengthCm
		label["shipmentDimensionsW"] = p.WidthCm
		label["shipmentDimensionsH"] = p.HeightCm
	}

	return core.Merge(label, r.Options)
}

func client(p bg.Party) core.M {
	out := core.M{"name": core.Or(p.CompanyName, p.Name), "phones": []string{bg.CleanPhone(p.Phone)}}
	if p.CompanyName != "" {
		out["juridicalEntity"] = true
		out["molName"] = p.Name
	}
	if p.Email != "" {
		out["email"] = p.Email
	}

	return out
}

func place(side string, p bg.Party) core.M {
	if p.ToOffice() {
		return core.M{side + "OfficeCode": p.OfficeID}
	}
	a := p.Address
	var city core.M
	if a.CityID != "" {
		city = core.M{"id": core.Atoi(a.CityID)}
	} else {
		city = core.Filled(core.M{"name": a.CityName, "postCode": a.PostCode, "country": core.M{"code2": a.Country()}})
	}

	return core.M{side + "Address": core.Filled(core.M{
		"city":    city,
		"quarter": a.Quarter,
		"street":  a.Street,
		"num":     a.StreetNo,
		"other":   a.Details(),
	})}
}
