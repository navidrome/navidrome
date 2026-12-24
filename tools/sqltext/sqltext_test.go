package sqltext_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/navidrome/navidrome/tools/sqltext"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), sqltext.Analyzer, "a")
}
