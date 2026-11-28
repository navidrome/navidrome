package sqlquote_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/navidrome/navidrome/tools/sqlquote"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), sqlquote.Analyzer, "a", "b")
}
