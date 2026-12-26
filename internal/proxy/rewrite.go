package proxy

import (
	"bytes"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/fadlee/gowa-manager/internal/auth"
	"github.com/fadlee/gowa-manager/internal/instances"
)

// hopByHopHeaders are the per-hop headers defined by RFC 7230 that must
// not be forwarded by a proxy. The Host header is also removed because
// the proxy sets its own Host when dialing the upstream.
var hopByHopHeaders = []string{
	"Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"TE",
	"Trailers",
	"Transfer-Encoding",
	"Upgrade",
}

// PrepareForwardHeaders returns a NEW http.Header derived from
// originalHeaders, suitable for forwarding to the upstream instance.
// The original header map is never mutated.
//
// The returned headers:
//   - include X-Forwarded-For (existing value or "localhost"),
//     X-Forwarded-Proto ("http"), and X-Forwarded-Host (existing Host
//     or "localhost");
//   - have the Host header and all hop-by-hop headers removed;
//   - have an instance Basic Auth Authorization header injected when no
//     Authorization is present, a MagicAuthService is provided, and the
//     request carries a valid magic admin cookie for the instance.
func PrepareForwardHeaders(originalHeaders http.Header, instance instances.Instance, magicAuth *auth.MagicAuthService, requestURL *url.URL) http.Header {
	out := originalHeaders.Clone()

	// X-Forwarded-* headers.
	if existing := out.Get("X-Forwarded-For"); existing == "" {
		out.Set("X-Forwarded-For", "localhost")
	}
	out.Set("X-Forwarded-Proto", "http")
	if host := out.Get("Host"); host != "" {
		out.Set("X-Forwarded-Host", host)
	} else {
		out.Set("X-Forwarded-Host", "localhost")
	}

	removeManagerCookie(out)

	// Remove Host and hop-by-hop headers.
	out.Del("Host")
	for _, h := range hopByHopHeaders {
		out.Del(h)
	}

	// Instance auth injection: only when no Authorization is already
	// present and a valid magic cookie exists for this instance.
	if out.Get("Authorization") == "" && magicAuth != nil && instance.Key != "" {
		cookieHeader := out.Get("Cookie")
		if magicAuth.HasValidCookie(cookieHeader, instance.Key, time.Now()) {
			if authHeader := GetInstanceBasicAuthHeader(instance); authHeader != "" {
				out.Set("Authorization", authHeader)
			}
		}
	}

	return out
}

// removeManagerCookie drops the manager's own session cookie, which browsers
// send along to /app/ paths. An instance must never receive it: whoever has
// it is logged in to the manager.
func removeManagerCookie(headers http.Header) {
	lines := headers.Values("Cookie")
	if len(lines) == 0 {
		return
	}
	var kept []string
	for _, pair := range strings.Split(strings.Join(lines, ";"), ";") {
		pair = strings.TrimSpace(pair)
		name, _, _ := strings.Cut(pair, "=")
		if pair != "" && strings.TrimSpace(name) != auth.SessionCookieName {
			kept = append(kept, pair)
		}
	}
	headers.Del("Cookie")
	if len(kept) > 0 {
		headers.Set("Cookie", strings.Join(kept, "; "))
	}
}

// RewriteBrowserSource makes a browser request that came from the
// manager's own pages look same-origin to the upstream GOWA instance.
//
// GOWA rejects state-changing browser requests (and WebSocket upgrades)
// whose Origin or Referer is not its own host or listed in
// APP_TRUSTED_ORIGINS. Behind this proxy GOWA sees its own loopback
// address as the host, so the manager's origin never matches. An Origin
// or Referer whose host equals managerHost (the Host the browser used to
// reach the manager) is rewritten to upstreamHost. Any other value is
// left as is, so GOWA still blocks requests from other sites.
//
// headers is modified in place.
func RewriteBrowserSource(headers http.Header, managerHost, upstreamHost string) {
	if managerHost == "" || upstreamHost == "" {
		return
	}
	if origin := headers.Get("Origin"); origin != "" {
		if _, ok := fromManagerHost(origin, managerHost); ok {
			headers.Set("Origin", "http://"+upstreamHost)
		}
	}
	if referer := headers.Get("Referer"); referer != "" {
		if u, ok := fromManagerHost(referer, managerHost); ok {
			u.Scheme = "http"
			u.Host = upstreamHost
			headers.Set("Referer", u.String())
		}
	}
}

// fromManagerHost parses raw as an http(s) URL and reports whether its
// host is managerHost. Default ports are ignored on both sides, and the
// scheme is not compared because a TLS-terminating proxy in front of the
// manager forwards https traffic over plain http.
func fromManagerHost(raw, managerHost string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, false
	}
	return u, strings.EqualFold(stripDefaultPort(u.Host), stripDefaultPort(managerHost))
}

func stripDefaultPort(host string) string {
	if h, ok := strings.CutSuffix(host, ":80"); ok {
		return h
	}
	if h, ok := strings.CutSuffix(host, ":443"); ok {
		return h
	}
	return host
}

// GetInstanceBasicAuthHeader returns the "Basic <base64(user:pass)>"
// header value for the first basicAuth entry in the instance config, or
// an empty string when no basic auth is configured or the config is
// invalid. This mirrors the Bun getFirstInstanceBasicAuthHeader.
func GetInstanceBasicAuthHeader(instance instances.Instance) string {
	username, password, ok := GetInstanceBasicAuthCredentials(instance)
	if !ok {
		return ""
	}
	creds := username + ":" + password
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(creds))
}

// GetInstanceBasicAuthCredentials returns the first basicAuth username
// and password from the instance config. It returns ("", "", false) when
// no basic auth is configured, the config is invalid, or the first entry
// is missing a username or password. It is the single source of truth
// for both proxy header injection and the GOWA UI localStorage bootstrap
// so both paths select exactly the same credential pair.
func GetInstanceBasicAuthCredentials(instance instances.Instance) (username string, password string, ok bool) {
	if instance.Config == "" {
		return "", "", false
	}
	var cfg struct {
		Flags struct {
			BasicAuth []struct {
				Username string `json:"username"`
				Password string `json:"password"`
			} `json:"basicAuth"`
		} `json:"flags"`
	}
	if err := json.Unmarshal([]byte(instance.Config), &cfg); err != nil {
		return "", "", false
	}
	if len(cfg.Flags.BasicAuth) == 0 {
		return "", "", false
	}
	first := cfg.Flags.BasicAuth[0]
	if first.Username == "" || first.Password == "" {
		return "", "", false
	}
	return first.Username, first.Password, true
}

// isInstanceBasicAuth reports whether authorization holds one of the Basic
// Auth pairs in the instance config.
func isInstanceBasicAuth(instance instances.Instance, authorization string) bool {
	if authorization == "" {
		return false
	}
	username, password, ok := (&http.Request{Header: http.Header{"Authorization": {authorization}}}).BasicAuth()
	if !ok {
		return false
	}
	for _, pair := range instances.ParseConfig(instance.Config).Flags.BasicAuth {
		sameName := subtle.ConstantTimeCompare([]byte(pair.Username), []byte(username))
		samePassword := subtle.ConstantTimeCompare([]byte(pair.Password), []byte(password))
		if pair.Password != "" && sameName&samePassword == 1 {
			return true
		}
	}
	return false
}

// isolateStoredFile protects the manager from files in GOWA's /statics
// folder, which holds media received from anyone on WhatsApp. Instances share
// the manager's origin, so a script in such a file could use the manager API as
// the signed-in user. A type that can hold scripts is shown sandboxed: without
// scripts, and with an origin of its own. Types that cannot are left alone,
// because browsers do not show sandboxed PDFs.
func isolateStoredFile(resp *http.Response, requestPath string) {
	// Clean the path like GOWA's server does, so that an encoded "//" or ".."
	// cannot hide the folder.
	_, subPath := splitProxyPath(path.Clean("/" + strings.ReplaceAll(requestPath, `\`, "/")))
	folder, _, _ := strings.Cut(strings.TrimPrefix(subPath, "/"), "/")
	if !strings.EqualFold(folder, "statics") { // GOWA's routes ignore case
		return
	}
	contentType := resp.Header.Get("Content-Type")
	if contentType == "" && resp.StatusCode == http.StatusNotModified {
		// The headers of a 304 replace those of the cached file.
		contentType = mime.TypeByExtension(path.Ext(requestPath))
	}
	resp.Header.Set("X-Content-Type-Options", "nosniff")
	if !isInertContentType(contentType) {
		resp.Header.Add("Content-Security-Policy", "sandbox")
	}
}

// isInertContentType reports whether browsers never run scripts from content
// of this type. Unknown types count as unsafe.
func isInertContentType(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	switch mediaType {
	case "application/pdf", "application/json", "application/octet-stream", "application/zip", "text/plain":
		return true
	case "image/svg+xml":
		return false
	}
	kind, _, _ := strings.Cut(mediaType, "/")
	return kind == "image" || kind == "video" || kind == "audio"
}

// isHTMLContentType reports whether the given Content-Type indicates an
// HTML response that may be eligible for the GOWA UI localStorage
// bootstrap injection. It is case-insensitive and accepts parameters
// such as "charset=utf-8".
func isHTMLContentType(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	return ct == "text/html" || strings.HasPrefix(ct, "text/html;")
}

// gowaUIConnectionState mirrors the persisted Zustand state shape read
// by new GOWA UI releases under the localStorage key
// "gowa-ui.connection.v1".
type gowaUIConnectionState struct {
	State struct {
		BaseURL  string `json:"baseUrl"`
		Username string `json:"username"`
		Password string `json:"password"`
	} `json:"state"`
	Version int `json:"version"`
}

// gowaUIDeviceState mirrors the persisted Zustand state shape read by
// new GOWA UI releases under the localStorage key
// "gowa-ui.device.v1".
type gowaUIDeviceState struct {
	State struct {
		SelectedDeviceID string `json:"selectedDeviceId"`
	} `json:"state"`
	Version int `json:"version"`
}

// InjectGOWAUILocalStorageBootstrap returns html with an inline script
// that writes the GOWA UI connection and device localStorage entries
// expected by new GOWA UI releases. The script is inserted before the
// first <script type="module"> tag, or immediately after the opening
// <head> tag when no module script is present.
//
// When the instance has no usable Basic Auth credentials, the connection
// is written with an empty username and password. When no safe insertion
// point can be found, the original html bytes are returned unchanged.
// All dynamic values are serialized with json.Marshal and
// the JSON payload is sanitized so the literal sequence "</script"
// cannot terminate the inline script element early.
//
// managerOrigin must be the browser-visible origin of the manager
// (scheme://host) and must not include a trailing slash; a trailing
// slash is trimmed defensively.
func InjectGOWAUILocalStorageBootstrap(html []byte, managerOrigin string, instance instances.Instance) []byte {
	// Without Basic Auth the credentials stay empty, but the connection is
	// still written: every instance shares the manager origin's
	// localStorage, so skipping it would leave the previously opened
	// instance's connection in place and open the wrong instance.
	username, password, _ := GetInstanceBasicAuthCredentials(instance)

	connection := gowaUIConnectionState{Version: 0}
	connection.State.BaseURL = strings.TrimRight(managerOrigin, "/") + "/app/" + instance.Key
	connection.State.Username = username
	connection.State.Password = password
	connectionJSON, err := json.Marshal(connection)
	if err != nil {
		return html
	}

	device := gowaUIDeviceState{Version: 0}
	device.State.SelectedDeviceID = "default"
	deviceJSON, err := json.Marshal(device)
	if err != nil {
		return html
	}

	// Defend against the HTML parser terminating the inline script
	// element early: replace every case-insensitive "</script" sequence
	// in the marshaled JSON with a safe split form.
	safeConnectionJSON := sanitizeScriptJSON(connectionJSON)
	safeDeviceJSON := sanitizeScriptJSON(deviceJSON)

	script := []byte(`<script>(function(){try{` +
		`localStorage.setItem("gowa-ui.connection.v1",` + string(safeConnectionJSON) + `);` +
		`localStorage.setItem("gowa-ui.device.v1",` + string(safeDeviceJSON) + `);` +
		`}catch(e){}})();</script>`)

	insertAt, found := findGOWAUIBootstrapInsertionPoint(html)
	if !found {
		return html
	}

	out := make([]byte, 0, len(html)+len(script))
	out = append(out, html[:insertAt]...)
	out = append(out, script...)
	out = append(out, html[insertAt:]...)
	return out
}

// findGOWAUIBootstrapInsertionPoint returns the byte offset at which the
// GOWA UI bootstrap script should be inserted. It prefers the position
// immediately before the first <script type="module"> tag so the
// bootstrap runs before the GOWA UI bundle. When no module script is
// present it falls back to immediately after the opening <head> tag.
// It returns (0, false) when no safe insertion point exists.
func findGOWAUIBootstrapInsertionPoint(html []byte) (int, bool) {
	lower := bytes.ToLower(html)
	if idx := bytes.Index(lower, []byte(`<script`)); idx >= 0 {
		// Walk forward to the end of the opening <script ...> tag and
		// check whether it carries type="module". We accept either
		// single or double quotes around the attribute value.
		end := bytes.IndexByte(lower[idx:], '>')
		if end < 0 {
			// No closing '>' for this script tag; fall through to the
			// <head> fallback rather than risk splitting the tag.
		} else {
			tag := lower[idx : idx+end+1]
			if isModuleScriptTag(tag) {
				return idx, true
			}
		}
	}
	if idx := bytes.Index(lower, []byte("<head>")); idx >= 0 {
		return idx + len("<head>"), true
	}
	return 0, false
}

// isModuleScriptTag reports whether the given lowercased opening <script
// ...> tag (including the closing '>') declares type="module".
func isModuleScriptTag(tag []byte) bool {
	for _, quote := range []string{`"`, `'`} {
		if bytes.Contains(tag, []byte(`type=`+quote+`module`+quote)) {
			return true
		}
	}
	return false
}

// sanitizeScriptJSON replaces every case-insensitive "</script"
// sequence in data with "<\\/script" so the bytes cannot terminate an
// inline <script> element when embedded as a JavaScript string literal.
// json.Marshal already escapes '/' as "\/" when the data is a string,
// but nested string values inside objects are emitted with the raw
// forward slash; this defense covers both cases uniformly.
func sanitizeScriptJSON(data []byte) []byte {
	lower := bytes.ToLower(data)
	if !bytes.Contains(lower, []byte("</script")) {
		return data
	}
	// Build the replacement on a single pass. The replacement keeps
	// the JSON valid because "<\/script" is a valid JavaScript string
	// literal escape for "<\/script" (the backslash before '/' is
	// ignored by JSON.parse and JS string parsing).
	var out bytes.Buffer
	out.Grow(len(data))
	i := 0
	for i < len(data) {
		if i+8 <= len(data) && bytes.EqualFold(data[i:i+8], []byte("</script")) {
			out.WriteString(`<\/script`)
			i += 8
			continue
		}
		out.WriteByte(data[i])
		i++
	}
	return out.Bytes()
}

// StripAbsoluteURLs makes the links in a JSON response that point at the
// instance itself (such as a QR code image) relative, because the browser
// cannot reach the instance's loopback address. port is the instance's port.
//
// Everything else is copied byte for byte: URLs of other sites are data, for
// example links in chat messages or webhook addresses, and decoding numbers
// would round large ones. Input that is not valid JSON is returned unchanged.
func StripAbsoluteURLs(data []byte, port int) []byte {
	if !bytes.Contains(data, []byte(`"http:`)) || !json.Valid(data) {
		return data
	}
	var out bytes.Buffer
	copied := 0
	for pos := 0; ; {
		quote := bytes.IndexByte(data[pos:], '"')
		if quote < 0 {
			break
		}
		start := pos + quote
		end := start + 1
		for data[end] != '"' {
			if data[end] == '\\' {
				end++
			}
			end++
		}
		end++
		pos = end
		if !bytes.HasPrefix(data[start:end], []byte(`"http:`)) || isObjectKey(data[end:]) {
			continue
		}
		var value string
		if err := json.Unmarshal(data[start:end], &value); err != nil {
			continue
		}
		relative, ok := instanceRelativeURL(value, port)
		if !ok {
			continue
		}
		encoded, err := json.Marshal(relative)
		if err != nil {
			continue
		}
		out.Write(data[copied:start])
		out.Write(encoded)
		copied = end
	}
	if copied == 0 {
		return data
	}
	out.Write(data[copied:])
	return out.Bytes()
}

// isObjectKey reports whether the JSON string that rest follows is an object
// key.
func isObjectKey(rest []byte) bool {
	rest = bytes.TrimLeft(rest, " \t\r\n")
	return len(rest) > 0 && rest[0] == ':'
}

// instanceRelativeURL returns the path, query, and fragment of a URL that
// points at the instance listening on port. GOWA builds its links from the
// Host header (the address the proxy dials) or from X-Forwarded-Host, which
// PrepareForwardHeaders sets to "localhost".
func instanceRelativeURL(raw string, port int) (string, bool) {
	for _, origin := range []string{
		fmt.Sprintf("http://127.0.0.1:%d", port),
		fmt.Sprintf("http://localhost:%d", port),
		"http://localhost",
	} {
		rest, ok := strings.CutPrefix(raw, origin)
		if !ok {
			continue
		}
		switch {
		case strings.HasPrefix(rest, "/"):
			return rest, true
		case rest == "" || rest[0] == '?' || rest[0] == '#':
			return "/" + rest, true
		}
	}
	return "", false
}

// IsBinaryContent reports whether the given Content-Type indicates
// binary content that should be passed through without URL rewriting.
// It mirrors the Bun isBinaryContent behaviour.
func IsBinaryContent(contentType string) bool {
	binaryTypes := []string{
		"image/",
		"video/",
		"audio/",
		"application/pdf",
		"application/zip",
		"application/octet-stream",
		"font/",
		"application/font",
	}
	for _, t := range binaryTypes {
		if strings.Contains(contentType, t) {
			return true
		}
	}
	return false
}

// RewriteRedirectLocation rewrites a redirect Location header so that
// redirects pointing at the upstream's localhost URL stay within the
// proxy prefix. A Location of the form "http://localhost:{port}/path"
// is rewritten to "/app/{instanceKey}/path". A bare path that is not
// already under the proxy prefix is likewise prefixed. Locations that
// are already prefixed, or that point to an external host, are returned
// unchanged.
func RewriteRedirectLocation(location, instanceKey, requestHost string) string {
	if location == "" {
		return location
	}

	prefix := "/" + ProxyPrefix + "/" + instanceKey

	// Absolute loopback URL: strip scheme + host, keep path + query. The
	// proxy dials the upstream as 127.0.0.1, so that is the host GOWA
	// echoes into Host-derived redirects; "localhost" is still matched for
	// upstreams that emit it regardless of the dialed host.
	if strings.HasPrefix(location, "http://127.0.0.1:") || strings.HasPrefix(location, "http://localhost:") {
		u, err := url.Parse(location)
		if err != nil {
			return location
		}
		relative := u.Path
		if u.RawQuery != "" {
			relative += "?" + u.RawQuery
		}
		if u.RawFragment != "" {
			relative += "#" + u.RawFragment
		}
		if relative == "" {
			relative = "/"
		}
		return prefix + relative
	}

	// Bare absolute path: prefix unless already under the proxy prefix.
	if strings.HasPrefix(location, "/") && !strings.HasPrefix(location, prefix) {
		return prefix + location
	}

	return location
}

// RewriteSetCookie rewrites a Set-Cookie response header so that cookies
// set by the upstream instance are scoped under the proxy prefix
// (/app/{instanceKey}) instead of leaking to other paths or instances.
// The Domain attribute is removed so the cookie is host-only (bound to
// the manager's host as seen by the browser). The cookie name/value and
// other attributes (Secure, HttpOnly, SameSite, Max-Age, Expires) are
// preserved. An empty input returns an empty string.
func RewriteSetCookie(setCookie, instanceKey, requestHost string) string {
	if setCookie == "" {
		return setCookie
	}
	prefix := "/" + ProxyPrefix + "/" + instanceKey

	parts := strings.Split(setCookie, ";")
	var kept []string
	hasPath := false
	for i, part := range parts {
		trimmed := strings.TrimSpace(part)
		if i == 0 {
			// The first part is the cookie name=value; keep verbatim.
			kept = append(kept, part)
			continue
		}
		lower := strings.ToLower(trimmed)
		switch {
		case strings.HasPrefix(lower, "path="):
			hasPath = true
			original := strings.TrimSpace(trimmed[len("path="):])
			rewritten := prefix
			if original != "" && original != "/" {
				rewritten = prefix + original
			}
			kept = append(kept, " Path="+rewritten)
		case strings.HasPrefix(lower, "domain="):
			// Drop the Domain attribute so the cookie is host-only.
			continue
		default:
			kept = append(kept, part)
		}
	}
	if !hasPath {
		kept = append(kept, " Path="+prefix)
	}
	return strings.Join(kept, ";")
}
