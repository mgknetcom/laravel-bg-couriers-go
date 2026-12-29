// Package boxnow is the BOX NOW courier, Partner API v1 (API integration manual v1.69). It
// delivers to lockers only.
//
// It logs in with OAuth2 client credentials and keeps the access token in the cache until it
// expires. Prices are contractual and there is no city list, so Quote, Cities and Offices are not
// supported.
package boxnow

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/core"
)

// Name is the courier name.
const Name = "boxnow"

const (
	// SandboxURL is the BOX NOW stage API.
	SandboxURL = "https://api-stage.boxnow.bg"
	// LiveURL is the production API.
	LiveURL = "https://api-production.boxnow.bg"
)

// Config holds the BOX NOW settings. The zero value talks to the stage API.
type Config struct {
	ClientID     string
	ClientSecret string
	// Live switches from the stage to the production API (BOXNOW_SANDBOX=false).
	Live bool
	// SandboxURL and LiveURL replace the default hosts.
	SandboxURL string
	LiveURL    string
	// OriginLocationID is where your parcels start: your warehouse id or a locker. A sender
	// with an office id overrides it.
	OriginLocationID string
	// PartnerID is sent as X-PartnerID when set.
	PartnerID string
	// DisallowReturn turns off allowReturn, which is on by default.
	DisallowReturn bool
}

// String hides the client secret.
func (c Config) String() string {
	return fmt.Sprintf("boxnow.Config{ClientID:%q ClientSecret:%s Live:%t}", c.ClientID, core.Secret(c.ClientSecret), c.Live)
}

// GoString hides the client secret.
func (c Config) GoString() string { return c.String() }

// LogValue hides the client secret in slog records.
func (c Config) LogValue() slog.Value { return slog.StringValue(c.String()) }

// FromEnv reads BOXNOW_CLIENT_ID, BOXNOW_CLIENT_SECRET, BOXNOW_SANDBOX, BOXNOW_SANDBOX_URL,
// BOXNOW_LIVE_URL, BOXNOW_ORIGIN_LOCATION_ID and BOXNOW_PARTNER_ID.
func FromEnv(getenv func(string) string) Config {
	return Config{
		ClientID:         getenv("BOXNOW_CLIENT_ID"),
		ClientSecret:     getenv("BOXNOW_CLIENT_SECRET"),
		Live:             core.False(getenv("BOXNOW_SANDBOX")),
		SandboxURL:       getenv("BOXNOW_SANDBOX_URL"),
		LiveURL:          getenv("BOXNOW_LIVE_URL"),
		OriginLocationID: getenv("BOXNOW_ORIGIN_LOCATION_ID"),
		PartnerID:        getenv("BOXNOW_PARTNER_ID"),
	}
}

// Courier is the BOX NOW courier. It is safe for concurrent use.
type Courier struct {
	core.Base
	cfg   Config
	http  *core.Client
	token *core.Token
}

var _ bg.Courier = (*Courier)(nil)
var _ bg.Syncer = (*Courier)(nil)

// New returns the BOX NOW courier. Missing credentials are reported by the first call.
func New(cfg Config, options ...bg.Option) *Courier {
	c := &Courier{
		Base: core.Base{Courier: Name, Caps: []bg.Capability{bg.CapLockers, bg.CapCreateShipment, bg.CapLabel, bg.CapTracking, bg.CapCancel}},
		cfg:  cfg,
	}
	c.http = &core.Client{
		Name:     Name,
		Settings: bg.NewSettings(options...),
		BaseURL: func() (string, error) {
			if cfg.Live {
				return strings.TrimRight(core.Or(cfg.LiveURL, LiveURL), "/"), nil
			}

			return strings.TrimRight(core.Or(cfg.SandboxURL, SandboxURL), "/"), nil
		},
		Secrets: func() []string { return []string{cfg.ClientSecret} },
	}
	c.token = &core.Token{
		Client: c.http,
		Owner:  func() (string, error) { return core.Require(Name, "client_id", "BOXNOW_CLIENT_ID", cfg.ClientID) },
		Fetch:  c.fetchToken,
		Apply: func(r *core.Request, token string) {
			r.Header.Set("Authorization", "Bearer "+token)
			if cfg.PartnerID != "" {
				r.Header.Set("X-PartnerID", cfg.PartnerID)
			}
		},
	}

	return c
}

// Limits are lockers only, 20 kg and the largest box (36 x 45 x 60 cm), from the partner API
// manual.
func (c *Courier) Limits() bg.Limits {
	return bg.Limits{Destinations: []bg.Destination{bg.ToLocker}, MaxWeightKg: 20, MaxSizeCm: []int{36, 45, 60}, FlatPrice: true}
}

// Lockers lists the BOX NOW lockers. BOX NOW has no city ids: cityID is matched against the
// post code (exact) or the second address line (contains), for example "1000" or "София".
func (c *Courier) Lockers(ctx context.Context, cityID string) ([]bg.Office, error) {
	all, err := core.Remember(ctx, c.http, "destinations", func(ctx context.Context) ([]bg.Office, error) {
		data, err := c.Get(ctx, "api/v1/destinations", url.Values{"locationType": {"apm"}})
		if err != nil {
			return nil, err
		}
		lockers := []bg.Office{}
		for _, row := range core.Rows(data["data"]) {
			lockers = append(lockers, locker(row))
		}

		return lockers, nil
	})
	if err != nil || cityID == "" {
		return all, err
	}
	out := []bg.Office{}
	for _, l := range all {
		if l.PostCode == cityID || core.Matches(l.CityName, cityID) {
			out = append(out, l)
		}
	}

	return out, nil
}

// Quote is not supported: BOX NOW has no price API.
func (c *Courier) Quote(context.Context, bg.ShipmentRequest) (bg.Quote, error) {
	return bg.Quote{}, bg.Unsupported(Name, bg.CapQuote, "BOX NOW has no price API; prices come from your contract, so set a flat price in the app.")
}

// CreateShipment creates a delivery request to a locker. It is sent once.
func (c *Courier) CreateShipment(ctx context.Context, r bg.ShipmentRequest) (bg.Shipment, error) {
	if err := r.Validate(); err != nil {
		return bg.Shipment{}, err
	}
	if !r.Receiver.ToOffice() {
		return bg.Shipment{}, c.http.Error(ctx, bg.ErrValidation, "BOX NOW delivers to lockers only. Give the receiver a locker id.", 0,
			bg.FieldError{Field: "destination.locationId", Message: "required"})
	}
	origin := core.Or(r.Sender.OfficeID, c.cfg.OriginLocationID)
	if origin == "" {
		return bg.Shipment{}, core.Missing(Name, "origin_location_id", "BOXNOW_ORIGIN_LOCATION_ID")
	}
	orderNumber := core.Or(r.Reference, "bgc-"+randomID())
	value := r.DeclaredValueCents
	if value == 0 {
		value = r.CODCents
	}
	cod := int64(0)
	mode := "prepaid"
	if r.HasCOD() {
		cod, mode = r.CODCents, "cod"
	}
	count := int64(len(r.Parcels))
	contents := []rune(r.ContentsOrDefault())
	items := make([]core.M, 0, len(r.Parcels))
	for i, p := range r.Parcels {
		items = append(items, core.M{
			"id":     core.Or(p.Reference, fmt.Sprintf("%s-%d", orderNumber, i+1)),
			"name":   string(contents[:min(len(contents), 100)]),
			"value":  bg.FormatCents(value / count),
			"weight": p.WeightKg,
		})
	}
	payload := core.M{
		"orderNumber":         orderNumber,
		"invoiceValue":        bg.FormatCents(value),
		"paymentMode":         mode,
		"amountToBeCollected": bg.FormatCents(cod),
		"allowReturn":         !c.cfg.DisallowReturn,
		"origin":              core.Merge(contact(r.Sender), core.M{"locationId": origin}),
		"destination":         core.Merge(contact(r.Receiver), core.M{"locationId": r.Receiver.OfficeID}),
		"items":               items,
	}
	ctx = bg.WithoutRetries(ctx)
	data, err := c.Post(ctx, "api/v1/delivery-requests", core.Merge(payload, r.Options))
	if err != nil {
		return bg.Shipment{}, err
	}
	parcels := core.Pluck(data["parcels"], "id")
	if len(parcels) == 0 {
		return bg.Shipment{}, c.http.Error(ctx, bg.ErrValidation, "BOX NOW did not return a parcel id.", 0)
	}

	return bg.Shipment{Courier: Name, TrackingNumber: parcels[0], ParcelIDs: parcels, Raw: core.Raw(data)}, nil
}

// Label downloads the PDF. BOX NOW prints one label size, so size is not used.
func (c *Courier) Label(ctx context.Context, trackingNumber string, _ bg.PaperSize) (bg.Label, error) {
	resp, err := c.token.Do(ctx, core.Request{Method: "GET", Path: "api/v1/parcels/" + url.PathEscape(trackingNumber) + "/label.pdf", Accept: "application/pdf"})
	if err != nil {
		return bg.Label{}, err
	}
	if !resp.OK() {
		_, err := c.handle(ctx, resp)

		return bg.Label{}, err
	}

	return bg.Label{Courier: Name, TrackingNumber: trackingNumber, Contents: resp.Body, MimeType: "application/pdf"}, nil
}

// Labels downloads one PDF per parcel.
func (c *Courier) Labels(ctx context.Context, trackingNumbers []string, size bg.PaperSize) ([]bg.Label, error) {
	return core.Labels(trackingNumbers, func(n string) (bg.Label, error) { return c.Label(ctx, n, size) })
}

// Track returns the events of a parcel, oldest first.
func (c *Courier) Track(ctx context.Context, trackingNumber string) ([]bg.TrackingEvent, error) {
	data, err := c.Get(ctx, "api/v1/parcels", url.Values{"parcelId": {trackingNumber}})
	if err != nil {
		return nil, err
	}
	rows := core.Rows(data["data"])
	if len(rows) == 0 {
		return nil, c.http.Error(ctx, bg.ErrValidation, "Unknown parcel.", 404)
	}
	events := []bg.TrackingEvent{}
	for _, e := range core.Rows(rows[0]["events"]) {
		kind := core.Str(e["type"])
		events = append(events, bg.TrackingEvent{
			Courier:     Name,
			Status:      MapStatus(kind),
			Description: kind,
			OccurredAt:  core.ParseTime(core.Str(e["createTime"]), core.Sofia),
			Location:    core.Str(e["locationDisplayName"]),
			Code:        kind,
			Raw:         core.Raw(e),
		})
	}

	return core.OldestFirst(events), nil
}

// Cancel cancels a parcel. It is sent once.
func (c *Courier) Cancel(ctx context.Context, trackingNumber string) error {
	_, err := c.Post(bg.WithoutRetries(ctx), "api/v1/parcels/"+url.PathEscape(trackingNumber)+":cancel", nil)

	return err
}

// Sync reloads the locker list into the cache.
func (c *Courier) Sync(ctx context.Context) ([]bg.ListCount, error) {
	return core.Sync(ctx, core.SyncLists(c))
}

// Get sends any GET request with the access token.
func (c *Courier) Get(ctx context.Context, path string, query url.Values) (map[string]any, error) {
	resp, err := c.token.Do(ctx, core.Request{Method: "GET", Path: strings.TrimLeft(path, "/"), Query: query})
	if err != nil {
		return nil, err
	}

	return c.handle(ctx, resp)
}

// Post sends any JSON POST request with the access token. Wrap ctx with bg.WithoutRetries for
// requests that change data.
func (c *Courier) Post(ctx context.Context, path string, payload map[string]any) (map[string]any, error) {
	var body any = payload
	if payload == nil {
		body = []any{}
	}
	resp, err := c.token.Do(ctx, core.Request{Method: "POST", Path: strings.TrimLeft(path, "/"), JSON: body})
	if err != nil {
		return nil, err
	}

	return c.handle(ctx, resp)
}

func (c *Courier) fetchToken(ctx context.Context) (string, time.Duration, error) {
	id, err := core.Require(Name, "client_id", "BOXNOW_CLIENT_ID", c.cfg.ClientID)
	if err != nil {
		return "", 0, err
	}
	secret, err := core.Require(Name, "client_secret", "BOXNOW_CLIENT_SECRET", c.cfg.ClientSecret)
	if err != nil {
		return "", 0, err
	}
	resp, err := c.http.Do(ctx, core.Request{Method: "POST", Path: "api/v1/auth-sessions", JSON: core.M{
		"grant_type": "client_credentials", "client_id": id, "client_secret": secret,
	}})
	if err != nil {
		return "", 0, err
	}
	if resp.Status == 400 || resp.Status == 401 || resp.Status == 403 {
		data, _ := c.http.Decode(ctx, resp)

		return "", 0, c.http.Coded(ctx, bg.ErrAuthentication, "BOX NOW rejected the client id or secret.", resp.Status, core.Str(core.Obj(data)["code"]))
	}
	data, err := c.handle(ctx, resp)
	if err != nil {
		return "", 0, err
	}
	token := core.Str(data["access_token"])
	if token == "" {
		return "", 0, c.http.Error(ctx, bg.ErrAuthentication, "BOX NOW did not return an access token.", 0)
	}
	ttl := core.Int(data["expires_in"], 3600)

	return token, time.Duration(ttl-60) * time.Second, nil
}

func (c *Courier) handle(ctx context.Context, resp *core.Response) (core.M, error) {
	if resp.OK() {
		data, err := c.http.Decode(ctx, resp)

		return core.Obj(data), err
	}
	if err := c.http.Transport(ctx, resp, false); err != nil {
		return nil, err
	}
	data, _ := c.http.Decode(ctx, resp)
	json := core.Obj(data)
	code := core.Str(json["code"])
	message := core.Or(core.Str(json["message"]), fmt.Sprintf("BOX NOW rejected the request (HTTP %d).", resp.Status))
	if (resp.Status == 401 || resp.Status == 403) && code != "P414" {
		return nil, c.http.Coded(ctx, bg.ErrAuthentication, message, resp.Status, code)
	}

	return nil, c.http.Coded(ctx, bg.ErrValidation, message, resp.Status, code, bg.FieldError{Field: core.Or(code, "error"), Message: message})
}

func contact(p bg.Party) core.M {
	return core.Filled(core.M{
		"contactName":   p.Name,
		"contactNumber": bg.InternationalPhone(p.Phone),
		"contactEmail":  p.Email,
	})
}

func locker(row core.M) bg.Office {
	return bg.Office{
		Courier:   Name,
		ID:        core.Str(row["id"]),
		Type:      bg.OfficeTypeLocker,
		Name:      core.Or(core.Str(row["name"]), core.Str(row["title"])),
		CityName:  core.Str(row["addressLine2"]),
		PostCode:  core.Str(row["postalCode"]),
		Address:   core.Str(row["addressLine1"]),
		Latitude:  core.FloatPtr(row["lat"]),
		Longitude: core.FloatPtr(row["lng"]),
		Raw:       core.Raw(row),
	}
}

// MapStatus maps a BOX NOW event type to the shared status.
func MapStatus(kind string) bg.TrackingStatus {
	switch kind {
	case "new":
		return bg.StatusCreated
	case "in-depot", "in-transit", "wait-for-load", "accepted-to-locker", "accepted-for-return":
		return bg.StatusInTransit
	case "final-destination":
		return bg.StatusAtOffice
	case "delivered":
		return bg.StatusDelivered
	case "returned", "expired-return":
		return bg.StatusReturned
	case "canceled", "cancelled", "cancelled-return":
		return bg.StatusCancelled
	}

	return bg.StatusUnknown
}

func randomID() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)

	return hex.EncodeToString(b)
}
