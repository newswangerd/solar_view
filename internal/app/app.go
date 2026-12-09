// Package app wires every component together and runs them.
// See docs/spec/01-runtime.md § Startup sequence.
package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"solarview/internal/alert"
	"solarview/internal/api"
	"solarview/internal/auth"
	"solarview/internal/baseload"
	"solarview/internal/calibration"
	"solarview/internal/config"
	"solarview/internal/control"
	"solarview/internal/forecast"
	"solarview/internal/ingest"
	"solarview/internal/plugin"
	"solarview/internal/secrets"
	"solarview/internal/store"
	"solarview/plugins"
	"solarview/web"
)

// ShutdownTimeout bounds HTTP shutdown and background goroutine exit.
const ShutdownTimeout = 10 * time.Second

// Run starts Solar View and blocks until ctx is cancelled.
func Run(ctx context.Context, cfg config.Config, version string, log *slog.Logger) error {
	// 1. Directories
	for _, dir := range []string{cfg.DataDir, cfg.PluginDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("creating %s: %w", dir, err)
		}
	}

	// 2. Secret key
	key, created, err := secrets.LoadOrCreateKey(cfg.KeyPath())
	if err != nil {
		return fmt.Errorf("loading secret key: %w", err)
	}
	box, err := secrets.NewBox(key)
	if err != nil {
		return err
	}

	// 3. Store
	st, err := store.Open(ctx, cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()
	if created {
		instances, err := st.ListPluginInstances(ctx, "")
		if err != nil {
			return err
		}
		for _, inst := range instances {
			if strings.Contains(string(inst.Config), `"$enc"`) {
				_ = os.Remove(cfg.KeyPath()) // it was just generated; keep the error repeatable
				return fmt.Errorf("secret key %s is missing but the database has encrypted plugin secrets; "+
					"restore the key instead of generating a new one", cfg.KeyPath())
			}
		}
		log.Info("created new secret key", "path", cfg.KeyPath())
	}

	// 4. Bundled plugins
	bundled, err := plugin.InstallBundled(plugins.FS, cfg.PluginDir, cfg.BackupDir(), log)
	if err != nil {
		return err
	}

	// 5-6. Registry, runtime, host
	registry := plugin.NewRegistry(cfg.PluginDir, bundled, log)
	runtime := plugin.NewRuntime(log)
	registry.Runtime = runtime
	host := &plugin.Host{Registry: registry, Runtime: runtime, Store: st, Box: box, Log: log, Now: time.Now}
	oauth := plugin.NewOAuth(registry, st, box, log)
	host.OAuth = oauth
	registry.LoadAll(ctx)
	reconciled := map[string]bool{}
	for _, p := range registry.List() {
		reconciled[p.Name] = true
		if err := plugin.Reconcile(ctx, host, p.Name); err != nil {
			log.Error("reconciling plugin instances", "plugin", p.Name, "err", err)
		}
	}
	if instances, err := st.ListPluginInstances(ctx, ""); err == nil {
		for _, inst := range instances {
			if reconciled[inst.PluginName] {
				continue
			}
			reconciled[inst.PluginName] = true
			if err := plugin.Reconcile(ctx, host, inst.PluginName); err != nil {
				log.Error("reconciling plugin instances", "plugin", inst.PluginName, "err", err)
			}
		}
	}

	// 7. Watcher
	watcher, err := plugin.NewWatcher(registry, log)
	if err != nil {
		return fmt.Errorf("starting plugin watcher: %w", err)
	}

	// 8. Components
	alerts := alert.NewManager(st, host, log)
	host.Alerts = alerts
	ctrl := &control.Controller{Store: st, Host: host, Log: log, Now: time.Now}
	runner := forecast.NewRunner(st, baseload.NewCache(st), alerts, ctrl, log)
	ctrl.Runner = runner
	scheduler := &ingest.Scheduler{Store: st, Host: host, Runner: runner, Controllers: ctrl, Log: log, Now: time.Now}
	maint := &ingest.Maintenance{
		Store: st, Alerts: alerts, Log: log, Now: time.Now,
		Calibrator: &calibration.Calibrator{Store: st, Log: log, Now: time.Now},
	}
	scheduler.Calibrator = maint.Calibrator
	registry.OnChange = func(name string) {
		if instances, err := st.ListPluginInstances(ctx, ""); err == nil {
			ids := make([]string, 0, len(instances))
			for _, inst := range instances {
				if inst.PluginName == name {
					ids = append(ids, inst.ID)
				}
			}
			runtime.ClearCache(ids)
		}
		if err := plugin.Reconcile(ctx, host, name); err != nil {
			log.Error("reconciling plugin instances", "plugin", name, "err", err)
		}
		scheduler.Reload()
	}

	var ui fs.FS = web.Dist()
	if cfg.Dev {
		ui = os.DirFS("web/dist")
	}
	srv := &api.Server{
		Version: version, Store: st, Auth: auth.New(st), Box: box, Registry: registry,
		Host: host, Runner: runner, Scheduler: scheduler, Alerts: alerts, Controller: ctrl,
		OAuth: oauth,
		UI:    ui, Log: log,
	}
	alerts.BaseURL = srv.BaseURL

	// 9. Background goroutines
	bgCtx, cancelBG := context.WithCancel(ctx)
	var wg sync.WaitGroup
	start := func(fn func(context.Context)) {
		wg.Add(1)
		go func() { defer wg.Done(); fn(bgCtx) }()
	}
	start(func(c context.Context) {
		if err := watcher.Run(c); err != nil {
			log.Error("plugin watcher stopped", "err", err)
		}
	})
	start(runner.Start)
	start(alerts.RunWorker)
	start(maint.Run)
	scheduler.Start(bgCtx)

	// 10. Initial forecasts
	if plants, err := st.ListPlants(ctx); err == nil {
		for _, p := range plants {
			runner.Trigger(p.ID)
		}
	}

	// 11. HTTP server
	httpSrv := &http.Server{Addr: cfg.Listen, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	serveErr := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.Listen, "version", version)
		serveErr <- httpSrv.ListenAndServe()
	}()

	var runErr error
	select {
	case <-ctx.Done():
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			runErr = fmt.Errorf("http server: %w", err)
		}
	}

	// Shutdown
	shutdownCtx, cancel := context.WithTimeout(context.Background(), ShutdownTimeout)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	scheduler.Stop()
	cancelBG()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-shutdownCtx.Done():
		log.Warn("background goroutines did not stop in time")
	}
	return runErr
}
