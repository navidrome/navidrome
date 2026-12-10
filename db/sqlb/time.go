package sqlb

import (
	"fmt"
	"slices"
	"time"
)

// timeToDB is the stored form of t: UTC Unix milliseconds, or NULL for the zero time. Time columns are
// declared INTEGER, as the driver decodes integers in a datetime column itself, as seconds below 1e12.
func timeToDB(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UnixMilli()
}

// timeArgs returns args with every time.Time and *time.Time replaced by its stored form.
func timeArgs(args []any) []any {
	var out []any
	for i, a := range args {
		var v any
		switch t := a.(type) {
		case time.Time:
			v = timeToDB(t)
		case *time.Time:
			if t != nil {
				v = timeToDB(*t)
			}
		default:
			continue
		}
		if out == nil {
			out = slices.Clone(args) // builders may still hold args
		}
		out[i] = v
	}
	if out == nil {
		return args
	}
	return out
}

func timeFromDB(src any) (time.Time, bool, error) {
	switch v := src.(type) {
	case nil:
		return time.Time{}, false, nil
	case int64:
		return time.UnixMilli(v), true, nil
	}
	return time.Time{}, false, fmt.Errorf("sqlb: cannot read %T %v as a time, want INTEGER Unix milliseconds", src, src)
}

type timeScanner struct{ t *time.Time }

func (s timeScanner) Scan(src any) error {
	t, _, err := timeFromDB(src)
	*s.t = t
	return err
}

type nullTimeScanner struct{ t **time.Time }

func (s nullTimeScanner) Scan(src any) error {
	t, valid, err := timeFromDB(src)
	if valid {
		*s.t = &t
	}
	return err
}

// scanTarget wraps a scan destination that holds a time, so it reads the stored form.
func scanTarget(dest any) any {
	switch d := dest.(type) {
	case *time.Time:
		return timeScanner{d}
	case **time.Time:
		return nullTimeScanner{d}
	}
	return dest
}
