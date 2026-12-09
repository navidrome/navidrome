package core

import "time"

func SetScanWaitInterval(d time.Duration) (restore func()) {
	old := scanWaitInterval
	scanWaitInterval = d
	return func() { scanWaitInterval = old }
}
