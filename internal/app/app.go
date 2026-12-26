package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/fadlee/gowa-manager/internal/analytics"
	"github.com/fadlee/gowa-manager/internal/auth"
	"github.com/fadlee/gowa-manager/internal/buildinfo"
	"github.com/fadlee/gowa-manager/internal/config"
	"github.com/fadlee/gowa-manager/internal/database"
	"github.com/fadlee/gowa-manager/internal/httpapi"
	"github.com/fadlee/gowa-manager/internal/instancelogs"
	"github.com/fadlee/gowa-manager/internal/instances"
	"github.com/fadlee/gowa-manager/internal/maintenance"
	"github.com/fadlee/gowa-manager/internal/monitoring"
	"github.com/fadlee/gowa-manager/internal/notify"
	"github.com/fadlee/gowa-manager/internal/observability"
	"github.com/fadlee/gowa-manager/internal/ownership"
	"github.com/fadlee/gowa-manager/internal/proxy"
	"github.com/fadlee/gowa-manager/internal/scheduler"
	staticassets "github.com/fadlee/gowa-manager/internal/static"
	"github.com/fadlee/gowa-manager/internal/supervisor"
	"github.com/fadlee/gowa-manager/internal/system"
	"github.com/fadlee/gowa-manager/internal/users"
	"github.com/fadlee/gowa-manager/internal/versions"
)

type Releaser interface{ Release() error }
type Closer interface{ Close() error }

type DBHandle interface {
	Closer
	SQLDB() *database.DB
}

// Schedulers is the handle returned by BuildSchedulers. Start launches the
// background schedulers (cleanup + auto-update); Stop halts them and waits
// for in-flight jobs to finish. Both are idempotent.
type Schedulers interface {
	Start(ctx context.Context) error
	Stop()
}

// RuntimeConnections is an optional hook for closing runtime-level
// connections (device client, process monitor) during shutdown. It is
// invoked after HTTP drain and before child-process cleanup. Implementations
// must be idempotent. If nil, the step is a no-op (documented below).
type RuntimeConnections interface {
	Close() error
}

type Options struct {
	Config          config.Config
	Logger          *slog.Logger
	AcquireLock     func(context.Context, string) (Releaser, error)
	OpenDB          func(context.Context, string) (Closer, error)
	BuildHTTPDeps   func(context.Context, httpDepsOptions) (httpapi.Dependencies, error)
	BuildSchedulers func(context.Context, httpapi.Dependencies) (Schedulers, error)
	Listen          func(network, address string) (net.Listener, error)
	OnStarted       func(addr string)
	// OnSetupToken, when non-nil, is called before OnStarted with the
	// one-time token required to register the first user. It is only
	// called when no users exist.
	OnSetupToken         func(token string)
	OnReadiness          func(*httpapi.AtomicReadiness)
	ReconcileConcurrency int
	// AutoUpdateInterval is the interval between auto-update checks. Defaults
	// to 1 hour when zero.
	AutoUpdateInterval time.Duration
	// ForceShutdown, when closed, forces an immediate (non-graceful)
	// shutdown: the HTTP server is closed without draining and the shutdown
	// timeout is skipped. This models the second SIGINT/SIGTERM force path.
	// When nil, only ctx.Done triggers shutdown.
	ForceShutdown <-chan struct{}
	// OnEvent, when non-nil, is called at each lifecycle step (startup and
	// shutdown) with a short event tag. It is intended for lifecycle-order
	// tests and must not block. Tags: "reconcile-start", "reconcile-done",
	// "ready", "unready", "stop-http-intake", "drain-done",
	// "close-websockets", "runtime-connections-closed", "child-policy".
	OnEvent func(string)
}

func Run(ctx context.Context, opts Options) error {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	emit := func(tag string) {
		if opts.OnEvent != nil {
			opts.OnEvent(tag)
		}
	}
	acquireLock := opts.AcquireLock
	if acquireLock == nil {
		acquireLock = func(ctx context.Context, dataDir string) (Releaser, error) {
			// ponytail: fixed 30s timeout on startup lock contention; increase if shutdown takes longer.
			lockCtx, cancel := context.WithTimeout(ctx, ownership.DefaultLockTimeout)
			defer cancel()
			return ownership.AcquireContext(lockCtx, dataDir)
		}
	}
	openDB := opts.OpenDB
	if openDB == nil {
		openDB = func(ctx context.Context, dataDir string) (Closer, error) { return database.Open(ctx, dataDir) }
	}
	listen := opts.Listen
	if listen == nil {
		listen = net.Listen
	}
	buildDeps := opts.BuildHTTPDeps
	if buildDeps == nil {
		buildDeps = buildHTTPDeps
	}
	buildSchedulers := opts.BuildSchedulers
	if buildSchedulers == nil {
		buildSchedulers = buildDefaultSchedulers(opts.AutoUpdateInterval)
	}

	// --- Startup: lock -> DB -> services -> listen -> reconcile -> schedulers -> ready ---

	lock, err := acquireLock(ctx, opts.Config.DataDir)
	if err != nil {
		return err
	}
	releaseLock := true
	defer func() {
		if releaseLock {
			_ = lock.Release()
		}
	}()

	dbCloser, err := openDB(ctx, opts.Config.DataDir)
	if err != nil {
		return err
	}
	closeDB := true
	defer func() {
		if closeDB {
			_ = dbCloser.Close()
		}
	}()
	db, ok := dbFromCloser(dbCloser)
	deps := httpapi.Dependencies{Logger: logger, StaticFS: staticassets.FS()}
	if ok {
		builtDeps, err := buildDeps(ctx, httpDepsOptions{DB: db, DataDir: opts.Config.DataDir, Logger: logger, MetricsEnabled: opts.Config.MetricsEnabled, AdminUsername: opts.Config.AdminUsername, AdminPassword: opts.Config.AdminPassword, AdminLinkSecret: opts.Config.AdminLinkSecret, TrustedProxies: opts.Config.TrustedProxies})
		if err != nil {
			return err
		}
		deps = builtDeps
	} else if opts.BuildHTTPDeps != nil {
		builtDeps, err := buildDeps(ctx, httpDepsOptions{DataDir: opts.Config.DataDir, Logger: logger, MetricsEnabled: opts.Config.MetricsEnabled, AdminUsername: opts.Config.AdminUsername, AdminPassword: opts.Config.AdminPassword, AdminLinkSecret: opts.Config.AdminLinkSecret, TrustedProxies: opts.Config.TrustedProxies})
		if err != nil {
			return err
		}
		deps = builtDeps
	} else {
		return errors.New("database handle does not expose sqlite connection")
	}
	// The ownership lock is held and nothing has been started yet, so any
	// process running a GOWA binary of this data directory is a leftover.
	if stopped, err := supervisor.StopOrphans(ctx, filepath.Join(opts.Config.DataDir, "bin")); errors.Is(err, supervisor.ErrOrphanRunning) {
		// Starting its instance again would run two processes on one session.
		return err
	} else if err != nil {
		logger.Error("failed to stop leftover instance processes", "error", err)
	} else if stopped > 0 {
		logger.Warn("stopped instance processes left behind by a previous manager", "count", stopped)
	}
	if !opts.Config.SkipStartupInstall && startupInstallWanted(deps) {
		installStartupVersion(ctx, deps, logger)
	}

	ln, err := listenFirstAvailable(listen, opts.Config.Host, opts.Config.Port)
	if err != nil {
		return err
	}
	readiness := httpapi.NewReadiness()
	deps.Readiness = readiness
	if opts.OnReadiness != nil {
		opts.OnReadiness(readiness)
	}
	// No read or write timeout: log streams, proxied uploads, and WebSockets
	// may stay open for a long time.
	server := &http.Server{Handler: httpapi.New(deps), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	errCh := make(chan error, 1)
	go func() {
		errCh <- server.Serve(ln)
	}()
	if deps.Users != nil && opts.OnSetupToken != nil {
		if token := deps.Users.SetupToken(); token != "" {
			opts.OnSetupToken(token)
		}
	}
	if opts.OnStarted != nil {
		opts.OnStarted(ln.Addr().String())
	}
	logger.Info("Go manager HTTP server started", "addr", ln.Addr().String())

	// Build schedulers now (after deps are wired) but do not start them until
	// reconciliation completes, matching the startup order:
	// reconciliation -> schedulers -> ready.
	schedulers, err := buildSchedulers(ctx, deps)
	if err != nil {
		logger.Error("failed to build schedulers", "error", err)
		// Schedulers are non-fatal: the manager can still serve without
		// background cleanup/auto-update. We continue with a no-op so
		// shutdown ordering remains consistent.
		schedulers = noopSchedulers{}
	}

	// Reconcile previously-running instances after the HTTP server is
	// listening so /api/ready can be polled. Readiness stays not-ready until
	// BOTH reconciliation AND scheduler start complete (per the plan order:
	// reconciliation -> schedulers -> ready).
	reconcileCtx, cancelReconcile := context.WithCancel(ctx)
	reconcileDone := make(chan struct{})
	schedulersStarted := make(chan struct{})
	go func() {
		defer close(reconcileDone)
		defer cancelReconcile()
		emit("reconcile-start")
		runReconciliation(reconcileCtx, deps, logger, opts.ReconcileConcurrency, nil) // readiness flipped after schedulers start
		emit("reconcile-done")
		// Start schedulers after reconciliation completes (or is cancelled).
		// On cancellation we skip scheduler start to avoid launching
		// background work during shutdown.
		if reconcileCtx.Err() == nil {
			if err := schedulers.Start(ctx); err != nil {
				logger.Error("failed to start schedulers", "error", err)
			}
		}
		close(schedulersStarted)
		emit("ready")
		readiness.SetReady()
	}()

	// --- Wait for shutdown trigger (ctx.Done, server error, or force signal) ---
	force := false
	select {
	case <-ctx.Done():
	case <-opts.ForceShutdown:
		force = true
	case err := <-errCh:
		// The server failed. Shut everything else down in order; the error
		// is collected below.
		errCh <- err
	}

	// --- Shutdown: unready -> stop HTTP intake -> cancel schedulers -> drain ->
	//   close WebSockets -> close runtime connections -> child policy ->
	//   close DB -> release lock ---

	// 1. Mark not-ready so /api/ready returns 503 during drain.
	readiness.SetNotReady()
	emit("unready")
	if children, ok := deps.InstanceLifecycle.(childProcesses); ok {
		children.BeginShutdown()
	}

	// 2. Stop HTTP intake and drain in-flight requests. server.Shutdown
	//    closes the listener (stopping new connections) and waits for active
	//    requests to finish. On the force path (second signal), server.Close
	//    immediately closes all connections without draining.
	//    "stop-http-intake" and "drain" are both handled by Shutdown/Close;
	//    we emit the intake event first, then perform the drain, then emit
	//    drain-done.
	emit("stop-http-intake")

	// 3. Cancel reconciliation (if still running) and stop schedulers BEFORE
	//    draining so background work does not touch the DB during drain.
	cancelReconcile()
	<-reconcileDone
	<-schedulersStarted
	schedulers.Stop()

	// 4. Drain in-flight HTTP requests (graceful) or force-close (second signal).
	if force {
		_ = server.Close()
	} else {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		go func() {
			select {
			case <-opts.ForceShutdown:
				cancel()
			case <-shutdownCtx.Done():
			}
		}()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
		}
		cancel()
	}
	emit("drain-done")

	// 5. Close all WebSocket proxy connections. This tears down active
	//    upstream bridges so in-flight WS clients receive close frames
	//    before child-process cleanup and DB close. Safe to call when no
	//    connections are active (registry is empty) and when WSBridge is
	//    nil (degraded builds/tests that don't wire proxy deps).
	if deps.WSBridge != nil {
		deps.WSBridge.CloseAll()
	}
	emit("close-websockets")

	// 6. Close runtime connections hook (device client, monitor). No-op when
	//    the deps don't expose a RuntimeConnections closer. This is
	//    documented as a no-op for degraded builds.
	if rc, ok := extractRuntimeConnections(deps); ok {
		_ = rc.Close()
	}
	emit("runtime-connections-closed")

	// 7. Stop the instance processes while the DB is still open. Their saved
	//    status stays "running", so the next start brings them back. A second
	//    signal, or running out of time, kills them instead.
	if children, ok := deps.InstanceLifecycle.(childProcesses); ok {
		stopCtx, cancel := context.WithTimeout(context.Background(), childStopTimeout)
		if force {
			cancel()
		} else if opts.ForceShutdown != nil {
			go func() {
				select {
				case <-opts.ForceShutdown:
					cancel()
				case <-stopCtx.Done():
				}
			}()
		}
		if err := children.Shutdown(stopCtx); err != nil {
			logger.Error("failed to stop all instances", "error", err)
		}
		cancel()
	}
	emit("child-policy")

	// Collect the server error from errCh. By this point server.Shutdown or
	// server.Close has returned, which means server.Serve has also returned
	// and errCh is guaranteed to have a value.
	serverErr := <-errCh

	// 8-9. Close DB and release lock, collecting all errors via errors.Join
	//      so a failure in one step does not skip later cleanup.
	var errs []error
	if serverErr != nil && !errors.Is(serverErr, http.ErrServerClosed) {
		errs = append(errs, serverErr)
	}
	if err := dbCloser.Close(); err != nil {
		errs = append(errs, fmt.Errorf("close database: %w", err))
	}
	closeDB = false
	if err := lock.Release(); err != nil {
		errs = append(errs, fmt.Errorf("release lock: %w", err))
	}
	releaseLock = false
	return errors.Join(errs...)
}

type httpDepsOptions struct {
	DB             *database.DB
	DataDir        string
	Logger         *slog.Logger
	MetricsEnabled bool
	AdminUsername  string
	AdminPassword  string
	// AdminLinkSecret overrides the persisted magic admin link secret.
	AdminLinkSecret string
	TrustedProxies  []netip.Prefix
}

// childStopTimeout bounds stopping the instance processes on shutdown. It is
// longer than the supervisor's grace period before it kills a process.
const childStopTimeout = 10 * time.Second

// childProcesses is implemented by the instance lifecycle that owns the GOWA
// processes.
type childProcesses interface {
	BeginShutdown()
	Shutdown(context.Context) error
}

func buildHTTPDeps(ctx context.Context, opts httpDepsOptions) (httpapi.Dependencies, error) {
	if opts.DB == nil || opts.DB.SQL == nil {
		return httpapi.Dependencies{}, errors.New("database handle is required")
	}
	repo := instances.NewSQLiteRepository(opts.DB.SQL)
	filesystem, err := instances.NewFilesystem(opts.DataDir)
	if err != nil {
		return httpapi.Dependencies{}, err
	}
	portAllocator := system.NewPortAllocator(repo)
	deviceClient := instances.NewDeviceClient(instances.DeviceClientOptions{})
	processMonitor := monitoring.New(monitoring.MonitorOptions{})
	logStore := instancelogs.NewStore(instancelogs.DefaultCapacity)
	releases := versions.NewGitHubClient("", nil)
	versionService := versions.NewService(opts.DataDir, releases)
	versionInstaller := versions.NewInstaller(opts.DataDir, releases, nil)
	lifecycleCallbacks := &appLifecycleCallbacks{repo: repo, cache: deviceClient, monitor: processMonitor}
	processSupervisor := supervisor.New(supervisor.SupervisorConfig{StatusCallback: lifecycleCallbacks.PersistSupervisorStatus, ExitCallback: lifecycleCallbacks.PersistSupervisorExit})
	var notifications *notify.Service // set below, before any instance starts
	lifecycle := instances.NewLifecycleService(instances.LifecycleOptions{OnCrash: func(id int64, restarting bool) { notifications.InstanceCrashed(id, restarting) }, Repository: repo, Filesystem: filesystem, PortAllocator: portAllocator, PortChecker: appPortChecker{}, VersionResolver: appVersionResolver{service: versionService}, Supervisor: processSupervisor, DeviceCache: deviceClient, Monitor: processMonitor, Logs: logStore, Logger: opts.Logger})
	versionService.InUse = versionsInUse(repo, versionService, lifecycle)
	// The supervisor is built before the lifecycle service, so its callbacks
	// are bound now: exit handling needs the lifecycle's log store and logger.
	lifecycleCallbacks.lifecycle = lifecycle
	instanceService := instances.NewService(repo, filesystem, portAllocator, appServiceLifecycle{service: lifecycle}, instances.WithDeviceCacheCleaner(deviceClient), instances.WithMonitorCacheCleaner(processMonitor), instances.WithLogsCleaner(logStore))

	// Resource analytics: samples running instances in the background and
	// serves usage history. Started/stopped with the other schedulers.
	resourceAnalytics, err := analytics.New(ctx, analytics.Options{DB: opts.DB.SQL, Source: analyticsSource{repo: repo, lifecycle: lifecycle}, Logger: opts.Logger})
	if err != nil {
		return httpapi.Dependencies{}, fmt.Errorf("initialize analytics: %w", err)
	}

	notifications, err = notify.New(ctx, notify.Options{DB: opts.DB.SQL, Instances: repo, Devices: deviceClient, Logger: opts.Logger, RunningPID: func(ctx context.Context, id int64) (int, bool) {
		status, err := lifecycle.Status(ctx, id)
		if err != nil || status.Status != "running" || status.PID == nil {
			return 0, false
		}
		return *status.PID, true
	}})
	if err != nil {
		return httpapi.Dependencies{}, fmt.Errorf("initialize notifications: %w", err)
	}

	maintenanceSettings, err := maintenance.NewStore(ctx, opts.DB.SQL, opts.Logger)
	if err != nil {
		return httpapi.Dependencies{}, err
	}

	// Build the auto-update scheduler service. It is wired into deps.AutoUpdate
	// so the HTTP /api/system/auto-update/* routes surface real status, and
	// started/stopped by the lifecycle orchestrator (buildDefaultSchedulers).
	autoupdate := scheduler.NewAutoUpdate(scheduler.AutoUpdateOptions{
		Versions:  versionServiceAdapter{service: versionService},
		Installer: versionInstaller,
		Lister:    repo,
		Restarter: lifecycleRestarterAdapter{service: lifecycle},
		Logger:    opts.Logger,
		Enabled:   func() bool { return maintenanceSettings.Settings().AutoUpdateEnabled },
	})

	// Opt-in observability collector. Disabled by default; the /metrics
	// endpoint is only registered when MetricsEnabled is true.
	metrics := observability.NewMetrics(opts.MetricsEnabled)

	// Magic admin link service + HTTP/WebSocket proxy. The proxy routes
	// (/app/{key}/*) are outside the manager's Basic Auth middleware and
	// handle their own authentication via magic admin cookies and
	// instance-level Basic Auth injection. The admin link issuer mints
	// short-lived tokens that let a user open an instance's admin UI
	// without a browser Basic Auth prompt.
	userService, err := users.NewService(ctx, opts.DB.SQL, users.Options{SeedUsername: opts.AdminUsername, SeedPassword: opts.AdminPassword, Logger: opts.Logger})
	if err != nil {
		return httpapi.Dependencies{}, fmt.Errorf("initialize users: %w", err)
	}
	if err := userService.PruneExpiredSessions(ctx); err != nil && opts.Logger != nil {
		opts.Logger.Warn("failed to prune expired sessions", "err", err)
	}
	linkSecret := opts.AdminLinkSecret
	if linkSecret == "" {
		if linkSecret, err = userService.MagicLinkSecret(ctx); err != nil {
			return httpapi.Dependencies{}, fmt.Errorf("load magic link secret: %w", err)
		}
	}
	magicAuth := auth.NewMagicAuthServiceWithSecret(linkSecret)
	targetResolver := proxy.NewTargetResolver(repo)

	return httpapi.Dependencies{
		Logger:              opts.Logger,
		StaticFS:            staticassets.FS(),
		Instances:           instanceService,
		InstanceLifecycle:   appHTTPLifecycle{service: lifecycle},
		DeviceClient:        deviceClient,
		ConnectionTester:    instances.NewConnectionTester(instances.ConnectionTesterOptions{}),
		AdminLinkIssuer:     httpapi.NewMagicAdminLinkIssuer(magicAuth),
		InstanceLogs:        logStore,
		Analytics:           resourceAnalytics,
		System:              system.NewSystemService(repo, opts.DataDir, buildinfo.Version),
		PortAllocator:       portAllocator,
		PortChecker:         appPortChecker{},
		AutoUpdate:          autoupdate,
		Versions:            versionServiceAdapter{service: versionService},
		VersionInstaller:    versionInstaller,
		InstanceDirResolver: filesystem,
		Metrics:             metrics,
		Users:               userService,
		TrustedProxies:      opts.TrustedProxies,
		Maintenance:         maintenanceSettings,
		Notifications:       notifications,
		HTTPProxy:           proxy.NewHTTPProxy(targetResolver, magicAuth, nil),
		WSBridge:            proxy.NewWSBridge(targetResolver, magicAuth, proxy.NewRegistry()),
		MagicAuth:           magicAuth,
		InstanceLookup:      repo,
	}, nil
}

// versionsInUse lists the versions that instances run now or would start
// with: a pinned version, or the installed one "latest" resolves to.
func versionsInUse(repo instances.Repository, service *versions.Service, lifecycle *instances.LifecycleService) func(context.Context) ([]string, error) {
	return func(ctx context.Context) ([]string, error) {
		items, err := repo.List(ctx)
		if err != nil {
			return nil, err
		}
		used := lifecycle.RunningVersions()
		for _, item := range items {
			version := item.GOWAVersion
			if version == "" || version == "latest" {
				version = service.ResolveLatestInstalled()
			}
			used = append(used, version)
		}
		return used, nil
	}
}

// startupInstallWanted reports whether to install the latest GOWA at startup.
// With auto-update turned off that would be an update by the back door, so
// then only a first version is installed.
func startupInstallWanted(deps httpapi.Dependencies) bool {
	if deps.Maintenance == nil || deps.Maintenance.Settings().AutoUpdateEnabled || deps.Versions == nil {
		return true
	}
	installed, err := deps.Versions.GetInstalledVersions()
	return err == nil && len(installed) == 0
}

func installStartupVersion(ctx context.Context, deps httpapi.Dependencies, logger *slog.Logger) {
	if deps.VersionInstaller == nil {
		return
	}
	result, err := deps.VersionInstaller.Install(ctx, "latest")
	if err != nil {
		logger.Warn("failed to install latest GOWA version at startup; continuing without blocking", "err", err)
		return
	}
	logger.Info("latest GOWA version installed", "version", result.Version, "alreadyInstalled", result.AlreadyInstalled)
}

func dbFromCloser(closer Closer) (*database.DB, bool) {
	if db, ok := closer.(*database.DB); ok {
		return db, true
	}
	if handle, ok := closer.(DBHandle); ok {
		return handle.SQLDB(), true
	}
	return nil, false
}

type appHTTPLifecycle struct{ service *instances.LifecycleService }

func (a appHTTPLifecycle) Start(ctx context.Context, id int64) (httpapi.InstanceStatus, error) {
	return toHTTPInstanceStatus(a.service.Start(ctx, id))
}

func (a appHTTPLifecycle) Stop(ctx context.Context, id int64) (httpapi.InstanceStatus, error) {
	return toHTTPInstanceStatus(a.service.Stop(ctx, id))
}

func (a appHTTPLifecycle) Kill(ctx context.Context, id int64) (httpapi.InstanceStatus, error) {
	return toHTTPInstanceStatus(a.service.Kill(ctx, id))
}

func (a appHTTPLifecycle) Restart(ctx context.Context, id int64) (httpapi.InstanceStatus, error) {
	return toHTTPInstanceStatus(a.service.Restart(ctx, id))
}

func (a appHTTPLifecycle) Status(ctx context.Context, id int64) (httpapi.InstanceStatus, error) {
	return toHTTPInstanceStatus(a.service.Status(ctx, id))
}

func (a appHTTPLifecycle) BeginShutdown() { a.service.BeginShutdown() }

func (a appHTTPLifecycle) Shutdown(ctx context.Context) error { return a.service.Shutdown(ctx) }

type appServiceLifecycle struct{ service *instances.LifecycleService }

type appLifecycleCallbacks struct {
	repo      instances.Repository
	cache     instances.DeviceCacheCleaner
	monitor   instances.ProcessMonitor
	lifecycle *instances.LifecycleService
}

func (a *appLifecycleCallbacks) service() *instances.LifecycleService {
	if a.lifecycle != nil {
		return a.lifecycle
	}
	return instances.NewLifecycleService(instances.LifecycleOptions{Repository: a.repo, DeviceCache: a.cache, Monitor: a.monitor})
}

func (a *appLifecycleCallbacks) PersistSupervisorStatus(ctx context.Context, snapshot supervisor.ProcessSnapshot) error {
	return a.service().PersistSupervisorStatus(ctx, snapshot)
}

func (a *appLifecycleCallbacks) PersistSupervisorExit(snapshot supervisor.ProcessSnapshot) {
	a.service().PersistSupervisorExit(snapshot)
}

func (a appServiceLifecycle) Hold(ctx context.Context, id int64) (func(), error) {
	return a.service.Hold(ctx, id)
}

func (a appServiceLifecycle) Status(ctx context.Context, id int64) (instances.Status, error) {
	status, err := a.service.Status(ctx, id)
	return instances.Status{State: status.Status}, err
}

func toHTTPInstanceStatus(status instances.LifecycleStatus, err error) (httpapi.InstanceStatus, error) {
	return httpapi.InstanceStatus{ID: status.ID, Name: status.Name, Status: status.Status, Port: status.Port, PID: status.PID, Uptime: status.Uptime, ErrorMessage: status.ErrorMessage, Resources: status.Resources, RunningVersion: status.RunningVersion}, err
}

type appPortChecker struct{}

func (appPortChecker) IsPortAvailable(port int) bool { return system.IsPortAvailable(port) }

type appVersionResolver struct{ service *versions.Service }

func (a appVersionResolver) ResolveVersionPath(_ context.Context, version string) (string, error) {
	return a.service.GetVersionBinaryPathSafe(version)
}

type versionServiceAdapter struct{ service *versions.Service }

func (a versionServiceAdapter) GetInstalledVersions() ([]versions.VersionInfo, error) {
	return a.service.GetInstalledVersions()
}

func (a versionServiceAdapter) GetAvailableVersions(ctx context.Context, limit int) ([]versions.VersionInfo, error) {
	return a.service.GetAvailableVersions(ctx, limit)
}

func (a versionServiceAdapter) IsVersionAvailable(ctx context.Context, version string) (bool, error) {
	return a.service.IsVersionAvailable(ctx, version)
}

func (a versionServiceAdapter) GetVersionBinaryPath(version string) string {
	return a.service.GetVersionBinaryPath(version)
}

func (a versionServiceAdapter) GetVersionsSize() (map[string]int64, error) {
	return a.service.GetVersionsSize()
}

func (a versionServiceAdapter) RemoveVersion(ctx context.Context, version string) error {
	return a.service.RemoveVersion(ctx, version)
}

func (a versionServiceAdapter) Cleanup(ctx context.Context, keepCount int) ([]string, error) {
	return a.service.Cleanup(ctx, keepCount)
}

// lifecycleRestarterAdapter adapts instances.LifecycleService.Restart, which
// returns (LifecycleStatus, error), to the scheduler.InstanceRestarter
// interface that returns only error.
type lifecycleRestarterAdapter struct{ service *instances.LifecycleService }

func (a lifecycleRestarterAdapter) Restart(ctx context.Context, id int64) error {
	_, err := a.service.Restart(ctx, id)
	return err
}

// noopSchedulers is a no-op Schedulers used when scheduler construction fails
// or when deps lack the required interfaces (degraded builds).
type noopSchedulers struct{}

func (noopSchedulers) Start(context.Context) error { return nil }
func (noopSchedulers) Stop()                       {}

// defaultSchedulers wires the cleanup runner and auto-update service from the
// HTTP dependencies. It is returned by buildDefaultSchedulers and started
// after reconciliation completes.
type defaultSchedulers struct {
	cleanupRunner *scheduler.Runner
	autoUpdate    *scheduler.AutoUpdate
	analytics     *analytics.Service
	notifications *notify.Service
	interval      time.Duration
	startCtx      context.Context
	mu            sync.Mutex
	started       bool
}

func (d *defaultSchedulers) Start(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.started {
		return nil
	}
	d.startCtx = ctx
	d.cleanupRunner.Start(ctx)
	if d.autoUpdate != nil {
		d.autoUpdate.Start(ctx, d.interval)
	}
	if d.analytics != nil {
		d.analytics.Start(ctx)
	}
	if d.notifications != nil {
		d.notifications.Start(ctx)
	}
	d.started = true
	return nil
}

func (d *defaultSchedulers) Stop() {
	d.mu.Lock()
	started := d.started
	d.mu.Unlock()
	if !started {
		return
	}
	d.cleanupRunner.Stop()
	if d.autoUpdate != nil {
		d.autoUpdate.Stop()
	}
	if d.analytics != nil {
		d.analytics.Stop()
	}
	if d.notifications != nil {
		d.notifications.Stop()
	}
}

// buildDefaultSchedulers returns a BuildSchedulers func that constructs the
// cleanup runner (daily midnight UTC) and auto-update service from the wired
// dependencies. If deps.AutoUpdate is already a *scheduler.AutoUpdate (set by
// buildHTTPDeps), it is reused so the HTTP routes and the scheduler share the
// same instance. Otherwise a new one is built from the deps interfaces. When
// the deps lack the required interfaces, a noopSchedulers is returned.
func buildDefaultSchedulers(interval time.Duration) func(context.Context, httpapi.Dependencies) (Schedulers, error) {
	if interval <= 0 {
		interval = time.Hour // default: 1 hour, matching legacy AutoUpdater.start(60*60*1000)
	}
	return func(ctx context.Context, deps httpapi.Dependencies) (Schedulers, error) {
		if deps.Instances == nil {
			return noopSchedulers{}, nil
		}
		lister := depsLister{svc: deps.Instances}

		// Cleanup runner: daily midnight UTC.
		var cleanupJob scheduler.Job
		if deps.Instances != nil {
			// Prefer the real filesystem resolver wired by buildHTTPDeps;
			// fall back to a nil-safe resolver only when deps don't
			// expose one (degraded builds).
			resolver := scheduler.DirResolver(nilResolver{})
			if deps.InstanceDirResolver != nil {
				resolver = depsDirResolver{svc: deps.InstanceDirResolver}
			}
			var policy func() (bool, time.Duration)
			if deps.Maintenance != nil {
				policy = func() (bool, time.Duration) {
					settings := deps.Maintenance.Settings()
					return settings.MediaCleanupEnabled, time.Duration(settings.MediaRetentionDays) * 24 * time.Hour
				}
			}
			cleanup := scheduler.NewCleanup(scheduler.CleanupOptions{
				Lister:   lister,
				Resolver: resolver,
				Logger:   deps.Logger,
				Policy:   policy,
			})
			cleanupJob = func(ctx context.Context) error {
				_, err := cleanup.Run(ctx)
				return err
			}
		}
		cleanupRunner := scheduler.NewRunner(scheduler.RunnerOptions{
			Job:      cleanupJob,
			Schedule: scheduler.DailyMidnightUTC,
			Logger:   deps.Logger,
		})

		// Auto-update: reuse the one wired in deps.AutoUpdate if possible.
		var autoUpdate *scheduler.AutoUpdate
		if au, ok := deps.AutoUpdate.(*scheduler.AutoUpdate); ok {
			autoUpdate = au
		} else if deps.Versions != nil && deps.VersionInstaller != nil && deps.InstanceLifecycle != nil {
			autoUpdate = scheduler.NewAutoUpdate(scheduler.AutoUpdateOptions{
				Versions:  depsVersionLister{svc: deps.Versions},
				Installer: depsInstaller{svc: deps.VersionInstaller},
				Lister:    lister,
				Restarter: depsRestarter{svc: deps.InstanceLifecycle},
				Logger:    deps.Logger,
			})
		}

		resourceAnalytics, _ := deps.Analytics.(*analytics.Service)
		notifications, _ := deps.Notifications.(*notify.Service)

		return &defaultSchedulers{
			cleanupRunner: cleanupRunner,
			autoUpdate:    autoUpdate,
			analytics:     resourceAnalytics,
			notifications: notifications,
			interval:      interval,
		}, nil
	}
}

// nilResolver is a DirResolver that always returns an error, used when the
// httpapi deps do not expose a filesystem resolver. The cleanup job logs the
// error per instance and continues (no-op).
type nilResolver struct{}

func (nilResolver) InstanceDir(id int64) (string, error) {
	return "", fmt.Errorf("no directory resolver available")
}

// depsDirResolver adapts httpapi.InstanceDirResolver to scheduler.DirResolver.
type depsDirResolver struct{ svc httpapi.InstanceDirResolver }

func (d depsDirResolver) InstanceDir(id int64) (string, error) {
	return d.svc.InstanceDir(id)
}

// depsVersionLister adapts httpapi.VersionService to scheduler.VersionLister.
type depsVersionLister struct{ svc httpapi.VersionService }

func (d depsVersionLister) GetAvailableVersions(ctx context.Context, limit int) ([]versions.VersionInfo, error) {
	return d.svc.GetAvailableVersions(ctx, limit)
}

// depsInstaller adapts httpapi.VersionInstaller to scheduler.VersionInstaller.
type depsInstaller struct{ svc httpapi.VersionInstaller }

func (d depsInstaller) Install(ctx context.Context, version string) (versions.InstallResult, error) {
	return d.svc.Install(ctx, version)
}

// depsRestarter adapts httpapi.InstanceLifecycle to scheduler.InstanceRestarter.
type depsRestarter struct{ svc httpapi.InstanceLifecycle }

func (d depsRestarter) Restart(ctx context.Context, id int64) error {
	_, err := d.svc.Restart(ctx, id)
	return err
}

// extractRuntimeConnections attempts to extract a RuntimeConnections closer
// from the deps. The device client and process monitor both expose cleanup
// methods, but the httpapi deps interfaces do not expose a generic Close. In
// the current wiring this returns false (no-op), documented as such. When a
// future deps field exposes a closeable runtime connection, wire it here.
func extractRuntimeConnections(deps httpapi.Dependencies) (RuntimeConnections, bool) {
	_ = deps
	return nil, false
}

func SignalContext(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	return ctx, stop
}

func listenFirstAvailable(listen func(network, address string) (net.Listener, error), host string, startPort int) (net.Listener, error) {
	if host == "" {
		host = "127.0.0.1"
	}
	if startPort == 0 {
		return listen("tcp", host+":0")
	}
	var lastErr error
	for port := startPort; port < startPort+100 && port <= 65535; port++ {
		ln, err := listen("tcp", fmt.Sprintf("%s:%d", host, port))
		if err == nil {
			return ln, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("no available port found from %d through %d: %w", startPort, startPort+99, lastErr)
}

// depsLister adapts httpapi.InstanceService to the reconciler's InstanceLister.
type depsLister struct{ svc httpapi.InstanceService }

func (d depsLister) List(ctx context.Context) ([]instances.Instance, error) {
	return d.svc.List(ctx)
}

// depsStarter adapts httpapi.InstanceLifecycle to the reconciler's
// InstanceStarter. A non-nil error from Start indicates the instance could
// not be restarted; the underlying LifecycleService persists a "failed"
// status in that case.
type depsStarter struct{ svc httpapi.InstanceLifecycle }

func (d depsStarter) Start(ctx context.Context, id int64) error {
	_, err := d.svc.Start(ctx, id)
	return err
}

// runReconciliation builds and runs the startup reconciler from the wired
// dependencies. When instance management dependencies are absent (e.g. a
// degraded build), it returns immediately; the caller is responsible for
// flipping readiness after schedulers start.
func runReconciliation(ctx context.Context, deps httpapi.Dependencies, logger *slog.Logger, concurrency int, readiness *httpapi.AtomicReadiness) {
	if deps.Instances == nil || deps.InstanceLifecycle == nil {
		// Degraded build: no instance management. The caller (reconcile
		// goroutine) flips readiness after schedulers start, so we do
		// NOT flip it here — readiness may be nil in that path.
		return
	}
	var onFailed func(int64)
	if notifications, ok := deps.Notifications.(*notify.Service); ok {
		onFailed = func(id int64) { notifications.InstanceCrashed(id, false) }
	}
	r := NewReconciler(ReconcilerOptions{
		OnFailed:    onFailed,
		Lister:      depsLister{svc: deps.Instances},
		Starter:     depsStarter{svc: deps.InstanceLifecycle},
		Logger:      logger,
		Concurrency: concurrency,
		Readiness:   readiness,
	})
	if err := r.Reconcile(ctx); err != nil {
		logger.Error("startup reconciliation completed with error", "error", err)
	}
}

// ResetPassword sets a new password for username in the data directory's
// database and revokes all of the user's sessions. When password is
// empty a random one is generated. It returns the password that was set.
func ResetPassword(ctx context.Context, dataDir, username, password string) (string, error) {
	if password == "" {
		password = users.RandomPassword()
	}
	db, err := database.Open(ctx, dataDir)
	if err != nil {
		return "", err
	}
	defer db.Close()
	svc, err := users.NewService(ctx, db.SQL, users.Options{})
	if err != nil {
		return "", err
	}
	if _, err := svc.ResetPasswordByUsername(ctx, username, password); err != nil {
		if errors.Is(err, users.ErrNotFound) {
			return "", fmt.Errorf("user %q not found", username)
		}
		return "", err
	}
	return password, nil
}

// analyticsSource reports the resource usage of every running instance to
// the analytics collector, using the same lifecycle status the UI polls.
type analyticsSource struct {
	repo      instances.Repository
	lifecycle *instances.LifecycleService
}

func (a analyticsSource) Samples(ctx context.Context) ([]analytics.InstanceSample, error) {
	items, err := a.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	samples := make([]analytics.InstanceSample, 0, len(items))
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return samples, err
		}
		status, err := a.lifecycle.Status(ctx, item.ID)
		if err != nil || status.Resources == nil {
			continue
		}
		res := status.Resources
		samples = append(samples, analytics.InstanceSample{InstanceID: item.ID, CPUPercent: res.CPUPercent, MemoryMB: res.MemoryMB, DiskMB: res.DiskMB})
	}
	return samples, nil
}
