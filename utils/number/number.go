package number

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/dustin/go-humanize"
)

// Integer is a constraint that permits any integer type.
type Integer interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr
}

func ParseInt[T Integer](s string) T {
	r, _ := strconv.ParseInt(s, 10, 64)
	return T(r)
}

// ParseSize reads a size like "10MB" or "2 KiB" into bytes, with an empty string as 0.
func ParseSize(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	size, err := humanize.ParseBytes(s)
	if err != nil || size > math.MaxInt64 {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	return int64(size), nil
}
