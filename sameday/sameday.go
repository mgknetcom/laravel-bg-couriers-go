// Package sameday is the Sameday courier, Bulgarian API (https://sameday-api-bg.demo.zitec.com).
// It covers easybox lockers, PUDO points and door delivery.
//
// It logs in with X-AUTH-USERNAME and X-AUTH-PASSWORD and keeps the X-AUTH-TOKEN in the cache.
// Write requests are form encoded, as the API expects.
package sameday

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/core"
)

// Name is the courier name.
const Name = "sameday"

const (
	// SandboxURL is the Sameday demo.
	SandboxURL = "https://sameday-api-bg.demo.zitec.com"
	// LiveURL is the production API.
	LiveURL = "https://api.sameday.bg"

	oohLocker = 0
	maxPages  = 50
)

// Config holds the Sameday settings. The zero value talks to the demo. The ids come from
// /api/client/pickup-points and /api/client/services.
type Config struct {
	Username string
	Password string
	// Live switches from the demo to the production API (SAMEDAY_SANDBOX=false).
	Live bool
	// BaseURL replaces both hosts.
	BaseURL         string
	PickupPointID   string
	ContactPersonID string
	// ServiceID is used for door delivery, LockerServiceID for easybox and PUDOServiceID for
	// PUDO points.
	ServiceID       string
	LockerServiceID string
	PUDOServiceID   string
	// PaperSize is A6 by default.
	PaperSize string
}

// String hides the password.
func (c Config) String() string {
	return fmt.Sprintf("sameday.Config{Username:%q Password:%s Live:%t PickupPointID:%q}", c.Username, core.Secret(c.Password), c.Live, c.PickupPointID)
}

// GoString hides the password.
func (c Config) GoString() string { return c.String() }

// LogValue hides the password in slog records.
func (c Config) LogValue() slog.Value { return slog.StringValue(c.String()) }

// FromEnv reads SAMEDAY_USERNAME, SAMEDAY_PASSWORD, SAMEDAY_SANDBOX, SAMEDAY_PICKUP_POINT_ID,
// SAMEDAY_CONTACT_PERSON_ID, SAMEDAY_SERVICE_ID, SAMEDAY_LOCKER_SERVICE_ID,
// SAMEDAY_PUDO_SERVICE_ID and SAMEDAY_PAPER_SIZE.
func FromEnv(getenv func(string) string) Config {
	return Config{
		Username:        getenv("SAMEDAY_USERNAME"),
		Password:        getenv("SAMEDAY_PASSWORD"),
		Live:            core.False(getenv("SAMEDAY_SANDBOX")),
		PickupPointID:   getenv("SAMEDAY_PICKUP_POINT_ID"),
		ContactPersonID: getenv("SAMEDAY_CONTACT_PERSON_ID"),
		ServiceID:       getenv("SAMEDAY_SERVICE_ID"),
		LockerServiceID: getenv("SAMEDAY_LOCKER_SERVICE_ID"),
		PUDOServiceID:   getenv("SAMEDAY_PUDO_SERVICE_ID"),
		PaperSize:       getenv("SAMEDAY_PAPER_SIZE"),
	}
}

// Courier is the Sameday courier. It is safe for concurrent use.
type Courier struct {
	core.Base
	cfg   Config
	http  *core.Client
	token *core.Token
}

var _ bg.Courier = (*Courier)(nil)
var _ bg.Syncer = (*Courier)(nil)

// New returns the Sameday courier. Missing settings are reported by the first call.
func New(cfg Config, options ...bg.Option) *Courier {
	c := &Courier{
		Base: core.Base{Courier: Name, Caps: []bg.Capability{
			bg.CapCities, bg.CapOffices, bg.CapLockers, bg.CapQuote, bg.CapCreateShipment, bg.CapLabel, bg.CapTracking, bg.CapCancel,
		}},
		cfg: cfg,
	}
	c.http = &core.Client{
		Name:     Name,
		Settings: bg.NewSettings(options...),
		BaseURL: func() (string, error) {
			switch {
			case cfg.BaseURL != "":
				return strings.TrimRight(cfg.BaseURL, "/"), nil
			case cfg.Live:
				return LiveURL, nil
			}

			return SandboxURL, nil
		},
		Secrets: func() []string { return []string{cfg.Password} },
	}
	c.token = &core.Token{
		Client: c.http,
		Owner:  func() (string, error) { return core.Require(Name, "username", "SAMEDAY_USERNAME", cfg.Username) },
		Fetch:  c.fetchToken,
		Apply:  func(r *core.Request, token string) { r.Header.Set("X-AUTH-TOKEN", token) },
	}

	return c
}

// Limits says that creating the AWB already books the collection.
func (c *Courier) Limits() bg.Limits {
	l := bg.DefaultLimits()
	l.PickupWithShipment = true

	return l
}

// Cities searches by name or, for digits, by post code.
func (c *Courier) Cities(ctx context.Context, query string, limit int) ([]bg.City, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []bg.City{}, nil
	}
	filter := url.Values{"page": {"1"}, "countPerPage": {fmt.Sprint(max(1, limit))}}
	if core.Digits(query) {
		filter.Set("postalCode", query)
	} else {
		filter.Set("name", query)
	}
	data, err := c.Get(ctx, "api/geolocation/city", filter)
	if err != nil {
		return nil, err
	}
	cities := []bg.City{}
	for _, row := range core.Rows(data["data"]) {
		cities = append(cities, bg.City{
			Courier:     Name,
			ID:          core.Str(row["id"]),
			Name:        core.Str(row["name"]),
			PostCode:    core.Str(row["postalCode"]),
			Region:      core.Str(core.Obj(row["county"])["name"]),
			CountryCode: "BG",
			Raw:         core.Raw(row),
		})
	}

	return cities, nil
}

// Offices lists PUDO partner points. cityID is matched against the city name or the post code,
// because the ooh-locations return city names and not ids.
func (c *Courier) Offices(ctx context.Context, cityID string) ([]bg.Office, error) {
	return c.locations(ctx, bg.OfficeTypeOffice, cityID)
}

// Lockers lists easybox lockers. cityID works like in Offices.
func (c *Courier) Lockers(ctx context.Context, cityID string) ([]bg.Office, error) {
	return c.locations(ctx, bg.OfficeTypeLocker, cityID)
}

// Quote estimates the cost of the AWB.
func (c *Courier) Quote(ctx context.Context, r bg.ShipmentRequest) (bg.Quote, error) {
	if err := r.Validate(); err != nil {
		return bg.Quote{}, err
	}
	body, err := c.awb(r)
	if err != nil {
		return bg.Quote{}, err
	}
	for _, key := range []string{"clientInternalReference", "observation", "lockerLastMile", "oohLastMile"} {
		delete(body, key)
	}
	data, err := c.Post(ctx, "api/awb/estimate-cost", body)
	if err != nil {
		return bg.Quote{}, err
	}
	cents, _ := core.Cents(data["amount"])

	return bg.Quote{
		Courier:     Name,
		Total:       bg.Money{Cents: cents, Currency: core.Or(core.Str(data["currency"]), c.http.Settings.Currency)},
		ServiceCode: core.Str(body["service"]),
		Raw:         core.Raw(data),
	}, nil
}

// CreateShipment creates the AWB, which also books the collection. It is sent once.
func (c *Courier) CreateShipment(ctx context.Context, r bg.ShipmentRequest) (bg.Shipment, error) {
	if err := r.Validate(); err != nil {
		return bg.Shipment{}, err
	}
	body, err := c.awb(r)
	if err != nil {
		return bg.Shipment{}, err
	}
	ctx = bg.WithoutRetries(ctx)
	data, err := c.Post(ctx, "api/awb", body)
	if err != nil {
		return bg.Shipment{}, err
	}
	number := core.Str(data["awbNumber"])
	if number == "" {
		return bg.Shipment{}, c.http.Error(ctx, bg.ErrValidation, "Sameday did not return an AWB number.", 0)
	}
	parcels := core.Pluck(data["parcels"], "awbNumber")
	if len(parcels) == 0 {
		parcels = []string{number}
	}
	s := bg.Shipment{Courier: Name, TrackingNumber: number, ParcelIDs: parcels, LabelURL: core.Str(data["pdfLink"]), Raw: core.Raw(data)}
	if cost, ok := core.Cents(data["awbCost"]); ok {
		s.Price = &bg.Quote{Courier: Name, Total: bg.Money{Cents: cost, Currency: r.CurrencyOrDefault()}, ServiceCode: core.Str(body["service"]), Raw: core.Raw(data)}
	}

	return s, nil
}

// RequestPickup is not supported: creating the AWB already books the collection from your
// pickup point (SAMEDAY_PICKUP_POINT_ID).
func (c *Courier) RequestPickup(context.Context, bg.PickupRequest) (bg.Pickup, error) {
	return bg.Pickup{}, bg.Unsupported(Name, bg.CapPickup, "Creating the AWB already books the collection from your pickup point.")
}

// Label downloads the PDF of an AWB in the asked or configured size.
func (c *Courier) Label(ctx context.Context, trackingNumber string, size bg.PaperSize) (bg.Label, error) {
	paper := core.PaperSize(size, c.cfg.PaperSize, bg.A6)
	resp, err := c.token.Do(ctx, core.Request{Method: "GET", Path: "api/awb/download/" + url.PathEscape(trackingNumber) + "/" + string(paper), Accept: "application/pdf"})
	if err != nil {
		return bg.Label{}, err
	}
	if !resp.OK() {
		_, err := c.handle(ctx, resp)

		return bg.Label{}, err
	}

	return bg.Label{Courier: Name, TrackingNumber: trackingNumber, Contents: resp.Body, MimeType: "application/pdf"}, nil
}

// Labels downloads one PDF per AWB.
func (c *Courier) Labels(ctx context.Context, trackingNumbers []string, size bg.PaperSize) ([]bg.Label, error) {
	return core.Labels(trackingNumbers, func(n string) (bg.Label, error) { return c.Label(ctx, n, size) })
}

// Track returns the expedition history, oldest first.
func (c *Courier) Track(ctx context.Context, trackingNumber string) ([]bg.TrackingEvent, error) {
	data, err := c.Get(ctx, "api/client/awb/"+url.PathEscape(trackingNumber)+"/status", nil)
	if err != nil {
		return nil, err
	}
	events := []bg.TrackingEvent{}
	for _, row := range core.Rows(data["expeditionHistory"]) {
		events = append(events, bg.TrackingEvent{
			Courier:     Name,
			Status:      MapStatus(core.Str(row["status"]), core.Str(row["statusLabel"]), core.Str(row["statusState"])),
			Description: core.Or(core.Str(row["statusLabel"]), core.Str(row["status"])),
			OccurredAt:  core.ParseTime(core.Str(row["statusDate"]), core.Sofia),
			Location:    core.Or(core.Str(row["transitLocation"]), core.Str(row["county"])),
			Code:        core.Str(row["statusId"]),
			Raw:         core.Raw(row),
		})
	}

	return core.OldestFirst(events), nil
}

// Cancel deletes the AWB. It is sent once.
func (c *Courier) Cancel(ctx context.Context, trackingNumber string) error {
	ctx = bg.WithoutRetries(ctx)
	resp, err := c.token.Do(ctx, core.Request{Method: "DELETE", Path: "api/awb/" + url.PathEscape(trackingNumber)})
	if err != nil {
		return err
	}
	_, err = c.handle(ctx, resp)

	return err
}

// Sync reloads the ooh-locations (offices and lockers) into the cache.
func (c *Courier) Sync(ctx context.Context) ([]bg.ListCount, error) {
	return core.Sync(ctx, core.SyncLists(c))
}

// Get sends any GET request with the token.
func (c *Courier) Get(ctx context.Context, path string, query url.Values) (map[string]any, error) {
	resp, err := c.token.Do(ctx, core.Request{Method: "GET", Path: strings.TrimLeft(path, "/"), Query: query})
	if err != nil {
		return nil, err
	}

	return c.handle(ctx, resp)
}

// Post sends any form POST with the token. Wrap ctx with bg.WithoutRetries for requests that
// change data.
func (c *Courier) Post(ctx context.Context, path string, body map[string]any) (map[string]any, error) {
	resp, err := c.token.Do(ctx, core.Request{Method: "POST", Path: strings.TrimLeft(path, "/"), Form: body})
	if err != nil {
		return nil, err
	}

	return c.handle(ctx, resp)
}

func (c *Courier) awb(r bg.ShipmentRequest) (core.M, error) {
	pickupPoint, err := core.Require(Name, "pickup_point_id", "SAMEDAY_PICKUP_POINT_ID", c.cfg.PickupPointID)
	if err != nil {
		return nil, err
	}
	contactPerson, err := core.Require(Name, "contact_person_id", "SAMEDAY_CONTACT_PERSON_ID", c.cfg.ContactPersonID)
	if err != nil {
		return nil, err
	}
	service := r.ServiceCode
	if service == "" {
		if service, err = c.serviceFor(r.Receiver); err != nil {
			return nil, err
		}
	}
	var cod, insured any = 0, 0
	if r.HasCOD() {
		cod = bg.CentsToFloat(r.CODCents)
	}
	if r.HasDeclaredValue() {
		insured = bg.CentsToFloat(r.DeclaredValueCents)
	}
	parcels := make([]core.M, 0, len(r.Parcels))
	for _, p := range r.Parcels {
		parcels = append(parcels, core.Filled(core.M{"weight": p.WeightKg, "width": core.Positive(p.WidthCm), "length": core.Positive(p.LengthCm), "height": core.Positive(p.HeightCm)}))
	}
	contents := []rune(r.ContentsOrDefault())
	body := core.M{
		"pickupPoint":   pickupPoint,
		"contactPerson": contactPerson,
		"packageType":   0,
		"packageNumber": len(r.Parcels),
		"packageWeight": r.TotalWeightKg(),
		"service":       service,
		// 1 = the client (you) pays. Sameday does not offer recipient payment over the API.
		"awbPayment":       1,
		"cashOnDelivery":   cod,
		"insuredValue":     insured,
		"thirdPartyPickup": 0,
		"awbRecipient":     recipient(r.Receiver),
		"parcels":          parcels,
		"observation":      string(contents[:min(len(contents), 100)]),
		"currency":         r.CurrencyOrDefault(),
	}
	if r.Reference != "" {
		body["clientInternalReference"] = r.Reference
	}
	if r.Receiver.ToOffice() {
		if r.Receiver.ToLocker() {
			body["lockerLastMile"] = r.Receiver.OfficeID
		} else {
			body["oohLastMile"] = r.Receiver.OfficeID
		}
	}

	return core.Merge(body, r.Options), nil
}

func (c *Courier) serviceFor(receiver bg.Party) (string, error) {
	switch {
	case receiver.ToLocker():
		return core.Require(Name, "locker_service_id", "SAMEDAY_LOCKER_SERVICE_ID", c.cfg.LockerServiceID)
	case receiver.ToOffice():
		return core.Require(Name, "pudo_service_id", "SAMEDAY_PUDO_SERVICE_ID", c.cfg.PUDOServiceID)
	}

	return core.Require(Name, "service_id", "SAMEDAY_SERVICE_ID", c.cfg.ServiceID)
}

func recipient(p bg.Party) core.M {
	out := core.M{"name": p.Name, "phoneNumber": bg.CleanPhone(p.Phone), "personType": 0}
	if p.CompanyName != "" {
		out["personType"] = 1
		out["companyName"] = p.CompanyName
	}
	if p.Email != "" {
		out["email"] = p.Email
	}
	a := p.Address
	if a == nil {
		return out
	}
	if a.CityID != "" && core.Digits(a.CityID) {
		out["city"] = core.Atoi(a.CityID)
	} else {
		out["cityString"] = a.CityName
	}
	if a.Region != "" {
		if core.Digits(a.Region) {
			out["county"] = core.Atoi(a.Region)
		} else {
			out["countyString"] = a.Region
		}
	}
	out["address"] = a.Line()
	if a.PostCode != "" {
		out["postalCode"] = a.PostCode
	}

	return out
}

func (c *Courier) locations(ctx context.Context, kind bg.OfficeType, cityID string) ([]bg.Office, error) {
	all, err := core.Remember(ctx, c.http, "ooh-locations", func(ctx context.Context) ([]bg.Office, error) {
		locations := []bg.Office{}
		for page := 1; page <= maxPages; page++ {
			data, err := c.Get(ctx, "api/client/ooh-locations", url.Values{"page": {fmt.Sprint(page)}, "countPerPage": {"500"}})
			if err != nil {
				return nil, err
			}
			for _, row := range core.Rows(data["data"]) {
				locations = append(locations, location(row))
			}
			if page >= core.Int(data["pages"], 1) {
				break
			}
		}

		return locations, nil
	})
	if err != nil {
		return nil, err
	}
	out := []bg.Office{}
	for _, o := range all {
		if o.Type == kind && (cityID == "" || o.PostCode == cityID || strings.EqualFold(o.CityName, cityID)) {
			out = append(out, o)
		}
	}

	return out, nil
}

var days = map[int]string{1: "mon", 2: "tue", 3: "wed", 4: "thu", 5: "fri", 6: "sat", 7: "sun"}

func location(row core.M) bg.Office {
	hours := map[string]string{}
	for _, entry := range core.Rows(row["schedule"]) {
		day := days[core.Int(entry["day"], 0)]
		open, closing := core.Str(entry["openingHour"]), core.Str(entry["closingHour"])
		if day != "" && open != "" && closing != "" {
			hours[day] = first5(open) + "-" + first5(closing)
		}
	}
	kind := bg.OfficeTypeOffice
	if core.Int(row["oohType"], oohLocker) == oohLocker {
		kind = bg.OfficeTypeLocker
	}

	return bg.Office{
		Courier:      Name,
		ID:           core.Or(core.Str(row["oohId"]), core.Str(row["lockerId"])),
		Type:         kind,
		Name:         core.Str(row["name"]),
		CityName:     core.Str(row["city"]),
		PostCode:     core.Str(row["postalCode"]),
		Address:      core.Str(row["address"]),
		Latitude:     core.FloatPtr(row["lat"]),
		Longitude:    core.FloatPtr(row["lng"]),
		WorkingHours: hours,
		Raw:          core.Raw(row),
	}
}

func first5(s string) string {
	if len(s) > 5 {
		return s[:5]
	}

	return s
}

var statusRules = []struct {
	pattern *regexp.Regexp
	status  bg.TrackingStatus
}{
	{regexp.MustCompile(`анулир|cancel|anulat`), bg.StatusCancelled},
	{regexp.MustCompile(`върн|return|retur`), bg.StatusReturned},
	{regexp.MustCompile(`отказ|refuz|refused`), bg.StatusRefused},
	{regexp.MustCompile(`неуспеш|failed|nereusit`), bg.StatusFailedAttempt},
	{regexp.MustCompile(`доставен|delivered|livrat`), bg.StatusDelivered},
	{regexp.MustCompile(`easybox|locker|pudo|за получаване|ready for pick`), bg.StatusAtOffice},
	{regexp.MustCompile(`в доставка|out for delivery|în livrare|in livrare`), bg.StatusOutForDelivery},
	{regexp.MustCompile(`създаден|awb created|creat`), bg.StatusCreated},
}

// MapStatus maps a Sameday status by its words: Sameday has many status ids and no public
// list. The original id stays in TrackingEvent.Code.
func MapStatus(status, label, state string) bg.TrackingStatus {
	var parts []string
	for _, p := range []string{status, label, state} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	text := strings.ToLower(strings.Join(parts, " "))
	if text == "" {
		return bg.StatusUnknown
	}
	for _, rule := range statusRules {
		if rule.pattern.MatchString(text) {
			return rule.status
		}
	}

	return bg.StatusInTransit
}

func (c *Courier) fetchToken(ctx context.Context) (string, time.Duration, error) {
	user, err := core.Require(Name, "username", "SAMEDAY_USERNAME", c.cfg.Username)
	if err != nil {
		return "", 0, err
	}
	pass, err := core.Require(Name, "password", "SAMEDAY_PASSWORD", c.cfg.Password)
	if err != nil {
		return "", 0, err
	}
	resp, err := c.http.Do(ctx, core.Request{
		Method: "POST", Path: "api/authenticate", Form: core.M{"remember_me": 1},
		Header: map[string][]string{"X-Auth-Username": {user}, "X-Auth-Password": {pass}},
	})
	if err != nil {
		return "", 0, err
	}
	if resp.Status == 400 || resp.Status == 401 || resp.Status == 403 {
		return "", 0, c.http.Error(ctx, bg.ErrAuthentication, "Sameday rejected the username or password.", resp.Status)
	}
	data, err := c.handle(ctx, resp)
	if err != nil {
		return "", 0, err
	}
	token := core.Str(data["token"])
	if token == "" {
		return "", 0, c.http.Error(ctx, bg.ErrAuthentication, "Sameday did not return a token.", 0)
	}
	ttl := time.Hour
	if expires := core.ParseTime(core.Str(data["expire_at"]), core.Sofia); !expires.IsZero() {
		ttl = time.Until(expires) - 5*time.Minute
	}

	return token, ttl, nil
}

func (c *Courier) handle(ctx context.Context, resp *core.Response) (core.M, error) {
	if resp.OK() {
		data, err := c.http.Decode(ctx, resp)

		return core.Obj(data), err
	}
	if err := c.http.Transport(ctx, resp, true); err != nil {
		return nil, err
	}
	data, err := c.http.Decode(ctx, resp)
	if err != nil {
		return nil, err
	}
	answer := core.Obj(data)
	var body struct {
		Errors json.RawMessage `json:"errors"`
	}
	var fields []bg.FieldError
	if json.Unmarshal(resp.Body, &body) == nil {
		fields = formErrors(body.Errors, "", nil)
	}
	message := core.Or(core.Str(answer["message"]), fmt.Sprintf("Sameday rejected the request (HTTP %d).", resp.Status))
	if len(fields) > 0 {
		texts := make([]string, 0, len(fields))
		for _, f := range fields {
			texts = append(texts, f.Message)
		}
		message += ": " + strings.Join(texts, "; ")
	}

	return nil, c.http.Coded(ctx, bg.ErrValidation, message, resp.Status, core.Str(answer["code"]), fields...)
}

// formErrors flattens Symfony form errors, {"children": {"field": {"errors": [...],
// "children": {...}}}}, into field paths in the order of the answer. The first message of a
// field wins.
func formErrors(node json.RawMessage, path string, found []bg.FieldError) []bg.FieldError {
	var n struct {
		Errors   []any           `json:"errors"`
		Children json.RawMessage `json:"children"`
	}
	if json.Unmarshal(node, &n) != nil {
		return found
	}
	key := core.Or(path, "error")
	for _, e := range n.Errors {
		if text, ok := e.(string); ok && !hasField(found, key) {
			found = append(found, bg.FieldError{Field: key, Message: text})
		}
	}
	core.EachKey(n.Children, func(field string, child json.RawMessage) {
		if path != "" {
			field = path + "." + field
		}
		found = formErrors(child, field, found)
	})

	return found
}

func hasField(fields []bg.FieldError, name string) bool {
	for _, f := range fields {
		if f.Field == name {
			return true
		}
	}

	return false
}
