// Package e2e tests the Subsonic API end to end: requests go through the real router and repositories on a
// temporary SQLite database. By default, artwork, streaming and external metadata use test doubles.
//
// BeforeSuite registers the fake library from buildTestFS, scans it once and keeps a golden snapshot.
// setupTestDB restores that snapshot and builds a new router, so a test container needs no scan of its own.
//
// In Ordered containers, later specs may depend on state created by earlier ones.
//
// Run only this suite with:
//
//	make test PKG=./server/subsonic/e2e
package e2e
