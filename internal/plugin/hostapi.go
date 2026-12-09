package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dop251/goja"
)

// hostEnv is everything the host API needs for one call.
type hostEnv struct {
	ctx         context.Context
	loading     bool // manifest loading: http/secrets/cache throw "not available while loading"
	pluginName  string
	instanceID  string
	secrets     map[string]string
	cache       *instanceCache
	rt          *Runtime
	log         *slog.Logger
	accessToken func(ctx context.Context, force bool) (string, error)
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

	logFn := func(level slog.Level) func(goja.FunctionCall) goja.Value {
		return func(call goja.FunctionCall) goja.Value {
			parts := make([]string, 0, len(call.Arguments))
			for _, a := range call.Arguments {
				parts = append(parts, formatLogArg(a.Export()))
			}
			attrs := []any{"plugin", env.pluginName}
			if env.instanceID != "" {
				attrs = append(attrs, "instance_id", env.instanceID)
			}
			if env.log != nil {
				env.log.Log(env.ctx, level, strings.Join(parts, " "), attrs...)
			}
			return goja.Undefined()
		}
	}
	console := vm.NewObject()
	_ = console.Set("log", logFn(slog.LevelInfo))
	_ = console.Set("info", logFn(slog.LevelInfo))
	_ = console.Set("warn", logFn(slog.LevelWarn))
	_ = console.Set("error", logFn(slog.LevelError))
	_ = vm.Set("console", console)

	logObj := vm.NewObject()
	_ = logObj.Set("info", logFn(slog.LevelInfo))
	_ = logObj.Set("warn", logFn(slog.LevelWarn))
	_ = logObj.Set("error", logFn(slog.LevelError))
	_ = vm.Set("log", logObj)

	notAvailable := func(what string) goja.Value {
		panic(vm.NewGoError(fmt.Errorf("%s not available while loading", what)))
	}

	httpObj := vm.NewObject()
	_ = httpObj.Set("fetch", func(call goja.FunctionCall) goja.Value {
		if env.loading {
			return notAvailable("http.fetch")
		}
		if len(call.Arguments) == 0 {
			panic(vm.NewTypeError("http.fetch requires a request object"))
		}
		req, ok := call.Arguments[0].Export().(map[string]any)
		if !ok {
			panic(vm.NewTypeError("http.fetch request must be an object"))
		}
		result, err := hostHTTPFetch(env, req)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return vm.ToValue(result)
	})
	_ = vm.Set("http", httpObj)

	secretsObj := vm.NewObject()
	_ = secretsObj.Set("get", func(call goja.FunctionCall) goja.Value {
		if env.loading {
			return notAvailable("secrets.get")
		}
		if len(call.Arguments) == 0 {
			return goja.Null()
		}
		name, _ := call.Arguments[0].Export().(string)
		if v, ok := env.secrets[name]; ok {
			return vm.ToValue(v)
		}
		return goja.Null()
	})
	_ = vm.Set("secrets", secretsObj)

	cacheObj := vm.NewObject()
	_ = cacheObj.Set("get", func(call goja.FunctionCall) goja.Value {
		if env.loading {
			return notAvailable("cache.get")
		}
		if env.cache == nil || len(call.Arguments) == 0 {
			return goja.Null()
		}
		key, _ := call.Arguments[0].Export().(string)
		v, ok := env.cache.get(key)
		if !ok {
			return goja.Null()
		}
		return vm.ToValue(v)
	})
	_ = cacheObj.Set("set", func(call goja.FunctionCall) goja.Value {
		if env.loading {
			return notAvailable("cache.set")
		}
		if env.cache == nil || len(call.Arguments) < 2 {
			return goja.Undefined()
		}
		key, _ := call.Arguments[0].Export().(string)
		ttl := 0.0
		if len(call.Arguments) >= 3 {
			if n, ok := call.Arguments[2].Export().(float64); ok {
				ttl = n
			}
		}
		env.cache.set(key, call.Arguments[1].Export(), time.Duration(ttl*float64(time.Second)))
		return goja.Undefined()
	})
	_ = vm.Set("cache", cacheObj)

	oauthObj := vm.NewObject()
	oauthFn := func(name string, force bool) func(goja.FunctionCall) goja.Value {
		return func(call goja.FunctionCall) goja.Value {
			if env.loading {
				return notAvailable("oauth." + name)
			}
			if env.accessToken == nil {
				panic(vm.NewGoError(errors.New("this plugin does not declare oauth in its manifest")))
			}
			ctx := env.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			tok, err := env.accessToken(ctx, force)
			if err != nil {
				panic(vm.NewGoError(err))
			}
			return vm.ToValue(tok)
		}
	}
	_ = oauthObj.Set("accessToken", oauthFn("accessToken", false))
	_ = oauthObj.Set("refresh", oauthFn("refresh", true))
	_ = vm.Set("oauth", oauthObj)

	return nil
}

func formatLogArg(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64, int, int64:
		return fmt.Sprint(t)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// hostHTTPFetch implements http.fetch.
func hostHTTPFetch(env hostEnv, req map[string]any) (map[string]any, error) {
	rawURL, _ := req["url"].(string)
	if rawURL == "" {
		return nil, fmt.Errorf("http.fetch: url is required")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("http.fetch: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" && strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https" {
		return nil, fmt.Errorf("http.fetch: only http and https URLs are allowed")
	}
	method, _ := req["method"].(string)
	if method == "" {
		method = http.MethodGet
	}

	var body io.Reader
	if b, ok := req["body"].(string); ok {
		body = strings.NewReader(b)
	} else if b := req["body"]; b != nil {
		encoded, err := json.Marshal(b)
		if err != nil {
			return nil, fmt.Errorf("http.fetch: encoding body: %w", err)
		}
		body = bytes.NewReader(encoded)
	}

	ctx := env.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := 15000 * time.Millisecond
	if n, ok := req["timeout_ms"].(float64); ok && n > 0 {
		timeout = time.Duration(n) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, fmt.Errorf("http.fetch: %w", err)
	}
	if headers, ok := req["headers"].(map[string]any); ok {
		for k, v := range headers {
			httpReq.Header.Set(k, fmt.Sprint(v))
		}
	}
	if body != nil && httpReq.Header.Get("Content-Type") == "" {
		if _, isString := req["body"].(string); !isString {
			httpReq.Header.Set("Content-Type", "application/json")
		}
	}

	client := http.DefaultClient
	if env.rt != nil && env.rt.HTTPClient != nil {
		client = env.rt.HTTPClient
	}
	res, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("http.fetch: %w", err)
	}
	defer res.Body.Close()
	limited := io.LimitReader(res.Body, MaxResponseBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("http.fetch: reading response: %w", err)
	}
	if len(data) > MaxResponseBytes {
		return nil, fmt.Errorf("response too large")
	}
	headers := map[string]any{}
	for k, vals := range res.Header {
		headers[strings.ToLower(k)] = strings.Join(vals, ", ")
	}
	return map[string]any{
		"status":  res.StatusCode,
		"headers": headers,
		"body":    string(data),
	}, nil
}
