package scrobbler

import (
	"context"
	"log/slog"
)

func (p *playTracker) enqueuePlaybackReport(ctx context.Context, info PlaybackSession, filtered bool) {
	p.prMu.Lock()
	defer p.prMu.Unlock()
	ctx = context.WithoutCancel(ctx)
	p.prQueue = append(p.prQueue, playbackReportEntry{
		ctx:      ctx,
		info:     info,
		filtered: filtered,
	})
	p.sendPlaybackReportSignal()
}

func (p *playTracker) sendPlaybackReportSignal() {
	select {
	case p.prSignal <- struct{}{}:
	default:
	}
}

func (p *playTracker) playbackReportWorker() {
	defer close(p.prWorkerDone)
	for {
		select {
		case <-p.shutdown:
			return
		case <-p.prSignal:
		}

		p.prMu.Lock()
		if len(p.prQueue) == 0 {
			p.prMu.Unlock()
			continue
		}
		entries := p.prQueue
		p.prQueue = nil
		p.prMu.Unlock()

		allScrobblers := p.getActiveScrobblers()
		for _, entry := range entries {
			p.dispatchPlaybackReport(entry.ctx, entry.info, allScrobblers, entry.filtered)
		}
	}
}

func (p *playTracker) dispatchPlaybackReport(ctx context.Context, info PlaybackSession, allScrobblers map[string]Scrobbler, filtered bool) {
	if filtered {
		slog.DebugContext(ctx, "Ignoring external PlaybackReport for filtered track", "track", info.MediaFile.Title, "state", info.State)
		return
	}
	for name, s := range allScrobblers {
		if !s.IsAuthorized(ctx, info.UserId) {
			continue
		}
		slog.DebugContext(ctx, "Sending PlaybackReport", "scrobbler", name, "track", info.MediaFile.Title, "state", info.State, "positionMs", info.PositionMs)
		err := s.PlaybackReport(ctx, info)
		if err != nil {
			slog.ErrorContext(ctx, "Error sending PlaybackReport", "scrobbler", name, "track", info.MediaFile.Title, "state", info.State, "error", err)
			continue
		}
	}
}
