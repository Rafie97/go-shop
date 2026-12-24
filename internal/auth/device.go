package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/keys"
)

// DeviceCookieName prefixes the cookies that mark a browser where a staff
// member has already logged in successfully. Each user gets their own cookie
// (DeviceCookieName + "_" + part of the user ID), so on a shared store
// computer every staff member who logged in there stays recognised. A device
// cookie never replaces the password: it only moves that browser's login
// attempts into a separate queue that strangers cannot fill.
const DeviceCookieName = "goshop_staff_device"

// maxDeviceCookies bounds how many device cookies one request is checked for.
const maxDeviceCookies = 10

const (
	deviceCookieVersion = "d1"
	deviceCookieMaxAge  = 400 * 24 * 60 * 60 // 400 days (browser cap)
)

// DeviceToken is the signed content of a staff device cookie. Epoch is the
// user's users.device_epoch when the cookie was issued; bumping the epoch
// (password reset/change, disabling the account) invalidates every cookie.
type DeviceToken struct {
	UserID   uuid.UUID
	DeviceID string
	Epoch    int
}

// DeviceCookies signs and verifies staff device cookies.
type DeviceCookies struct {
	key    []byte
	secure bool
}

// NewDeviceCookies derives a purpose-specific key from baseKey (the persisted
// app signing key). The guest cookie derives its own key from the same base
// with a different label (see keys.DeriveKey), so neither cookie can verify
// as the other and neither signer ever outputs the other's key.
func NewDeviceCookies(baseKey []byte, secure bool) *DeviceCookies {
	return &DeviceCookies{key: keys.DeriveKey(baseKey, keys.PurposeStaffDevice), secure: secure}
}

// CookieName is the per-user device cookie name.
func CookieName(userID uuid.UUID) string {
	return DeviceCookieName + "_" + strings.ReplaceAll(userID.String(), "-", "")[:16]
}

// NewDeviceID returns a random device identifier.
func NewDeviceID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

func (d *DeviceCookies) mac(payload string) string {
	m := hmac.New(sha256.New, d.key)
	m.Write([]byte("staff-device|"))
	m.Write([]byte(payload))
	return hex.EncodeToString(m.Sum(nil))
}

// Encode returns "d1.<user id>.<device id>.<epoch>.<hmac>".
func (d *DeviceCookies) Encode(t DeviceToken) string {
	payload := strings.Join([]string{deviceCookieVersion, t.UserID.String(), t.DeviceID, strconv.Itoa(t.Epoch)}, ".")
	return payload + "." + d.mac(payload)
}

// Decode verifies the signature and returns the token.
func (d *DeviceCookies) Decode(value string) (DeviceToken, bool) {
	parts := strings.Split(value, ".")
	if len(parts) != 5 || parts[0] != deviceCookieVersion {
		return DeviceToken{}, false
	}
	payload := strings.Join(parts[:4], ".")
	if !hmac.Equal([]byte(parts[4]), []byte(d.mac(payload))) {
		return DeviceToken{}, false
	}
	userID, err := uuid.Parse(parts[1])
	if err != nil {
		return DeviceToken{}, false
	}
	if len(parts[2]) != 32 {
		return DeviceToken{}, false
	}
	if _, err := hex.DecodeString(parts[2]); err != nil {
		return DeviceToken{}, false
	}
	epoch, err := strconv.Atoi(parts[3])
	if err != nil || epoch < 0 {
		return DeviceToken{}, false
	}
	return DeviceToken{UserID: userID, DeviceID: parts[2], Epoch: epoch}, true
}

// FromRequest returns every signature-valid device token on the request
// (at most maxDeviceCookies), whatever user they belong to.
func (d *DeviceCookies) FromRequest(r *http.Request) []DeviceToken {
	if d == nil {
		return nil
	}
	var out []DeviceToken
	for _, c := range r.Cookies() {
		if len(out) >= maxDeviceCookies {
			break
		}
		if !strings.HasPrefix(c.Name, DeviceCookieName) {
			continue
		}
		if tok, ok := d.Decode(c.Value); ok && c.Name == CookieName(tok.UserID) {
			out = append(out, tok)
		}
	}
	return out
}

// Cookie builds the device cookie. It is scoped to /admin and SameSite=Strict
// because only the staff login form needs it.
func (d *DeviceCookies) Cookie(t DeviceToken) *http.Cookie {
	return &http.Cookie{
		Name:     CookieName(t.UserID),
		Value:    d.Encode(t),
		Path:     "/admin",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   d.secure,
		MaxAge:   deviceCookieMaxAge,
	}
}

// KnownDevice reports whether the request carries a valid device cookie for
// the account named username: the signature verifies, the user ID belongs to
// that username, the account is enabled and the cookie's epoch is current.
// Requests without a signature-valid cookie never touch the database here.
func (a *Auth) KnownDevice(ctx context.Context, r *http.Request, username string) (DeviceToken, bool) {
	tokens := a.Devices.FromRequest(r)
	if len(tokens) == 0 {
		return DeviceToken{}, false
	}
	var userID uuid.UUID
	var epoch int
	var disabled bool
	err := a.pool.QueryRow(ctx,
		`SELECT id, device_epoch, disabled FROM users WHERE username = $1`, username,
	).Scan(&userID, &epoch, &disabled)
	if err != nil || disabled {
		return DeviceToken{}, false
	}
	for _, tok := range tokens {
		if tok.UserID == userID && tok.Epoch == epoch {
			return tok, true
		}
	}
	return DeviceToken{}, false
}

// DeviceCookieFor issues a device cookie for userID with the device_epoch the
// login read (so a reset racing the login cannot be skipped), keeping
// deviceID when it is non-empty (an already known device).
func (a *Auth) DeviceCookieFor(userID uuid.UUID, epoch int, deviceID string) *http.Cookie {
	if a.Devices == nil {
		return nil
	}
	if deviceID == "" {
		deviceID = NewDeviceID()
	}
	return a.Devices.Cookie(DeviceToken{UserID: userID, DeviceID: deviceID, Epoch: epoch})
}
