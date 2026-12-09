package plugin

import (
	"context"
	"encoding/json"
	"errors"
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
	if log == nil {
		log = slog.Default()
	}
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
	Plugin      *LoadedPlugin
	InstanceID  string
	Function    string            // "fetch", "apply", "read", "send", "test"
	Config      map[string]any    // secrets removed
	Secrets     map[string]string // for secrets.get
	Args        any               // JSON-serializable
	Optional    bool              // if true and the function is missing, return (nil, false, nil)
	AccessToken func(ctx context.Context, force bool) (string, error)
}

// Call runs a plugin function and returns its exported result.
// found is false only when req.Optional and the function does not exist.
func (rt *Runtime) Call(ctx context.Context, req CallRequest) (result any, found bool, err error) {
	if req.Plugin == nil || !req.Plugin.Usable() {
		return nil, false, fmt.Errorf("plugin %q is not loaded", pluginName(req.Plugin))
	}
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
			result = nil
			found = false
			err = fmt.Errorf("plugin %s panicked: %v", req.Plugin.Name, r)
		}
	}()

	env := hostEnv{
		ctx:         callCtx,
		pluginName:  req.Plugin.Name,
		instanceID:  req.InstanceID,
		secrets:     req.Secrets,
		cache:       rt.cacheFor(req.InstanceID),
		rt:          rt,
		log:         rt.Log,
		accessToken: req.AccessToken,
	}
	if err := installHostAPI(vm, env); err != nil {
		return nil, false, err
	}
	if _, err := vm.RunProgram(req.Plugin.Program); err != nil {
		return nil, false, callError(err, timeout)
	}

	exportsVal := vm.Get("module").ToObject(vm).Get("exports")
	if exportsVal == nil || goja.IsUndefined(exportsVal) || goja.IsNull(exportsVal) {
		return nil, false, fmt.Errorf("plugin %s did not export anything", req.Plugin.Name)
	}
	fnVal := exportsVal.ToObject(vm).Get(req.Function)
	if fnVal == nil || goja.IsUndefined(fnVal) || goja.IsNull(fnVal) {
		if req.Optional {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("plugin %s does not export %s", req.Plugin.Name, req.Function)
	}
	fn, ok := goja.AssertFunction(fnVal)
	if !ok {
		return nil, false, fmt.Errorf("plugin %s: %s is not a function", req.Plugin.Name, req.Function)
	}

	args := make([]goja.Value, 0, 2)
	args = append(args, vm.ToValue(toPlain(req.Config)))
	args = append(args, vm.ToValue(toPlain(req.Args)))

	res, err := fn(goja.Undefined(), args...)
	if err != nil {
		return nil, false, callError(err, timeout)
	}
	if res != nil && !goja.IsUndefined(res) && !goja.IsNull(res) {
		if obj, ok := res.(*goja.Object); ok {
			if _, ok := goja.AssertFunction(obj.Get("then")); ok {
				return nil, false, errors.New("async functions are not supported")
			}
		}
	}
	if res == nil || goja.IsUndefined(res) {
		return nil, true, nil
	}
	return res.Export(), true, nil
}

func pluginName(p *LoadedPlugin) string {
	if p == nil {
		return ""
	}
	return p.Name
}

func callError(err error, timeout time.Duration) error {
	var interrupted *goja.InterruptedError
	if errors.As(err, &interrupted) {
		return fmt.Errorf("plugin call timed out after %s", timeout)
	}
	return err
}

// toPlain JSON round-trips a value so the JS side sees plain objects.
func toPlain(v any) any {
	if v == nil {
		return map[string]any{}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return map[string]any{}
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return map[string]any{}
	}
	return out
}

// ClearAllCaches drops all in-memory plugin caches.
func (rt *Runtime) ClearAllCaches() {
	rt.cachesMu.Lock()
	defer rt.cachesMu.Unlock()
	rt.caches = map[string]*instanceCache{}
}

// ClearCache drops the in-memory cache of every instance of a plugin.
// Called by the app after a successful reload.
func (rt *Runtime) ClearCache(instanceIDs []string) {
	rt.cachesMu.Lock()
	defer rt.cachesMu.Unlock()
	for _, id := range instanceIDs {
		delete(rt.caches, id)
	}
}

func (rt *Runtime) cacheFor(instanceID string) *instanceCache {
	rt.cachesMu.Lock()
	defer rt.cachesMu.Unlock()
	if rt.caches == nil {
		rt.caches = map[string]*instanceCache{}
	}
	c, ok := rt.caches[instanceID]
	if !ok {
		c = &instanceCache{entries: map[string]cacheEntry{}}
		rt.caches[instanceID] = c
	}
	return c
}

func (rt *Runtime) instanceLock(id string) *sync.Mutex {
	rt.locksMu.Lock()
	defer rt.locksMu.Unlock()
	if rt.locks == nil {
		rt.locks = map[string]*sync.Mutex{}
	}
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

func (c *instanceCache) get(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if !e.expires.IsZero() && time.Now().After(e.expires) {
		delete(c.entries, key)
		return nil, false
	}
	var v any
	if err := json.Unmarshal(e.value, &v); err != nil {
		return nil, false
	}
	return v, true
}

func (c *instanceCache) set(key string, value any, ttl time.Duration) {
	raw, err := json.Marshal(value)
	if err != nil {
		return
	}
	e := cacheEntry{value: raw}
	if ttl > 0 {
		e.expires = time.Now().Add(ttl)
	}
	c.mu.Lock()
	c.entries[key] = e
	c.mu.Unlock()
}
