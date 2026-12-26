package httpapi

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/fadlee/gowa-manager/internal/auth"
	"github.com/fadlee/gowa-manager/internal/observability"
	"github.com/fadlee/gowa-manager/internal/proxy"
	"github.com/fadlee/gowa-manager/internal/users"
)

type Dependencies struct {
	Logger         *slog.Logger
	AllowedOrigins []string
	TestPanicRoute bool
	StaticFS       fs.FS
	// BootID optionally overrides the per-process boot identifier exposed by
	// GET /api/version. When empty, a random process-wide ID is used.
	BootID string
	// Users backs manager authentication. When nil (tests only), the
	// protected routes are served without authentication.
	Users             *users.Service
	Instances         InstanceService
	InstanceLifecycle InstanceLifecycle
	DeviceClient      InstanceDeviceClient
	ConnectionTester  InstanceConnectionTester
	AdminLinkIssuer   AdminLinkIssuer
	System            SystemService
	PortAllocator     PortAllocator
	PortChecker       PortChecker
	AutoUpdate        AutoUpdateService
	Versions          VersionService
	VersionInstaller  VersionInstaller
	Readiness         ReadinessProbe
	InstanceLogs      InstanceLogReader
	// TrustedProxies lists the reverse proxies whose X-Forwarded-For header
	// names the client. Empty means the header is ignored.
	TrustedProxies []netip.Prefix
	// Maintenance backs the settings of the scheduled jobs. Optional.
	Maintenance MaintenanceSettings
	// Notifications backs the notification settings. Optional.
	Notifications Notifications
	// Analytics backs resource usage history and its settings. Optional.
	Analytics AnalyticsService
	// InstanceDirResolver resolves an instance ID to its on-disk directory.
	// Optional: required by the read-only instance file manager routes and also
	// used by the app layer to wire the cleanup scheduler. Defined locally to
	// avoid an import cycle with the scheduler package.
	InstanceDirResolver InstanceDirResolver

	// Proxy-related dependencies. The /app/{key}/* routes are registered
	// outside the manager's Basic Auth middleware; they handle their own
	// authentication via magic admin cookies and instance-level Basic
	// Auth. When any of these are non-nil the proxy routes are exposed.
	HTTPProxy      *proxy.HTTPProxy
	WSBridge       *proxy.WSBridge
	MagicAuth      *auth.MagicAuthService
	InstanceLookup InstanceLookup

	// Metrics is an optional, opt-in observability collector. When non-nil
	// and enabled, a /metrics endpoint is registered. It requires a manager
	// login or API key as well as a loopback client, and emits a stable
	// Prometheus text format with bounded-cardinality labels.
	Metrics *observability.Metrics
}

// InstanceDirResolver resolves an instance ID to its data directory path.
// Implementations include *instances.Filesystem.
type InstanceDirResolver interface {
	InstanceDir(id int64) (string, error)
}

func New(deps Dependencies) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", healthHandler)
	mux.HandleFunc("/api/version", appVersionHandler(deps.StaticFS, deps.BootID))
	if deps.Readiness != nil {
		mux.HandleFunc("/api/ready", readyHandler(deps.Readiness))
	}

	// Protected routes (instances, system, versions, account, users) are
	// registered on a sub-mux wrapped with the auth middleware, which
	// accepts a session cookie, an API key, or a user's Basic credentials.
	// Health, ready, and the public /api/auth/* routes stay unprotected.
	protectedMux := http.NewServeMux()
	if deps.Instances != nil {
		registerInstanceRoutes(protectedMux, deps)
	}
	if deps.System != nil && deps.PortAllocator != nil {
		registerSystemRoutes(protectedMux, deps)
	}
	if deps.Versions != nil {
		registerVersionRoutes(protectedMux, deps)
	}
	if deps.Analytics != nil {
		registerAnalyticsRoutes(protectedMux, deps.Analytics)
	}
	if deps.Maintenance != nil {
		registerMaintenanceRoutes(protectedMux, deps.Maintenance)
	}
	if deps.Notifications != nil {
		registerNotificationRoutes(protectedMux, deps.Notifications)
	}
	if deps.Metrics != nil && deps.Metrics.Enabled() {
		protectedMux.HandleFunc("/metrics", deps.Metrics.Handler())
	}
	protectedHandler := http.Handler(protectedMux)
	if deps.Users != nil {
		authH := newAuthHandler(deps.Users, deps.TrustedProxies)
		authH.registerPublic(mux)
		authH.registerAccountRoutes(protectedMux)
		protectedHandler = authH.require(protectedMux)
		mux.Handle("/api/account", protectedHandler)
		mux.Handle("/api/account/", protectedHandler)
		mux.Handle("/api/users", protectedHandler)
		mux.Handle("/api/users/", protectedHandler)
	}
	mux.Handle("/api/instances", protectedHandler)
	mux.Handle("/api/instances/", protectedHandler)
	mux.Handle("/api/system/", protectedHandler)

	// Proxy routes (/app/{key}/*) are outside Basic Auth. They handle
	// their own authentication via magic admin cookies and instance-level
	// Basic Auth injected by the proxy layer.
	registerProxyRoutes(mux, deps)

	// Metrics endpoint: opt-in, loopback clients only, and authenticated,
	// because behind a reverse proxy on the same host every client looks
	// like a loopback one.
	if deps.Metrics != nil && deps.Metrics.Enabled() {
		mux.Handle("/metrics", protectedHandler)
	}

	if deps.TestPanicRoute {
		mux.HandleFunc("/api/__panic", func(http.ResponseWriter, *http.Request) { panic("test panic") })
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]any{"success": false, "error": "Not found"})
	})
	if deps.StaticFS != nil {
		mux.Handle("/", staticHandler(deps.StaticFS))
	}
	return recoverMiddleware(requestIDMiddleware(corsMiddleware(mux, deps.AllowedOrigins), deps.Logger), deps.Logger)
}

func requestIDMiddleware(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := r.Header.Get("X-Request-ID")
		if id == "" {
			id = newRequestID()
		}
		w.Header().Set("X-Request-ID", id)
		rw := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		if logger != nil {
			logger.Info("http request", "method", r.Method, "route", r.URL.Path, "status", rw.status, "duration", time.Since(start))
		}
	})
}

func recoverMiddleware(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				if recovered == http.ErrAbortHandler {
					// The proxy lost the instance in the middle of a response.
					// net/http drops the connection, which tells the client
					// that the body is incomplete.
					panic(recovered)
				}
				if logger != nil {
					logger.Error("http panic recovered", "method", r.Method, "route", r.URL.Path)
				}
				writeJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "error": "Internal server error"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func corsMiddleware(next http.Handler, allowedOrigins []string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && originAllowed(origin, allowedOrigins) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-API-Key")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// originAllowed reports whether a cross-origin page may read responses with
// the user's credentials. The web UI is served from the manager itself (or
// through the Vite proxy in development), so by default none may.
func originAllowed(origin string, allowed []string) bool {
	for _, candidate := range allowed {
		if strings.EqualFold(candidate, origin) {
			return true
		}
	}
	return false
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Hijack delegates to the underlying ResponseWriter's Hijack method so
// that WebSocket upgrades and other connection-hijacking handlers work
// through the request-ID middleware. If the underlying writer does not
// implement http.Hijacker, an error is returned.
func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrHijacked
	}
	return h.Hijack()
}

// Flush delegates to the underlying ResponseWriter's Flush method so
// that streaming responses and WebSocket upgrades work through the
// middleware. If the underlying writer does not implement http.Flusher,
// Flush is a no-op.
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return time.Now().Format("20060102150405.000000000")
	}
	return hex.EncodeToString(b[:])
}
