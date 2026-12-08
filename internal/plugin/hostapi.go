package plugin

import (
	"context"
	"log/slog"

	"github.com/dop251/goja"
)

// hostEnv is everything the host API needs for one call.
type hostEnv struct {
	ctx        context.Context
	loading    bool // manifest loading: http/secrets/cache throw "not available while loading"
	pluginName string
	instanceID string
	secrets    map[string]string
	cache      *instanceCache
	rt         *Runtime
	log        *slog.Logger
}

// installHostAPI defines module/exports, console, log, http, secrets and
// cache globals on vm. See docs/spec/03-plugins.md § Host API.
func installHostAPI(vm *goja.Runtime, env hostEnv) error {
	module := vm.NewObject()
	exports := vm.NewObject()
	if err := module.Set("exports", exports); err != nil {
		return err
	}
	if err := vm.Set("module", module); err != nil {
		return err
	}
	if err := vm.Set("exports", exports); err != nil {
		return err
	}

	// TODO(M3): console.log/info/warn/error and log.info/warn/error → slog
	// TODO(M3): http.fetch(req) → synchronous request with env.ctx; limit
	//           MaxResponseBytes; returns {status, headers, body}; http/https only
	// TODO(M3): secrets.get(name) → env.secrets[name] or null
	// TODO(M3): cache.get(key) / cache.set(key, value, ttl_seconds)
	// In loading mode, http.fetch, secrets.get and cache.* must throw
	// "not available while loading".
	return nil
}
