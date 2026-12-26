// Package auth provides credential parsing and validation utilities for
// the manager's HTTP authentication middleware. The magic admin link
// feature produces short-lived HMAC-signed tokens that allow opening a
// proxied GOWA instance's admin UI without a browser Basic Auth prompt.
//
// Tokens are intentionally short-lived (60 seconds). The signing secret
// comes from ADMIN_LINK_SECRET or, when unset, a random secret persisted
// in the database (see users.Service.MagicLinkSecret). Key rotation is
// performed by changing ADMIN_LINK_SECRET and restarting the manager;
// tokens signed with the previous secret fail validation.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	tokenTTLSeconds               = 60
	cookieTTLSeconds              = 60 * 60
	cookieRefreshThresholdSeconds = cookieTTLSeconds / 2
	cookiePrefix                  = "gowa_admin_auth_"
	wsCookiePrefix                = "gowa_ws_auth_"
	// wsTokenPrefix keeps a WebSocket token from being accepted as an admin
	// token: instance keys have no colon.
	wsTokenPrefix = "ws:"
)

// magicPayload is the JSON payload encoded inside a magic admin token.
// Field names match the Bun reference so the wire format is identical.
type magicPayload struct {
	InstanceKey string `json:"instanceKey"`
	Exp         int64  `json:"exp"`
	Nonce       string `json:"nonce"`
}

// MagicAuthService holds the signing secret and provides token/cookie
// utilities for the magic admin link feature. The secret is fixed at
// construction time, so key rotation requires a new service instance.
type MagicAuthService struct {
	secret string
}

// NewMagicAuthServiceWithSecret creates a MagicAuthService with an
// explicit signing secret.
func NewMagicAuthServiceWithSecret(secret string) *MagicAuthService {
	return &MagicAuthService{secret: secret}
}

// CookieName returns the cookie name used to persist a magic admin
// token for the given instance key.
func (s *MagicAuthService) CookieName(instanceKey string) string {
	return cookiePrefix + instanceKey
}

// sign computes the base64url-encoded HMAC-SHA256 signature of the
// given payload string using the service's secret.
func (s *MagicAuthService) sign(payload string) string {
	mac := hmac.New(sha256.New, []byte(s.secret))
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// safeEqual compares two strings in constant time. It returns false
// immediately when the lengths differ (matching the Bun behaviour of
// guarding timingSafeEqual behind a length check).
func safeEqual(a, b string) bool {
	if len(a) != len(b) {
		// Compare b against itself to keep the timing roughly
		// independent of the relationship between a and b.
		subtle.ConstantTimeCompare([]byte(b), []byte(b))
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// CreateToken builds a signed magic admin token for the given instance
// key. The token expires tokenTTLSeconds after now. The returned
// expiresAt is the absolute expiry instant.
func (s *MagicAuthService) CreateToken(instanceKey string, now time.Time) (token string, expiresAt time.Time) {
	return s.createTokenWithTTL(instanceKey, now, tokenTTLSeconds*time.Second)
}

// CreateCookieToken builds a signed magic admin session token intended to
// be stored in the browser cookie after autologin. It expires
// cookieTTLSeconds after now.
func (s *MagicAuthService) CreateCookieToken(instanceKey string, now time.Time) (token string, expiresAt time.Time) {
	return s.createTokenWithTTL(instanceKey, now, cookieTTLSeconds*time.Second)
}

func (s *MagicAuthService) createTokenWithTTL(instanceKey string, now time.Time, ttl time.Duration) (token string, expiresAt time.Time) {
	expiresAt = now.Add(ttl)
	payload := magicPayload{
		InstanceKey: instanceKey,
		Exp:         expiresAt.UnixMilli(),
		Nonce:       randomNonce(),
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", time.Time{}
	}
	encodedPayload := base64.RawURLEncoding.EncodeToString(encoded)
	return encodedPayload + "." + s.sign(string(encodedPayload)), expiresAt
}

// ValidateToken verifies a magic admin token against the given instance
// key at the supplied time. It returns true only when the signature is
// valid (constant-time comparison), the payload decodes, the instance
// key matches, and the token has not expired (exp > now, strict).
func (s *MagicAuthService) ValidateToken(token, instanceKey string, now time.Time) bool {
	_, ok := s.parseValidToken(token, instanceKey, now)
	return ok
}

func (s *MagicAuthService) parseValidToken(token, instanceKey string, now time.Time) (magicPayload, bool) {
	if token == "" {
		return magicPayload{}, false
	}
	// Match Bun's token.split('.') destructuring: take the first two
	// parts and ignore any trailing parts.
	parts := strings.Split(token, ".")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return magicPayload{}, false
	}
	encodedPayload, signature := parts[0], parts[1]
	if !safeEqual(signature, s.sign(encodedPayload)) {
		return magicPayload{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(encodedPayload)
	if err != nil {
		return magicPayload{}, false
	}
	var payload magicPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return magicPayload{}, false
	}
	if payload.InstanceKey != instanceKey || payload.Exp <= now.UnixMilli() {
		return magicPayload{}, false
	}
	return payload, true
}

// CreateCookie builds a Set-Cookie header value that persists the given
// token for the instance. When maxAgeSeconds is <= 0 the default
// cookieTTLSeconds is used. The Secure attribute is added only when the
// request URL scheme is https.
func (s *MagicAuthService) CreateCookie(instanceKey, token, requestURL string, maxAgeSeconds int) string {
	if maxAgeSeconds <= 0 {
		maxAgeSeconds = cookieTTLSeconds
	}
	return buildCookie(s.CookieName(instanceKey), instanceKey, token, requestURL, maxAgeSeconds)
}

func buildCookie(name, instanceKey, token, requestURL string, maxAgeSeconds int) string {
	secure := ""
	if isHTTPS(requestURL) {
		secure = "; Secure"
	}
	return name + "=" + url.QueryEscape(token) +
		"; Max-Age=" + strconv.Itoa(maxAgeSeconds) +
		"; Path=/app/" + instanceKey +
		"; HttpOnly; SameSite=Lax" + secure
}

// ClearCookie builds a Set-Cookie header value that deletes the magic
// admin cookie for the given instance. The Secure attribute is added
// only when the request URL scheme is https.
func (s *MagicAuthService) ClearCookie(instanceKey, requestURL string) string {
	secure := ""
	if isHTTPS(requestURL) {
		secure = "; Secure"
	}
	return s.CookieName(instanceKey) + "=; Max-Age=0" +
		"; Path=/app/" + instanceKey +
		"; HttpOnly; SameSite=Lax" + secure
}

// HasValidCookie parses the cookie header and validates the magic admin
// cookie for the given instance key at the supplied time.
func (s *MagicAuthService) HasValidCookie(cookieHeader, instanceKey string, now time.Time) bool {
	cookies := parseCookies(cookieHeader)
	return s.ValidateToken(cookies[s.CookieName(instanceKey)], instanceKey, now)
}

// ShouldRefreshCookie reports whether the request carries a valid magic
// admin cookie whose remaining lifetime is at or below half of
// cookieTTLSeconds, indicating the proxy should issue a fresh sliding
// session cookie on the response.
func (s *MagicAuthService) ShouldRefreshCookie(cookieHeader, instanceKey string, now time.Time) bool {
	cookies := parseCookies(cookieHeader)
	payload, ok := s.parseValidToken(cookies[s.CookieName(instanceKey)], instanceKey, now)
	return ok && expiresSoon(payload, now)
}

func expiresSoon(payload magicPayload, now time.Time) bool {
	return payload.Exp-now.UnixMilli() <= int64(cookieRefreshThresholdSeconds)*1000
}

// RenewWebSocketCookie returns a Set-Cookie header value that lets the browser
// open the instance's WebSocket, or "" when the request already carries one
// that is valid for a while. Issue it only to a caller that has shown the
// instance's credentials: a browser cannot send those with a WebSocket. It
// grants nothing else; in particular it is not an admin cookie.
func (s *MagicAuthService) RenewWebSocketCookie(cookieHeader, instanceKey, requestURL string, now time.Time) string {
	name := wsCookiePrefix + instanceKey
	payload, ok := s.parseValidToken(parseCookies(cookieHeader)[name], wsTokenPrefix+instanceKey, now)
	if ok && !expiresSoon(payload, now) {
		return ""
	}
	token, _ := s.CreateCookieToken(wsTokenPrefix+instanceKey, now)
	return buildCookie(name, instanceKey, token, requestURL, cookieTTLSeconds)
}

// AllowsWebSocket reports whether the cookies let the caller use the
// instance's WebSocket: a WebSocket cookie or the magic admin cookie.
func (s *MagicAuthService) AllowsWebSocket(cookieHeader, instanceKey string, now time.Time) bool {
	return s.HasValidCookie(cookieHeader, instanceKey, now) ||
		s.ValidateToken(parseCookies(cookieHeader)[wsCookiePrefix+instanceKey], wsTokenPrefix+instanceKey, now)
}

// parseCookies parses a Cookie request header into a map. It splits on
// ';', trims each part, splits on the first '=', URL-decodes the value,
// and skips parts without an '='. This matches the Bun reference
// implementation exactly.
func parseCookies(cookieHeader string) map[string]string {
	cookies := make(map[string]string)
	if cookieHeader == "" {
		return cookies
	}
	for _, part := range strings.Split(cookieHeader, ";") {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		idx := strings.IndexByte(trimmed, '=')
		if idx == -1 {
			continue
		}
		name := trimmed[:idx]
		if name == "" {
			continue
		}
		rawValue := trimmed[idx+1:]
		value, err := url.QueryUnescape(rawValue)
		if err != nil {
			// Bun's decodeURIComponent would throw on invalid sequences;
			// the surrounding try/catch in the caller would then treat
			// the cookie as absent. Skip the malformed value here.
			continue
		}
		cookies[name] = value
	}
	return cookies
}

// isHTTPS reports whether the request URL uses the https scheme. It
// returns false on parse errors (matching the Bun reference).
func isHTTPS(requestURL string) bool {
	u, err := url.Parse(requestURL)
	if err != nil {
		return false
	}
	return u.Scheme == "https"
}

// randomNonce returns a base64url-encoded 12-byte random nonce. On the
// unlikely failure of the system PRNG it returns an empty nonce, which
// still yields a valid (if less random) token.
func randomNonce() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
