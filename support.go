package bgcouriers

import (
	"context"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MemoryCache is an in-memory Cache with expiry. It is safe for concurrent use.
type MemoryCache struct {
	mu    sync.Mutex
	items map[string]memoryItem
	now   func() time.Time
}

type memoryItem struct {
	value   []byte
	expires time.Time
}

// NewMemoryCache returns an empty in-memory cache.
func NewMemoryCache() *MemoryCache {
	return &MemoryCache{items: map[string]memoryItem{}, now: time.Now}
}

// Get returns the value and true when it is there and not expired.
func (c *MemoryCache) Get(_ context.Context, key string) ([]byte, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	item, ok := c.items[key]
	if !ok {
		return nil, false, nil
	}
	if !item.expires.IsZero() && !c.now().Before(item.expires) {
		delete(c.items, key)

		return nil, false, nil
	}

	return append([]byte(nil), item.value...), true, nil
}

// Put stores the value for ttl. A ttl of 0 or less removes the key, like the Laravel cache.
func (c *MemoryCache) Put(_ context.Context, key string, value []byte, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ttl <= 0 {
		delete(c.items, key)

		return nil
	}
	c.items[key] = memoryItem{value: append([]byte(nil), value...), expires: c.now().Add(ttl)}

	return nil
}

// Forget removes the value.
func (c *MemoryCache) Forget(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.items, key)

	return nil
}

// Len returns the number of stored values, expired ones included.
func (c *MemoryCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.items)
}

// CentsFromDecimal converts a decimal amount such as "12.345" to cents, rounding half away
// from zero, without float drift. It returns false for text that is not a number.
func CentsFromDecimal(amount string) (int64, bool) {
	amount = strings.TrimSpace(amount)
	if amount == "" {
		return 0, false
	}
	r, ok := new(big.Rat).SetString(amount)
	if !ok {
		return 0, false
	}
	r.Mul(r, big.NewRat(100, 1))
	num, den := new(big.Int).Set(r.Num()), r.Denom()
	negative := num.Sign() < 0
	num.Abs(num)
	quo, rem := new(big.Int).QuoRem(num, den, new(big.Int))
	if new(big.Int).Mul(rem, big.NewInt(2)).Cmp(den) >= 0 {
		quo.Add(quo, big.NewInt(1))
	}
	if negative {
		quo.Neg(quo)
	}
	if !quo.IsInt64() {
		return 0, false
	}

	return quo.Int64(), true
}

// CentsFromFloat converts an amount to cents like CentsFromDecimal, using the shortest decimal
// form of the float (so 0.1+0.2 is 30 cents).
func CentsFromFloat(amount float64) int64 {
	cents, _ := CentsFromDecimal(strconv.FormatFloat(amount, 'f', -1, 64))

	return cents
}

// FormatCents formats cents with two decimals, like "25.50", for APIs that want text.
func FormatCents(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}

	return sign + strconv.FormatInt(cents/100, 10) + "." + leftPad(strconv.FormatInt(cents%100, 10))
}

func leftPad(s string) string {
	if len(s) < 2 {
		return "0" + s
	}

	return s
}

// CentsToFloat converts cents to an amount with two decimals, for JSON bodies.
func CentsToFloat(cents int64) float64 {
	f, _ := strconv.ParseFloat(FormatCents(cents), 64)

	return f
}

var notPhone = regexp.MustCompile(`[^\d+]`)

// CleanPhone keeps digits and a leading plus.
func CleanPhone(phone string) string { return notPhone.ReplaceAllString(phone, "") }

// InternationalPhone turns local Bulgarian numbers ("0888...") into "+359888...". Other numbers
// only lose spaces and punctuation.
func InternationalPhone(phone string) string {
	clean := CleanPhone(phone)
	switch {
	case strings.HasPrefix(clean, "+"):
		return clean
	case strings.HasPrefix(clean, "00"):
		return "+" + clean[2:]
	case strings.HasPrefix(clean, "0"):
		return "+359" + clean[1:]
	case strings.HasPrefix(clean, "359"):
		return "+" + clean
	}

	return clean
}

var (
	emailPattern = regexp.MustCompile(`[\p{L}\p{N}_.+-]+@[\p{L}\p{N}_-]+(\.[\p{L}\p{N}_-]+)+`)
	phonePattern = regexp.MustCompile(`\+?\d[\d \-]{5,}\d`)
	nonDigit     = regexp.MustCompile(`\D`)
)

// RedactText hides email addresses ("[email]") and phone numbers (7 or more digits, shown as
// "***456" so support can still match a number) in text.
func RedactText(text string) string {
	text = emailPattern.ReplaceAllString(text, "[email]")

	return phonePattern.ReplaceAllStringFunc(text, func(match string) string {
		if digits := nonDigit.ReplaceAllString(match, ""); len(digits) >= 7 {
			return RedactPhone(digits)
		}

		return match
	})
}

// RedactPhone keeps the last 3 digits of a phone number.
func RedactPhone(phone string) string {
	digits := nonDigit.ReplaceAllString(phone, "")
	if digits == "" {
		return ""
	}

	return "***" + digits[max(0, len(digits)-3):]
}

var (
	secretKeys = keySet("password", "userName", "username", "client_secret", "client_id", "access_token",
		"token", "authorization", "x-auth-password", "x-auth-username", "x-auth-token", "clientKey", "api_key",
		"x-access-token", "authorization_code")
	personalKeys = keySet("phone", "phones", "phone1", "phone2", "phone3", "phoneNumber", "contactNumber", "number",
		"email", "emails", "contactEmail", "name", "clientName", "contactName", "personalIDNumber", "molEGN",
		"receiverIBAN", "iban", "address", "fullAddress", "street", "num", "streetNo", "streetName",
		"addressLine1", "addressLine2", "addressNote", "other", "notifySMSOnAccepted", "notifyOnAccepted")
)

func keySet(keys ...string) map[string]bool {
	set := map[string]bool{}
	for _, key := range keys {
		set[strings.ToLower(key)] = true
	}

	return set
}

// RedactMap returns a copy of decoded JSON with secrets ("[secret]") and personal data
// ("[redacted]") hidden at any depth, and phones and emails masked inside other texts. Use it
// before you log a Raw courier answer.
func RedactMap(data map[string]any) map[string]any {
	out := make(map[string]any, len(data))
	for key, value := range data {
		lower := strings.ToLower(key)
		switch {
		case secretKeys[lower]:
			out[key] = "[secret]"
		case personalKeys[lower] && value != nil && !isBool(value):
			out[key] = "[redacted]"
		default:
			out[key] = redactValue(value)
		}
	}

	return out
}

func isBool(v any) bool {
	_, ok := v.(bool)

	return ok
}

func redactValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		return RedactMap(v)
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = redactValue(item)
		}

		return out
	case string:
		return RedactText(v)
	}

	return value
}
