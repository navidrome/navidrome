//go:build !windows && !plan9

package cmd

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const triggerScanSignal = syscall.SIGUSR1

func startSignaller(ctx context.Context) func() error {
	slog.InfoContext(ctx, "Starting signaler")
	scanner := CreateScanner(ctx)

	return func() error {
		var sigChan = make(chan os.Signal, 1)
		signal.Notify(sigChan, triggerScanSignal)

		for {
			select {
			case sig := <-sigChan:
				slog.InfoContext(ctx, "Received signal, triggering a new scan", "signal", sig)
				start := time.Now()
				_, err := scanner.ScanAll(ctx, false)
				if err != nil {
					slog.ErrorContext(ctx, "Error scanning", "error", err)
				}
				slog.InfoContext(ctx, "Triggered scan complete", "elapsed", time.Since(start))
			case <-ctx.Done():
				return nil
			}
		}
	}
}
