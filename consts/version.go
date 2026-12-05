package consts

import (
	"fmt"
	"strings"
)

var (
	// gitTag and gitSha are set at build time. Without gitSha, Version is "dev"
	gitTag string
	gitSha string
)

// Version holds the version string, with tag and git sha info.
// Examples:
// dev
// 0.2.0 (5b84188)
// 0.3.2-SNAPSHOT (715f552)
// master (9ed35cb)
var Version = func() string {
	if gitSha == "" {
		return "dev"
	}
	gitTag = strings.TrimPrefix(gitTag, "v")
	return fmt.Sprintf("%s (%s)", gitTag, gitSha)
}()
