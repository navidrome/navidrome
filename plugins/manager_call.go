package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	extism "github.com/extism/go-sdk"
	"github.com/navidrome/navidrome/log"
)

var errFunctionNotFound = errors.New("function not found")
var errNotImplemented = errors.New("function not implemented")

// notImplementedCode is the standard return code from plugin PDKs
// indicating a function exists but is not implemented by this plugin.
// The plugin returns -2 as int32, which becomes 0xFFFFFFFE as uint32.
const notImplementedCode uint32 = 0xFFFFFFFE

// callPluginFunctionNoInput is a helper to call a plugin function with no input and output.
func callPluginFunctionNoInput(ctx context.Context, plugin *plugin, funcName string) error {
	_, err := callPluginFunction[struct{}, struct{}](ctx, plugin, funcName, struct{}{})
	return err
}

// callPluginFunctionNoOutput is a helper to call a plugin function with input and no output.
func callPluginFunctionNoOutput[I any](ctx context.Context, plugin *plugin, funcName string, input I) error {
	_, err := callPluginFunction[I, struct{}](ctx, plugin, funcName, input)
	return err
}

// callPluginFunction calls a plugin export with the default time limit.
func callPluginFunction[I any, O any](ctx context.Context, plugin *plugin, funcName string, input I) (O, error) {
	return callPluginFunctionWithTimeout[I, O](ctx, plugin, funcName, defaultTimeout, input)
}

// callPluginFunctionWithTimeout calls a plugin export, handling JSON and errors. The deadline is set on ctx,
// not in the Extism manifest, so host functions and anything watching ctx see it.
func callPluginFunctionWithTimeout[I any, O any](ctx context.Context, plugin *plugin, funcName string, timeout time.Duration, input I) (O, error) {
	return callPluginFunctionScoped[I, O](ctx, plugin, funcName, timeout,
		func(*callScope) (I, error) { return input, nil }, nil)
}

// callPluginFunctionScoped runs one call in its own stream scope. buildInput registers input streams, which the
// scope owns from then on and closes on every exit; onOutput runs after a successful decode, before the scope closes.
func callPluginFunctionScoped[I any, O any](parentCtx context.Context, plugin *plugin, funcName string, timeout time.Duration,
	buildInput func(*callScope) (I, error), onOutput func(*callScope, O) error) (O, error) {
	start := time.Now()

	var result O

	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	scope, err := plugin.streams.newScope(ctx)
	if err != nil {
		return result, err
	}
	stopClose := context.AfterFunc(ctx, scope.close)
	defer func() {
		stopClose()
		scope.close()
	}()
	ctx = withCallScope(ctx, parentCtx, scope)

	input, err := buildInput(scope)
	if err != nil {
		return result, fmt.Errorf("preparing input: %w", err)
	}

	// Create plugin instance with context for cancellation support
	p, err := plugin.instance(ctx)
	if err != nil {
		return result, fmt.Errorf("failed to create plugin: %w", err)
	}
	defer p.Close(ctx)

	if !p.FunctionExists(funcName) {
		log.TraceContext(ctx, "Plugin function not found", "plugin", plugin.name, "function", funcName)
		return result, fmt.Errorf("%w: %s", errFunctionNotFound, funcName)
	}

	inputBytes, err := json.Marshal(input)
	if err != nil {
		return result, fmt.Errorf("failed to marshal input: %w", err)
	}

	startCall := time.Now()
	exit, output, err := p.CallWithContext(ctx, funcName, inputBytes)
	elapsed := time.Since(startCall)
	// Checked even on success: a stop closes the call's streams, and the plugin can return cleanly with
	// cut-off data before wazero sees the stop. Only the caller's cancellation is not the plugin's fault.
	if parentCtx.Err() != nil {
		slog.DebugContext(ctx, "Plugin call cancelled", "plugin", plugin.name, "function", funcName, "pluginDuration", elapsed)
		return result, parentCtx.Err()
	}
	if ctx.Err() != nil {
		plugin.metrics.RecordPluginRequest(ctx, plugin.name, funcName, false, elapsed.Milliseconds())
		log.TraceContext(ctx, "Plugin call timed out", "plugin", plugin.name, "function", funcName, "pluginDuration", elapsed, "navidromeDuration", startCall.Sub(start))
		return result, ctx.Err()
	}
	if err != nil {
		plugin.metrics.RecordPluginRequest(ctx, plugin.name, funcName, false, elapsed.Milliseconds())
		log.TraceContext(ctx, "Plugin call failed", "plugin", plugin.name, "function", funcName, "pluginDuration", elapsed, "navidromeDuration", startCall.Sub(start), "error", err)
		return result, fmt.Errorf("plugin call failed: %w", err)
	}
	if exit != 0 {
		if exit == notImplementedCode {
			log.TraceContext(ctx, "Plugin function not implemented", "plugin", plugin.name, "function", funcName, "pluginDuration", elapsed, "navidromeDuration", startCall.Sub(start))
			// TODO Should we record metrics for not implemented calls?
			//plugin.metrics.RecordPluginRequest(ctx, plugin.name, funcName, true, elapsed.Milliseconds())
			return result, fmt.Errorf("%w: %s", errNotImplemented, funcName)
		}
		plugin.metrics.RecordPluginRequest(ctx, plugin.name, funcName, false, elapsed.Milliseconds())
		return result, fmt.Errorf("plugin call exited with code %d", exit)
	}

	if len(output) > 0 {
		err = json.Unmarshal(output, &result)
		if err != nil {
			log.TraceContext(ctx, "Plugin call failed", "plugin", plugin.name, "function", funcName, "pluginDuration", elapsed, "navidromeDuration", startCall.Sub(start), "error", err)
		}
	}
	if err == nil && onOutput != nil {
		err = onOutput(scope, result)
	}

	// Record metrics for successful calls (or JSON unmarshal failures)
	plugin.metrics.RecordPluginRequest(ctx, plugin.name, funcName, err == nil, elapsed.Milliseconds())

	log.TraceContext(ctx, "Plugin call succeeded", "plugin", plugin.name, "function", funcName, "pluginDuration", time.Since(startCall), "navidromeDuration", startCall.Sub(start))
	return result, err
}

// extismLogger is a helper to log messages from Extism plugins
func extismLogger(pluginName string) func(level extism.LogLevel, msg string) {
	return func(level extism.LogLevel, msg string) {
		if level == extism.LogLevelOff {
			return
		}
		slog.Log(context.Background(), log.ParseLogLevel(level.String()), msg, "plugin", pluginName)
	}
}

// toExtismLogLevel converts a Navidrome log level to an extism LogLevel
func toExtismLogLevel(level slog.Level) extism.LogLevel {
	switch level {
	case log.LevelTrace:
		return extism.LogLevelTrace
	case slog.LevelDebug:
		return extism.LogLevelDebug
	case slog.LevelInfo:
		return extism.LogLevelInfo
	case slog.LevelWarn:
		return extism.LogLevelWarn
	case slog.LevelError, log.LevelFatal:
		return extism.LogLevelError
	default:
		return extism.LogLevelInfo
	}
}
