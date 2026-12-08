package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/dop251/goja"
)

// DefaultTimeout is the per-call plugin timeout.
const DefaultTimeout = 30 * time.Second

// MaxResponseBytes is the http.fetch response size limit.
const MaxResponseBytes = 10 << 20

// Runtime executes plugin functions. A fresh goja.Runtime is created for
// every call. See docs/spec/03-plugins.md § Runtime.
type Runtime struct {
	Timeout    time.Duration
	HTTPClient *http.Client
	Log        *slog.Logger

	cachesMu sync.Mutex
	caches   map[string]*instanceCache // by instance ID

	locksMu sync.Mutex
	locks   map[string]*sync.Mutex // per-instance call serialization
}

// NewRuntime creates a Runtime.
func NewRuntime(log *slog.Logger) *Runtime {
	return &Runtime{
		Timeout:    DefaultTimeout,
		HTTPClient: &http.Client{},
		Log:        log,
		caches:     map[string]*instanceCache{},
		locks:      map[string]*sync.Mutex{},
	}
}

// CallRequest describes one plugin function call.
type CallRequest struct {
	Plugin     *LoadedPlugin
	InstanceID string
	Function   string            // "fetch", "apply", "read", "send", "test"
	Config     map[string]any    // secrets removed
	Secrets    map[string]string // for secrets.get
	Args       any               // JSON-serializable
	Optional   bool              // if true and the function is missing, return (nil, false, nil)
}

// Call runs a plugin function and returns its exported result.
// found is false only when req.Optional and the function does not exist.
func (rt *Runtime) Call(ctx context.Context, req CallRequest) (result any, found bool, err error) {
	lock := rt.instanceLock(req.InstanceID)
	lock.Lock()
	defer lock.Unlock()

	vm := goja.New()
	vm.SetFieldNameMapper(goja.TagFieldNameMapper("json", true))

	timeout := rt.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	timer := time.AfterFunc(timeout, func() { vm.Interrupt("timeout") })
	defer timer.Stop()

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("plugin %s panicked: %v", req.Plugin.Name, r)
		}
	}()

	// TODO(M3):
	//  1. installHostAPI(vm, hostEnv{ctx: callCtx, ...}) (hostapi.go)
	//  2. vm.RunProgram(req.Plugin.Program); read module.exports
	//  3. look up req.Function; missing → (nil, false, nil) if Optional, else error
	//  4. convert Config/Args via JSON round trip to map[string]any; call
	//  5. reject thenables ("async functions are not supported")
	//  6. on *goja.InterruptedError → fmt.Errorf("plugin call timed out after %s", timeout)
	//  7. return value.Export()
	_ = callCtx
	return nil, false, fmt.Errorf("plugin: Runtime.Call not implemented")
}

// ClearCache drops the in-memory cache of every instance of a plugin.
// Called by the registry after a successful reload.
func (rt *Runtime) ClearCache(instanceIDs []string) {
	rt.cachesMu.Lock()
	defer rt.cachesMu.Unlock()
	for _, id := range instanceIDs {
		delete(rt.caches, id)
	}
}

func (rt *Runtime) instanceLock(id string) *sync.Mutex {
	rt.locksMu.Lock()
	defer rt.locksMu.Unlock()
	l, ok := rt.locks[id]
	if !ok {
		l = &sync.Mutex{}
		rt.locks[id] = l
	}
	return l
}

// instanceCache backs cache.get/cache.set for one instance.
type instanceCache struct {
	mu      sync.Mutex
	entries map[string]cacheEntry
}

type cacheEntry struct {
	value   json.RawMessage
	expires time.Time
}
