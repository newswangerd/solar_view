package plugin

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// DebounceDelay is how long the watcher waits after the last event for a plugin.
const DebounceDelay = 500 * time.Millisecond

// Watcher reloads plugins when files in the plugin directory change.
// See docs/spec/03-plugins.md § Watcher.
type Watcher struct {
	Registry *Registry
	Log      *slog.Logger

	fsw *fsnotify.Watcher

	mu     sync.Mutex
	timers map[string]*time.Timer
}

// NewWatcher creates a Watcher. Call Run to start it.
func NewWatcher(reg *Registry, log *slog.Logger) (*Watcher, error) {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	// Add the plugin directory now so changes made immediately after startup
	// are not missed. Run adds it again (harmless) and watches subdirectories.
	_ = fsw.Add(reg.Dir)
	return &Watcher{Registry: reg, Log: log, fsw: fsw, timers: map[string]*time.Timer{}}, nil
}

// Run watches until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) error {
	defer w.fsw.Close()
	if err := w.fsw.Add(w.Registry.Dir); err != nil {
		return err
	}
	entries, err := os.ReadDir(w.Registry.Dir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				_ = w.fsw.Add(filepath.Join(w.Registry.Dir, e.Name()))
			}
		}
	}

	defer func() {
		w.mu.Lock()
		for _, t := range w.timers {
			t.Stop()
		}
		w.timers = map[string]*time.Timer{}
		w.mu.Unlock()
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-w.fsw.Events:
			if !ok {
				return nil
			}
			w.handleEvent(ev)
		case err, ok := <-w.fsw.Errors:
			if !ok {
				return nil
			}
			w.Log.Error("plugin watcher error", "err", err)
		}
	}
}

func (w *Watcher) handleEvent(ev fsnotify.Event) {
	rel, err := filepath.Rel(w.Registry.Dir, ev.Name)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return
	}
	parts := strings.Split(rel, string(filepath.Separator))
	name := parts[0]
	if strings.HasPrefix(name, ".") {
		return
	}

	if ev.Op&fsnotify.Create != 0 {
		if st, err := os.Stat(ev.Name); err == nil && st.IsDir() {
			_ = w.fsw.Add(ev.Name)
			w.schedule(name)
			return
		}
	}
	if len(parts) < 2 {
		if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
			w.schedule(name)
		}
		return // a file directly in the plugin dir, not a plugin
	}
	// Make sure the plugin directory is watched (it may have been created
	// after the watcher started).
	if len(parts) == 2 {
		_ = w.fsw.Add(filepath.Join(w.Registry.Dir, name))
	}
	w.schedule(name)
}

func (w *Watcher) schedule(name string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if t, ok := w.timers[name]; ok {
		t.Stop()
	}
	w.timers[name] = time.AfterFunc(DebounceDelay, func() {
		w.mu.Lock()
		delete(w.timers, name)
		w.mu.Unlock()
		w.reload(name)
	})
}

func (w *Watcher) reload(name string) {
	index := filepath.Join(w.Registry.Dir, name, "index.js")
	if _, err := os.Stat(index); err == nil {
		w.Registry.Load(context.Background(), name)
	} else if w.Registry.Get(name) != nil {
		w.Registry.Remove(name)
	}
}
