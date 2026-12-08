package plugin

import (
	"context"
	"log/slog"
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
}

// NewWatcher creates a Watcher. Call Run to start it.
func NewWatcher(reg *Registry, log *slog.Logger) (*Watcher, error) {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	return &Watcher{Registry: reg, Log: log, fsw: fsw}, nil
}

// Run watches until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) error {
	defer w.fsw.Close()
	// TODO(M3):
	//  - Add(Registry.Dir) and every existing subdirectory
	//  - on Create of a new directory, Add it
	//  - map each event path to a plugin name (first path element under Dir),
	//    ignore names starting with "."
	//  - debounce per name (DebounceDelay); then Load if index.js exists, else Remove
	//  - log watcher errors and continue
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-w.fsw.Events:
			if !ok {
				return nil
			}
			_ = ev
		case err, ok := <-w.fsw.Errors:
			if !ok {
				return nil
			}
			w.Log.Error("plugin watcher error", "err", err)
		}
	}
}
