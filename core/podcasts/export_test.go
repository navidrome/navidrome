package podcasts

// WaitForDownloads blocks until every download goroutine started by p has
// finished, so tests don't leak goroutines into the next spec.
func WaitForDownloads(p Podcasts) {
	p.(*podcastService).bg.Wait()
}
