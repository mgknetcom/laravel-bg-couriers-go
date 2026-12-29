// Package speedy is the Speedy courier, Web API v1 (https://api.speedy.bg/web-api.html). DPD
// Bulgaria and Rapido are part of Speedy now, so it covers them too.
//
// Credentials go in every JSON body. Errors usually come with HTTP 200 and an "error" object, so
// every answer is checked for it.
package speedy

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strings"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/core"
)

// Name is the courier name.
const Name = "speedy"

// DefaultBaseURL is the only Speedy host. Test accounts are separate users on it.
const DefaultBaseURL = "https://api.speedy.bg/v1"

// Config holds the Speedy settings.
type Config struct {
	Username       string
	Password       string
	ClientSystemID string
	// ClientID makes the sender this client object of your contract.
	ClientID string
	// Language is BG by default.
	Language string
	BaseURL  string
	// CountryID is 100 (Bulgaria) by default.
	CountryID int
	// ServiceID is 505 ("Standard 24 hours") by default. Check /services for your contract.
	ServiceID int
	// Package is BOX by default.
	Package string
	// PaperSize is A6 by default.
	PaperSize string
}

// String hides the password.
func (c Config) String() string {
	return fmt.Sprintf("speedy.Config{Username:%q Password:%s ClientID:%q BaseURL:%q}", c.Username, core.Secret(c.Password), c.ClientID, c.BaseURL)
}

// GoString hides the password.
func (c Config) GoString() string { return c.String() }

// LogValue hides the password in slog records.
func (c Config) LogValue() slog.Value { return slog.StringValue(c.String()) }

// FromEnv reads SPEEDY_USERNAME, SPEEDY_PASSWORD, SPEEDY_CLIENT_SYSTEM_ID, SPEEDY_CLIENT_ID,
// SPEEDY_LANGUAGE, SPEEDY_BASE_URL, SPEEDY_SERVICE_ID and SPEEDY_PAPER_SIZE.
func FromEnv(getenv func(string) string) Config {
	return Config{
		Username:       getenv("SPEEDY_USERNAME"),
		Password:       getenv("SPEEDY_PASSWORD"),
		ClientSystemID: getenv("SPEEDY_CLIENT_SYSTEM_ID"),
		ClientID:       getenv("SPEEDY_CLIENT_ID"),
		Language:       getenv("SPEEDY_LANGUAGE"),
		BaseURL:        getenv("SPEEDY_BASE_URL"),
		ServiceID:      core.Atoi(getenv("SPEEDY_SERVICE_ID")),
		PaperSize:      getenv("SPEEDY_PAPER_SIZE"),
	}
}

// Courier is the Speedy courier. It is safe for concurrent use.
type Courier struct {
	core.Base
	cfg  Config
	http *core.Client
}

var _ bg.Courier = (*Courier)(nil)
var _ bg.Syncer = (*Courier)(nil)

// New returns the Speedy courier. Missing credentials are reported by the first call.
func New(cfg Config, options ...bg.Option) *Courier {
	if cfg.CountryID == 0 {
		cfg.CountryID = 100
	}
	if cfg.ServiceID == 0 {
		cfg.ServiceID = 505
	}
	c := &Courier{Base: core.Base{Courier: Name, Caps: bg.AllCapabilities()}, cfg: cfg}
	c.http = &core.Client{
		Name:     Name,
		Settings: bg.NewSettings(options...),
		BaseURL:  func() (string, error) { return strings.TrimRight(core.Or(cfg.BaseURL, DefaultBaseURL), "/"), nil },
		Secrets:  func() []string { return []string{cfg.Username, cfg.Password} },
	}

	return c
}

// Cities finds sites by name or, for digits, by post code.
func (c *Courier) Cities(ctx context.Context, query string, limit int) ([]bg.City, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []bg.City{}, nil
	}
	payload := core.M{"countryId": c.cfg.CountryID}
	if core.Digits(query) {
		payload["postCode"] = query
	} else {
		payload["name"] = query
	}
	data, err := c.Call(ctx, "location/site", payload)
	if err != nil {
		return nil, err
	}
	cities := []bg.City{}
	for _, site := range core.Rows(data["sites"]) {
		cities = append(cities, bg.City{
			Courier:      Name,
			ID:           core.Str(site["id"]),
			Name:         core.Str(site["name"]),
			NameEn:       core.Str(site["nameEn"]),
			PostCode:     core.Str(site["postCode"]),
			Region:       core.Str(site["region"]),
			Municipality: core.Str(site["municipality"]),
			CountryCode:  "BG",
			Raw:          core.Raw(site),
		})
	}

	return cities[:min(len(cities), max(0, limit))], nil
}

// Streets searches the streets of a Speedy site. Speedy returns at most 10 matches.
func (c *Courier) Streets(ctx context.Context, cityID, query string, limit int) ([]bg.Street, error) {
	data, err := c.Call(ctx, "location/street", core.Filled(core.M{"siteId": core.Atoi(cityID), "name": strings.TrimSpace(query)}))
	if err != nil {
		return nil, err
	}
	streets := []bg.Street{}
	for _, row := range core.Rows(data["streets"]) {
		streets = append(streets, bg.Street{
			Courier: Name,
			ID:      core.Str(row["id"]),
			Name:    strings.TrimSpace(core.Str(row["type"]) + " " + core.Str(row["name"])),
			CityID:  core.Or(core.Str(row["siteId"]), cityID),
			Type:    bg.StreetTypeStreet,
			NameEn:  core.Str(row["nameEn"]),
			Raw:     core.Raw(row),
		})
	}

	return core.Limit(streets, limit), nil
}

// Offices lists staffed offices. The whole country list is loaded once and filtered locally.
func (c *Courier) Offices(ctx context.Context, cityID string) ([]bg.Office, error) {
	return c.officesOfType(ctx, bg.OfficeTypeOffice, cityID)
}

// Lockers lists APT lockers.
func (c *Courier) Lockers(ctx context.Context, cityID string) ([]bg.Office, error) {
	return c.officesOfType(ctx, bg.OfficeTypeLocker, cityID)
}

// Quote calculates the price with the configured or the asked service.
func (c *Courier) Quote(ctx context.Context, r bg.ShipmentRequest) (bg.Quote, error) {
	if err := r.Validate(); err != nil {
		return bg.Quote{}, err
	}
	serviceID := c.serviceID(r)
	payload := core.M{
		"recipient": c.calculationRecipient(r.Receiver),
		"service": core.Filled(core.M{
			"serviceIds":           []int{serviceID},
			"autoAdjustPickupDate": true,
			"additionalServices":   additionalServices(r),
		}),
		"content": core.M{"parcelsCount": len(r.Parcels), "totalWeight": r.TotalWeightKg()},
		"payment": payment(r),
	}
	if sender := c.calculationSender(r.Sender); len(sender) > 0 {
		payload["sender"] = sender
	}
	data, err := c.Call(ctx, "calculate", core.Merge(payload, r.Options))
	if err != nil {
		return bg.Quote{}, err
	}
	var calculation core.M
	if rows := core.Rows(data["calculations"]); len(rows) > 0 {
		calculation = rows[0]
	}
	if err := c.fail(ctx, core.Obj(calculation["error"]), 0); err != nil {
		return bg.Quote{}, err
	}

	return c.quote(calculation, fmt.Sprint(serviceID)), nil
}

// CreateShipment creates the shipment. It is sent once.
func (c *Courier) CreateShipment(ctx context.Context, r bg.ShipmentRequest) (bg.Shipment, error) {
	if err := r.Validate(); err != nil {
		return bg.Shipment{}, err
	}
	serviceID := c.serviceID(r)
	payload := core.Filled(core.M{
		"sender":    c.shipmentSender(r.Sender),
		"recipient": c.shipmentRecipient(r.Receiver),
		"service": core.Filled(core.M{
			"serviceId":            serviceID,
			"autoAdjustPickupDate": true,
			"additionalServices":   additionalServices(r),
		}),
		"content": c.content(r),
		"payment": payment(r),
		"ref1":    r.Reference,
	})
	ctx = bg.WithoutRetries(ctx)
	data, err := c.Call(ctx, "shipment", core.Merge(payload, r.Options))
	if err != nil {
		return bg.Shipment{}, err
	}
	id := core.Str(data["id"])
	if id == "" {
		return bg.Shipment{}, c.http.Error(ctx, bg.ErrValidation, "Speedy did not return a shipment id.", 0)
	}
	parcels := core.Pluck(data["parcels"], "id")
	if len(parcels) == 0 {
		parcels = []string{id}
	}
	s := bg.Shipment{Courier: Name, TrackingNumber: id, ParcelIDs: parcels, Raw: core.Raw(data)}
	if _, ok := data["price"]; ok {
		q := c.quote(data, fmt.Sprint(serviceID))
		s.Price = &q
	}

	return s, nil
}

// Label prints one shipment.
func (c *Courier) Label(ctx context.Context, trackingNumber string, size bg.PaperSize) (bg.Label, error) {
	labels, err := c.Labels(ctx, []string{trackingNumber}, size)
	if err != nil {
		return bg.Label{}, err
	}

	return labels[0], nil
}

// Labels prints all shipments with one request: Speedy returns a single PDF.
func (c *Courier) Labels(ctx context.Context, trackingNumbers []string, size bg.PaperSize) ([]bg.Label, error) {
	if len(trackingNumbers) == 0 {
		return []bg.Label{}, nil
	}
	auth, err := c.auth()
	if err != nil {
		return nil, err
	}
	parcels := make([]core.M, 0, len(trackingNumbers))
	for _, id := range trackingNumbers {
		parcels = append(parcels, core.M{"parcel": core.M{"id": id}})
	}
	body := core.Merge(auth, core.M{"format": "pdf", "paperSize": string(core.PaperSize(size, c.cfg.PaperSize, bg.A6)), "parcels": parcels})
	resp, err := c.http.Do(ctx, core.Request{Method: "POST", Path: "print", JSON: body, Accept: "application/pdf, application/json"})
	if err != nil {
		return nil, err
	}
	if strings.Contains(resp.Header.Get("Content-Type"), "json") || !resp.OK() {
		if _, err := c.handle(ctx, resp); err != nil {
			return nil, err
		}

		return nil, c.http.Error(ctx, bg.ErrValidation, "Speedy did not return a PDF label.", resp.Status)
	}
	label := bg.Label{Courier: Name, TrackingNumber: trackingNumbers[0], Contents: resp.Body, MimeType: "application/pdf"}
	if len(trackingNumbers) > 1 {
		label.TrackingNumbers = trackingNumbers
	}

	return []bg.Label{label}, nil
}

// Track maps the operation codes of a parcel.
func (c *Courier) Track(ctx context.Context, trackingNumber string) ([]bg.TrackingEvent, error) {
	data, err := c.Call(ctx, "track", core.M{"parcels": []core.M{{"id": trackingNumber}}})
	if err != nil {
		return nil, err
	}
	var parcel core.M
	if rows := core.Rows(data["parcels"]); len(rows) > 0 {
		parcel = rows[0]
	}
	if err := c.fail(ctx, core.Obj(parcel["error"]), 0); err != nil {
		return nil, err
	}
	events := []bg.TrackingEvent{}
	for _, op := range core.Rows(parcel["operations"]) {
		code := core.Str(op["operationCode"])
		events = append(events, bg.TrackingEvent{
			Courier:     Name,
			Status:      MapStatus(code),
			Description: core.Str(op["description"]),
			OccurredAt:  core.ParseTime(core.Str(op["dateTime"]), time.UTC),
			Location:    core.Str(op["place"]),
			Code:        code,
			Raw:         core.Raw(op),
		})
	}

	return events, nil
}

// Cancel cancels a shipment. It is sent once.
func (c *Courier) Cancel(ctx context.Context, trackingNumber string) error {
	_, err := c.Call(bg.WithoutRetries(ctx), "shipment/cancel", core.M{"shipmentId": trackingNumber, "comment": "Cancelled by the sender."})

	return err
}

// RequestPickup books a visit for the given shipments, or for all shipments of the user when
// none are given. It is sent once.
func (c *Courier) RequestPickup(ctx context.Context, r bg.PickupRequest) (bg.Pickup, error) {
	if err := r.Validate(); err != nil {
		return bg.Pickup{}, err
	}
	scope := "EXPLICIT_SHIPMENT_ID_LIST"
	if len(r.TrackingNumbers) == 0 {
		scope = "ALL_CREATED_BY_LOGGED_USER"
	}
	payload := core.M{
		"pickupDateTime":         r.Date.Format(time.DateOnly) + "T" + r.From() + ":00" + r.Date.Format("-0700"),
		"autoAdjustPickupDate":   true,
		"pickupScope":            scope,
		"explicitShipmentIdList": r.TrackingNumbers,
		"visitEndTime":           r.Until(),
	}
	if r.Contact != nil {
		payload["contactName"] = r.Contact.Name
		payload["phoneNumber"] = core.M{"number": bg.CleanPhone(r.Contact.Phone)}
	}
	ctx = bg.WithoutRetries(ctx)
	data, err := c.Call(ctx, "pickup", core.Merge(core.Filled(payload), r.Options))
	if err != nil {
		return bg.Pickup{}, err
	}
	orders := core.Rows(data["orders"])
	if len(orders) == 0 || core.Str(orders[0]["id"]) == "" {
		return bg.Pickup{}, c.http.Error(ctx, bg.ErrValidation, "Speedy did not return a pickup order.", 0)
	}
	order := orders[0]
	shipments := core.Strings(order["shipmentIds"])
	if len(shipments) == 0 {
		shipments = r.TrackingNumbers
	}

	return bg.Pickup{
		Courier: Name, ID: core.Str(order["id"]), TrackingNumbers: shipments,
		From: core.Str(order["pickupPeriodFrom"]), Until: core.Str(order["pickupPeriodTo"]), Raw: core.Raw(data),
	}, nil
}

// Sync reloads the office list into the cache.
func (c *Courier) Sync(ctx context.Context) ([]bg.ListCount, error) {
	return core.Sync(ctx, core.SyncLists(c))
}

// Call sends any Speedy method with the credentials added. Wrap ctx with bg.WithoutRetries for
// methods that change data.
func (c *Courier) Call(ctx context.Context, path string, payload map[string]any) (map[string]any, error) {
	return c.call(ctx, path, payload, 0)
}

func (c *Courier) call(ctx context.Context, path string, payload core.M, timeout time.Duration) (core.M, error) {
	auth, err := c.auth()
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(ctx, core.Request{Method: "POST", Path: strings.TrimLeft(path, "/"), JSON: core.Merge(auth, payload), Timeout: timeout})
	if err != nil {
		return nil, err
	}

	return c.handle(ctx, resp)
}

func (c *Courier) auth() (core.M, error) {
	user, err := core.Require(Name, "username", "SPEEDY_USERNAME", c.cfg.Username)
	if err != nil {
		return nil, err
	}
	pass, err := core.Require(Name, "password", "SPEEDY_PASSWORD", c.cfg.Password)
	if err != nil {
		return nil, err
	}

	return core.Filled(core.M{
		"userName":       user,
		"password":       pass,
		"language":       core.Or(c.cfg.Language, "BG"),
		"clientSystemId": core.OptInt(c.cfg.ClientSystemID),
	}), nil
}

func (c *Courier) handle(ctx context.Context, resp *core.Response) (core.M, error) {
	if err := c.http.Transport(ctx, resp, true); err != nil {
		return nil, err
	}
	data, err := c.http.Decode(ctx, resp)
	if err != nil {
		return nil, err
	}
	json := core.Obj(data)
	if err := c.fail(ctx, core.Obj(json["error"]), resp.Status); err != nil {
		return nil, err
	}
	if !resp.OK() {
		return nil, c.http.Error(ctx, bg.ErrValidation, fmt.Sprintf("Speedy rejected the request (HTTP %d).", resp.Status), resp.Status)
	}

	return json, nil
}

var authError = regexp.MustCompile(`(?i)password|парола|user ?name|потребител|not authori[sz]ed|authenticat`)

func (c *Courier) fail(ctx context.Context, e core.M, status int) error {
	if len(e) == 0 {
		return nil
	}
	message := core.Or(core.Str(e["message"]), "Speedy rejected the request.")
	code := core.Str(e["code"])
	if authError.MatchString(message) {
		return c.http.Coded(ctx, bg.ErrAuthentication, "Speedy rejected the username or password.", status, code)
	}
	field := core.Or(core.Str(e["component"]), core.Str(e["context"]))

	return c.http.Coded(ctx, bg.ErrValidation, message, status, code, bg.FieldError{Field: field, Message: message})
}

func (c *Courier) officesOfType(ctx context.Context, kind bg.OfficeType, cityID string) ([]bg.Office, error) {
	all, err := core.Remember(ctx, c.http, "offices:all", func(ctx context.Context) ([]bg.Office, error) {
		data, err := c.call(ctx, "location/office", core.M{"countryId": c.cfg.CountryID}, c.http.Settings.ListTimeout)
		if err != nil {
			return nil, err
		}
		offices := []bg.Office{}
		for _, row := range core.Rows(data["offices"]) {
			offices = append(offices, office(row))
		}

		return offices, nil
	})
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
	kind := bg.OfficeTypeOffice
	if core.Str(row["type"]) == "APT" {
		kind = bg.OfficeTypeLocker
	}

	return bg.Office{
		Courier:   Name,
		ID:        core.Str(row["id"]),
		Type:      kind,
		Name:      core.Str(row["name"]),
		CityID:    core.Or(core.Str(row["siteId"]), core.Str(address["siteId"])),
		CityName:  core.Str(address["siteName"]),
		PostCode:  core.Str(address["postCode"]),
		Address:   core.Or(core.Str(address["fullAddressString"]), core.Str(address["localAddressString"])),
		Latitude:  core.FloatPtr(address["y"]),
		Longitude: core.FloatPtr(address["x"]),
		WorkingHours: core.WeekHours(
			span(row["workingTimeFrom"], row["workingTimeTo"]),
			span(row["workingTimeHalfFrom"], row["workingTimeHalfTo"]),
			span(row["workingTimeDayOffFrom"], row["workingTimeDayOffTo"]),
		),
		Raw: core.Raw(row),
	}
}

func span(from, to any) string {
	f, t := core.Str(from), core.Str(to)
	if f == "" || t == "" {
		return ""
	}

	return f + "-" + t
}

func (c *Courier) quote(row core.M, serviceCode string) bg.Quote {
	price := core.Obj(row["price"])
	currency := core.Or(core.Str(price["currency"]), c.http.Settings.Currency)
	total, _ := core.Cents(price["total"])
	q := bg.Quote{
		Courier:      Name,
		Total:        bg.Money{Cents: total, Currency: currency},
		ServiceCode:  serviceCode,
		Raw:          core.Raw(row),
		Delivery:     detail(price, "net", currency),
		CODFee:       detail(price, "codPremium", currency),
		InsuranceFee: detail(price, "insurancePremium", currency),
	}
	if deadline := core.ParseTime(core.Str(row["deliveryDeadline"]), time.UTC); !deadline.IsZero() {
		q.ExpectedDelivery = deadline.Format(time.DateOnly)
	}
	if vat, ok := core.Cents(price["vat"]); ok {
		q.VAT = &bg.Money{Cents: vat, Currency: currency}
	}

	return q
}

// detail is one amount of ShipmentPrice.details. Speedy gives these amounts before VAT, with the
// VAT rate as a fraction (0.2 for 20%); the rate is returned in percent so the line can be
// compared with the total. "net" is the base price of the service before discounts and
// surcharges.
func detail(price core.M, key, currency string) *bg.PriceLine {
	d := core.Obj(core.Obj(price["details"])[key])
	amount, ok := core.Cents(d["amount"])
	if !ok {
		return nil
	}
	line := &bg.PriceLine{Amount: bg.Money{Cents: amount, Currency: currency}}
	if rate, ok := core.Float(d["vatPercent"]); ok {
		percent := math.Round(rate*100*10000) / 10000
		line.VATPercent = &percent
	}

	return line
}

// MapStatus maps an operation code from Appendix 1 of the Speedy Web API documentation.
func MapStatus(code string) bg.TrackingStatus {
	switch code {
	case "148":
		return bg.StatusCreated
	case "1", "2", "11", "21", "38", "39", "115", "116", "152", "176", "217":
		return bg.StatusInTransit
	case "12":
		return bg.StatusOutForDelivery
	case "134", "1134":
		return bg.StatusAtOffice
	case "-14":
		return bg.StatusDelivered
	case "44", "69", "136", "164", "169", "181", "190":
		return bg.StatusFailedAttempt
	case "111", "123", "124":
		return bg.StatusReturned
	case "121", "128":
		return bg.StatusCancelled
	}

	return bg.StatusUnknown
}

func (c *Courier) serviceID(r bg.ShipmentRequest) int {
	if id := core.Atoi(r.ServiceCode); id != 0 {
		return id
	}

	return c.cfg.ServiceID
}

func additionalServices(r bg.ShipmentRequest) core.M {
	services := core.M{}
	if r.HasCOD() {
		services["cod"] = core.M{"amount": bg.CentsToFloat(r.CODCents), "currencyCode": r.CurrencyOrDefault()}
	}
	if r.HasDeclaredValue() {
		services["declaredValue"] = core.M{"amount": bg.CentsToFloat(r.DeclaredValueCents)}
	}

	return services
}

func payment(r bg.ShipmentRequest) core.M {
	if r.Payer == bg.PayerSender {
		return core.M{"courierServicePayer": "SENDER"}
	}

	return core.M{"courierServicePayer": "RECIPIENT"}
}

func (c *Courier) content(r bg.ShipmentRequest) core.M {
	contents := []rune(r.ContentsOrDefault())
	content := core.M{"contents": string(contents[:min(len(contents), 100)]), "package": core.Or(c.cfg.Package, "BOX")}
	sized := false
	for _, p := range r.Parcels {
		sized = sized || p.WidthCm > 0
	}
	if len(r.Parcels) == 1 && !sized {
		content["parcelsCount"] = 1
		content["totalWeight"] = r.TotalWeightKg()

		return content
	}
	parcels := make([]core.M, 0, len(r.Parcels))
	for i, p := range r.Parcels {
		parcel := core.M{"seqNo": i + 1, "weight": p.WeightKg, "ref1": p.Reference}
		if p.WidthCm > 0 {
			parcel["size"] = core.M{"width": p.WidthCm, "height": p.HeightCm, "depth": p.LengthCm}
		}
		parcels = append(parcels, core.Filled(parcel))
	}
	content["parcels"] = parcels

	return content
}

func contact(p bg.Party) core.M {
	out := core.M{
		"phone1":        core.M{"number": bg.CleanPhone(p.Phone)},
		"privatePerson": p.CompanyName == "",
		"clientName":    core.Or(p.CompanyName, p.Name),
	}
	if p.CompanyName != "" {
		out["contactName"] = p.Name
	}
	if p.Email != "" {
		out["email"] = p.Email
	}

	return out
}

func (c *Courier) shipmentSender(sender bg.Party) core.M {
	clientID, contract := core.OptInt(c.cfg.ClientID).(int)
	var data core.M
	if contract {
		data = core.M{"clientId": clientID, "phone1": core.M{"number": bg.CleanPhone(sender.Phone)}}
	} else {
		data = contact(sender)
	}
	if sender.ToOffice() {
		data["dropoffOfficeId"] = core.Atoi(sender.OfficeID)
	} else if !contract && sender.Address != nil {
		data["address"] = c.address(*sender.Address)
	}

	return data
}

func (c *Courier) shipmentRecipient(receiver bg.Party) core.M {
	data := contact(receiver)
	if receiver.ToOffice() {
		data["pickupOfficeId"] = core.Atoi(receiver.OfficeID)
	} else if receiver.Address != nil {
		data["address"] = c.address(*receiver.Address)
	}

	return data
}

func (c *Courier) calculationSender(sender bg.Party) core.M {
	if sender.ToOffice() {
		return core.M{"dropoffOfficeId": core.Atoi(sender.OfficeID)}
	}
	if id, ok := core.OptInt(c.cfg.ClientID).(int); ok {
		return core.M{"clientId": id}
	}
	if sender.Address != nil {
		return core.M{"privatePerson": sender.CompanyName == "", "addressLocation": c.location(*sender.Address)}
	}

	return nil
}

func (c *Courier) calculationRecipient(receiver bg.Party) core.M {
	if receiver.ToOffice() {
		return core.M{"privatePerson": receiver.CompanyName == "", "pickupOfficeId": core.Atoi(receiver.OfficeID)}
	}

	return core.M{"privatePerson": receiver.CompanyName == "", "addressLocation": c.location(*receiver.Address)}
}

func (c *Courier) location(a bg.Address) core.M {
	if a.CityID != "" {
		return core.M{"countryId": c.cfg.CountryID, "siteId": core.Atoi(a.CityID)}
	}

	return core.Filled(core.M{"countryId": c.cfg.CountryID, "siteName": a.CityName, "postCode": a.PostCode})
}

func (c *Courier) address(a bg.Address) core.M {
	out := c.location(a)
	fields := core.M{
		"streetNo":    a.StreetNo,
		"blockNo":     a.Block,
		"entranceNo":  a.Entrance,
		"floorNo":     a.Floor,
		"apartmentNo": a.Apartment,
		"addressNote": a.Note,
	}
	if a.StreetID != "" {
		fields["streetId"] = core.Atoi(a.StreetID)
	} else {
		fields["streetName"] = a.Street
	}
	if a.QuarterID != "" {
		fields["complexId"] = core.Atoi(a.QuarterID)
	} else {
		fields["complexName"] = a.Quarter
	}

	return core.Filled(core.Merge(out, fields))
}
