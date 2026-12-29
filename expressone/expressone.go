// Package expressone is the Express One courier, REST API v1 at
// https://system.expressone.bg/api/web/1/.
//
// It logs in with two steps (authorize, then accesstoken) and sends the token as
// X-Access-Token. Every answer is {status, message, data}; a message without data is an error.
package expressone

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/core"
)

// Name is the courier name.
const Name = "expressone"

// DefaultBaseURL is the only Express One host. The REST account is separate from the
// my.expressone.bg login.
const DefaultBaseURL = "https://system.expressone.bg/api/web/1"

// lockerType is the LOCATION_TYPE of an EXOBOX locker in list-office.
const lockerType = "4"

// Config holds the Express One settings.
type Config struct {
	Username string
	Password string
	BaseURL  string
	// CountryID is 100 (Bulgaria) by default.
	CountryID int
	// SenderObjectID is the id of your sending address from list-object, when you have several.
	SenderObjectID string
	// PaperSize is A4, A6 or empty for the label setting of your account.
	PaperSize string
}

// String hides the password.
func (c Config) String() string {
	return fmt.Sprintf("expressone.Config{Username:%q Password:%s BaseURL:%q}", c.Username, core.Secret(c.Password), c.BaseURL)
}

// GoString hides the password.
func (c Config) GoString() string { return c.String() }

// LogValue hides the password in slog records.
func (c Config) LogValue() slog.Value { return slog.StringValue(c.String()) }

// FromEnv reads EXPRESSONE_USERNAME, EXPRESSONE_PASSWORD, EXPRESSONE_BASE_URL,
// EXPRESSONE_SENDER_OBJECT_ID and EXPRESSONE_PAPER_SIZE.
func FromEnv(getenv func(string) string) Config {
	return Config{
		Username:       getenv("EXPRESSONE_USERNAME"),
		Password:       getenv("EXPRESSONE_PASSWORD"),
		BaseURL:        getenv("EXPRESSONE_BASE_URL"),
		SenderObjectID: getenv("EXPRESSONE_SENDER_OBJECT_ID"),
		PaperSize:      getenv("EXPRESSONE_PAPER_SIZE"),
	}
}

// Courier is the Express One courier. It is safe for concurrent use.
type Courier struct {
	core.Base
	cfg   Config
	http  *core.Client
	token *core.Token
}

var _ bg.Courier = (*Courier)(nil)
var _ bg.Syncer = (*Courier)(nil)

var accessToken = regexp.MustCompile(`(?i)access token`)

// New returns the Express One courier. Missing credentials are reported by the first call.
func New(cfg Config, options ...bg.Option) *Courier {
	if cfg.CountryID == 0 {
		cfg.CountryID = 100
	}
	c := &Courier{Base: core.Base{Courier: Name, Caps: bg.AllCapabilities()}, cfg: cfg}
	c.http = &core.Client{
		Name:     Name,
		Settings: bg.NewSettings(options...),
		BaseURL:  func() (string, error) { return strings.TrimRight(core.Or(cfg.BaseURL, DefaultBaseURL), "/"), nil },
		Secrets:  func() []string { return []string{cfg.Password} },
	}
	c.token = &core.Token{
		Client: c.http,
		Owner:  func() (string, error) { return core.Require(Name, "username", "EXPRESSONE_USERNAME", cfg.Username) },
		Fetch:  c.fetchToken,
		Apply:  func(r *core.Request, token string) { r.Header.Set("X-Access-Token", token) },
		Rejected: func(resp *core.Response) bool {
			if resp.Status == 401 {
				return true
			}
			data, err := c.http.Decode(context.Background(), resp)

			return err == nil && accessToken.MatchString(core.Str(core.Obj(data)["message"]))
		},
	}

	return c
}

// Cities searches the country city list, which is loaded once and cached.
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

// Streets lists streets (type 1) and quarters (type 2) of a city, loaded once per city and
// filtered locally.
func (c *Courier) Streets(ctx context.Context, cityID, query string, limit int) ([]bg.Street, error) {
	all, err := core.Remember(ctx, c.http, "streets:"+cityID, func(ctx context.Context) ([]bg.Street, error) {
		data, err := c.Post(ctx, "list-street", map[string]any{"city_id": core.Atoi(cityID)})
		if err != nil {
			return nil, err
		}
		streets := []bg.Street{}
		for _, row := range core.Rows(data) {
			kind := bg.StreetTypeStreet
			if core.Str(row["STREET_TYPE_ID"]) == "2" {
				kind = bg.StreetTypeQuarter
			}
			streets = append(streets, bg.Street{
				Courier: Name,
				ID:      core.Str(row["ID"]),
				Name:    strings.TrimSpace(core.Str(row["TYPE_NAME"]) + " " + core.Str(row["NAME"])),
				CityID:  core.Or(core.Str(row["CITY_ID"]), cityID),
				Type:    kind,
				Raw:     core.Raw(row),
			})
		}

		return streets, nil
	})
	if err != nil {
		return nil, err
	}

	return core.FilterStreets(all, query, limit), nil
}

// Offices lists staffed offices.
func (c *Courier) Offices(ctx context.Context, cityID string) ([]bg.Office, error) {
	return c.officesOfType(ctx, bg.OfficeTypeOffice, cityID)
}

// Lockers lists EXOBOX lockers.
func (c *Courier) Lockers(ctx context.Context, cityID string) ([]bg.Office, error) {
	return c.officesOfType(ctx, bg.OfficeTypeLocker, cityID)
}

// Quote calls calculate-bol, which prices by destination city, weight, cash on delivery and
// insurance only.
func (c *Courier) Quote(ctx context.Context, r bg.ShipmentRequest) (bg.Quote, error) {
	if err := r.Validate(); err != nil {
		return bg.Quote{}, err
	}
	cityID, err := c.receiverCityID(ctx, r.Receiver)
	if err != nil {
		return bg.Quote{}, err
	}
	answer, err := c.Post(ctx, "calculate-bol", core.Filled(core.M{
		"WEIGHT":              r.TotalWeightKg(),
		"COD":                 money(r.HasCOD(), r.CODCents),
		"INSURANCE":           money(r.HasDeclaredValue(), r.DeclaredValueCents),
		"RECEIVER_COUNTRY_ID": c.cfg.CountryID,
		"RECEIVER_CITY_ID":    cityID,
		"FIX_HOUR":            0,
		"RETURN_RECEIPT":      0,
		"RETURN_DOCUMENTS":    0,
	}))
	if err != nil {
		return bg.Quote{}, err
	}
	data := core.Obj(answer)
	currency := c.http.Settings.Currency
	total, _ := core.Cents(data["TOTAL"])
	q := bg.Quote{
		Courier:      Name,
		Total:        bg.Money{Cents: total, Currency: currency},
		ServiceCode:  r.ServiceCode,
		Raw:          core.Raw(data),
		Delivery:     amount(data, "TAX_SERVICE", currency),
		InsuranceFee: amount(data, "TAX_INSURANCE", currency),
	}
	if vat := amount(data, "TAX_VAT", currency); vat != nil {
		q.VAT = &vat.Amount
	}

	return q, nil
}

// amount is a part of the calculate-bol answer. There is no cash on delivery fee in it.
func amount(data core.M, key, currency string) *bg.PriceLine {
	cents, ok := core.Cents(data[key])
	if !ok {
		return nil
	}

	return &bg.PriceLine{Amount: bg.Money{Cents: cents, Currency: currency}}
}

// CreateShipment creates the bill of lading. It is sent once.
func (c *Courier) CreateShipment(ctx context.Context, r bg.ShipmentRequest) (bg.Shipment, error) {
	if err := r.Validate(); err != nil {
		return bg.Shipment{}, err
	}
	ctx = bg.WithoutRetries(ctx)
	answer, err := c.Post(ctx, "create-bol", core.Merge(c.billOfLading(r), r.Options))
	if err != nil {
		return bg.Shipment{}, err
	}
	data := core.Obj(answer)
	number := core.Str(data["BILLOFLADING"])
	if number == "" {
		return bg.Shipment{}, c.http.Error(ctx, bg.ErrValidation, "Express One did not return a bill of lading number.", 0)
	}
	s := bg.Shipment{Courier: Name, TrackingNumber: number, ParcelIDs: []string{number}, Raw: core.Raw(data)}
	if total, ok := core.Cents(data["TOTAL"]); ok {
		s.Price = &bg.Quote{Courier: Name, Total: bg.Money{Cents: total, Currency: c.http.Settings.Currency}, Raw: core.Raw(data)}
	}

	return s, nil
}

// Label calls print-bol, which returns the PDF as base64. A4 asks for the "PDF" format, A6 for
// the "label" format, no size uses the setting of the Express One account.
func (c *Courier) Label(ctx context.Context, trackingNumber string, size bg.PaperSize) (bg.Label, error) {
	if size == "" {
		size = bg.PaperSize(strings.ToUpper(c.cfg.PaperSize))
	}
	format := 0
	switch size {
	case bg.A4:
		format = 1
	case bg.A6:
		format = 2
	}
	answer, err := c.Post(ctx, "print-bol", map[string]any{"bol_id": trackingNumber, "pdfformat": format})
	if err != nil {
		return bg.Label{}, err
	}
	pdf, err := base64.StdEncoding.DecodeString(core.Str(core.Obj(answer)["LABEL"]))
	if err != nil || len(pdf) == 0 {
		return bg.Label{}, c.http.Error(ctx, bg.ErrValidation, "Express One did not return a label.", 0)
	}

	return bg.Label{Courier: Name, TrackingNumber: trackingNumber, Contents: pdf, MimeType: "application/pdf"}, nil
}

// Labels prints one PDF per bill of lading.
func (c *Courier) Labels(ctx context.Context, trackingNumbers []string, size bg.PaperSize) ([]bg.Label, error) {
	return core.Labels(trackingNumbers, func(n string) (bg.Label, error) { return c.Label(ctx, n, size) })
}

// Track returns the events, oldest first, with statuses read from their text.
func (c *Courier) Track(ctx context.Context, trackingNumber string) ([]bg.TrackingEvent, error) {
	answer, err := c.Post(ctx, "track-bol", map[string]any{"bol_id": trackingNumber})
	if err != nil {
		return nil, err
	}
	events := []bg.TrackingEvent{}
	for _, row := range core.Rows(answer) {
		text := strings.TrimSpace(core.Str(row["STATUS_NAME"]) + " " + core.Str(row["SUBSTATUS_NAME"]))
		events = append(events, bg.TrackingEvent{
			Courier:     Name,
			Status:      core.StatusFromText(text),
			Description: text,
			OccurredAt:  core.ParseTime(core.Str(row["DATE"]), core.Sofia),
			Location:    core.Or(core.Str(row["OFFICE"]), core.Str(row["LOCATION"])),
			Code:        core.Str(row["STATUS_ID"]),
			Raw:         core.Raw(row),
		})
	}

	return core.OldestFirst(events), nil
}

// Cancel cancels a bill of lading. It is sent once.
func (c *Courier) Cancel(ctx context.Context, trackingNumber string) error {
	ctx = bg.WithoutRetries(ctx)
	answer, err := c.Post(ctx, "cancel-bol", map[string]any{"bol_id": trackingNumber})
	if err != nil {
		return err
	}
	if core.Str(core.Obj(answer)["SUCCESS"]) != "1" {
		return c.http.Error(ctx, bg.ErrValidation, "Express One did not cancel the bill of lading.", 0)
	}

	return nil
}

// RequestPickup calls request-courier. It has no date: Express One plans the visit for the next
// working window. The time window is sent as "readiness", for example "13:00-17:00". It is sent
// once.
func (c *Courier) RequestPickup(ctx context.Context, r bg.PickupRequest) (bg.Pickup, error) {
	if err := r.Validate(); err != nil {
		return bg.Pickup{}, err
	}
	var count any
	switch {
	case r.Parcels > 0:
		count = r.Parcels
	case len(r.TrackingNumbers) > 0:
		count = len(r.TrackingNumbers)
	}
	payload := core.Filled(core.M{
		"count":          count,
		"weight":         core.PositiveFloat(r.WeightKg),
		"readiness":      r.From() + "-" + r.Until(),
		"take_office_id": c.cfg.SenderObjectID,
	})
	ctx = bg.WithoutRetries(ctx)
	answer, err := c.Post(ctx, "request-courier", core.Merge(payload, r.Options))
	if err != nil {
		return bg.Pickup{}, err
	}
	data := core.Obj(answer)
	id := core.Str(data["REQUEST"])
	if id == "" {
		return bg.Pickup{}, c.http.Error(ctx, bg.ErrValidation, "Express One did not return a courier request id.", 0)
	}

	return bg.Pickup{Courier: Name, ID: id, TrackingNumbers: r.TrackingNumbers, Raw: core.Raw(data)}, nil
}

// Sync reloads cities, offices and lockers into the cache.
func (c *Courier) Sync(ctx context.Context) ([]bg.ListCount, error) {
	return core.Sync(ctx, append([]core.List{{Name: "cities", Load: core.Count(c.allCities)}}, core.SyncLists(c)...))
}

// Post calls any Express One method with the access token and returns the "data" of the
// answer. Wrap ctx with bg.WithoutRetries for methods that change data.
func (c *Courier) Post(ctx context.Context, method string, payload map[string]any) (any, error) {
	var body any = payload
	if payload == nil {
		body = []any{}
	}
	resp, err := c.token.Do(ctx, core.Request{Method: "POST", Path: strings.TrimLeft(method, "/"), JSON: body})
	if err != nil {
		return nil, err
	}

	return c.handle(ctx, resp, false)
}

func (c *Courier) fetchToken(ctx context.Context) (string, time.Duration, error) {
	user, err := core.Require(Name, "username", "EXPRESSONE_USERNAME", c.cfg.Username)
	if err != nil {
		return "", 0, err
	}
	pass, err := core.Require(Name, "password", "EXPRESSONE_PASSWORD", c.cfg.Password)
	if err != nil {
		return "", 0, err
	}
	resp, err := c.http.Do(ctx, core.Request{Method: "POST", Path: "authorize", JSON: core.M{"username": user, "password": pass}})
	if err != nil {
		return "", 0, err
	}
	authorized, err := c.handle(ctx, resp, true)
	if err != nil {
		return "", 0, err
	}
	code := core.Str(core.Obj(authorized)["authorization_code"])
	if code == "" {
		return "", 0, c.http.Error(ctx, bg.ErrAuthentication, "Express One did not return an authorization code.", 0)
	}
	resp, err = c.http.Do(ctx, core.Request{Method: "POST", Path: "accesstoken", JSON: core.M{"authorization_code": code}})
	if err != nil {
		return "", 0, err
	}
	answer, err := c.handle(ctx, resp, true)
	if err != nil {
		return "", 0, err
	}
	data := core.Obj(answer)
	token := core.Str(data["access_token"])
	if token == "" {
		return "", 0, c.http.Error(ctx, bg.ErrAuthentication, "Express One did not return an access token.", 0)
	}
	ttl := time.Hour - time.Minute
	if expires := core.Int(data["expires_at"], 0); expires > 0 {
		ttl = time.Until(time.Unix(int64(expires), 0)) - time.Minute
	}

	return token, ttl, nil
}

var authWords = regexp.MustCompile(`(?i)token|password|username|парола|потребител`)

// handle unwraps {status, message, data}. An answer with a message and no data is an error.
func (c *Courier) handle(ctx context.Context, resp *core.Response, login bool) (any, error) {
	if err := c.http.Transport(ctx, resp, true); err != nil {
		return nil, err
	}
	decoded, err := c.http.Decode(ctx, resp)
	if err != nil {
		return nil, err
	}
	answer := core.Obj(decoded)
	message := core.Str(answer["message"])
	data := answer["data"]
	_, coded := answer["error_code"]
	if message != "" && (data == nil || coded) {
		code := core.Str(answer["error_code"])
		if login || authWords.MatchString(message) {
			return nil, c.http.Coded(ctx, bg.ErrAuthentication, message, resp.Status, code)
		}

		return nil, c.http.Coded(ctx, bg.ErrValidation, message, resp.Status, code, bg.FieldError{Message: message})
	}

	return data, nil
}

func (c *Courier) allCities(ctx context.Context) ([]bg.City, error) {
	return core.Remember(ctx, c.http, "cities", func(ctx context.Context) ([]bg.City, error) {
		data, err := c.Post(ctx, "list-city", map[string]any{"country_id": c.cfg.CountryID})
		if err != nil {
			return nil, err
		}
		cities := []bg.City{}
		for _, row := range core.Rows(data) {
			cities = append(cities, bg.City{
				Courier:      Name,
				ID:           core.Str(row["ID"]),
				Name:         core.Str(row["NAME"]),
				PostCode:     core.Str(row["POSTCODE"]),
				Region:       core.Str(row["DISTRICT"]),
				Municipality: core.Str(row["MUNICIPALITY"]),
				CountryCode:  "BG",
				Raw:          core.Raw(row),
			})
		}

		return cities, nil
	})
}

func (c *Courier) officesOfType(ctx context.Context, kind bg.OfficeType, cityID string) ([]bg.Office, error) {
	all, err := core.Remember(ctx, c.http, "offices", func(ctx context.Context) ([]bg.Office, error) {
		data, err := c.Post(ctx, "list-office", map[string]any{"country_id": c.cfg.CountryID})
		if err != nil {
			return nil, err
		}
		offices := []bg.Office{}
		for _, row := range core.Rows(data) {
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
	// D1 to D5 are Monday to Friday; the documentation lists D6 as Sunday and D7 as Saturday.
	hours := map[string]string{}
	for day, key := range map[string]string{"mon": "D1", "tue": "D2", "wed": "D3", "thu": "D4", "fri": "D5", "sat": "D7", "sun": "D6"} {
		if value := core.Str(row[key]); value != "" {
			hours[day] = value
		}
	}
	kind := bg.OfficeTypeOffice
	if core.Str(row["LOCATION_TYPE"]) == lockerType {
		kind = bg.OfficeTypeLocker
	}

	return bg.Office{
		Courier:      Name,
		ID:           core.Str(row["ID"]),
		Type:         kind,
		Name:         core.Str(row["NAME"]),
		CityID:       core.Str(row["CITY_ID"]),
		CityName:     core.Str(row["CITY_NAME"]),
		Address:      core.Str(row["ADDRESS"]),
		Latitude:     core.FloatPtr(row["LATITUDE"]),
		Longitude:    core.FloatPtr(row["LONGITUDE"]),
		WorkingHours: hours,
		Raw:          core.Raw(row),
	}
}

func (c *Courier) billOfLading(r bg.ShipmentRequest) core.M {
	receiver := r.Receiver
	var contactPerson any
	if receiver.CompanyName != "" {
		contactPerson = receiver.Name
	}
	payer := 0
	if r.Payer != bg.PayerSender {
		payer = 1
	}
	bol := core.Filled(core.M{
		"RECEIVER_NAME":           core.Or(receiver.CompanyName, receiver.Name),
		"RECEIVER_CONTACT_PERSON": contactPerson,
		"RECEIVER_PHONE":          bg.CleanPhone(receiver.Phone),
		"RECEIVER_EMAIL":          receiver.Email,
		"SEND_OFFICE_ID":          c.cfg.SenderObjectID,
		"CONTENT":                 r.ContentsOrDefault(),
		"WEIGHT":                  r.TotalWeightKg(),
		"PACK_COUNT":              len(r.Parcels),
		"COD":                     money(r.HasCOD(), r.CODCents),
		"INSURANCE":               money(r.HasDeclaredValue(), r.DeclaredValueCents),
		"PAYER":                   payer,
		"RETURN_RECEIPT":          0,
		"RETURN_DOCUMENTS":        0,
		"CLIENT_REFERENCE":        r.Reference,
		"PDF_FORMAT":              1,
	})

	return core.Merge(bol, c.destination(receiver))
}

func (c *Courier) destination(receiver bg.Party) core.M {
	if receiver.ToOffice() {
		return core.M{"TAKE_OFFICE_ID": core.Atoi(receiver.OfficeID)}
	}
	a := receiver.Address
	quarter := a.StreetID == "" && a.QuarterID != ""
	street, streetID, streetType := a.Street, a.StreetID, 1
	if quarter {
		street, streetID, streetType = a.Quarter, a.QuarterID, 2
	}
	info := a.Note
	if a.StreetID == "" && a.QuarterID == "" {
		// Required when the street is not picked from the list: then the whole address goes here.
		info = a.Line()
	}

	return core.Filled(core.M{
		"RECEIVER_COUNTRY_ID":      c.cfg.CountryID,
		"RECEIVER_CITY_ID":         core.OptInt(a.CityID),
		"RECEIVER_CITY":            a.CityName,
		"RECEIVER_PK":              a.PostCode,
		"RECEIVER_STREET":          street,
		"RECEIVER_STREET_ID":       core.OptInt(streetID),
		"RECEIVER_STREET_TYPE":     streetType,
		"RECEIVER_STREET_NO":       a.StreetNo,
		"RECEIVER_BLOCK":           a.Block,
		"RECEIVER_ENTRANCE":        a.Entrance,
		"RECEIVER_FLOOR":           a.Floor,
		"RECEIVER_APARTMENT":       a.Apartment,
		"RECEIVER_ADDITIONAL_INFO": info,
	})
}

func (c *Courier) receiverCityID(ctx context.Context, receiver bg.Party) (int, error) {
	if receiver.Address != nil && receiver.Address.CityID != "" {
		return core.Atoi(receiver.Address.CityID), nil
	}
	offices, err := c.Offices(ctx, "")
	if err != nil {
		return 0, err
	}
	lockers, err := c.Lockers(ctx, "")
	if err != nil {
		return 0, err
	}
	for _, o := range append(offices, lockers...) {
		if o.ID == receiver.OfficeID && o.CityID != "" {
			return core.Atoi(o.CityID), nil
		}
	}

	return 0, c.http.Error(ctx, bg.ErrValidation, "Express One prices by city: give the receiver address a cityId.", 0,
		bg.FieldError{Field: "RECEIVER_CITY_ID", Message: "required"})
}

func money(set bool, cents int64) any {
	if !set {
		return 0
	}

	return bg.CentsToFloat(cents)
}
