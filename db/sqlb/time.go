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

// timeArgs returns args with every time replaced by its stored form. A nil *time.Time is left for
// database/sql to write as NULL.
func timeArgs(args []any) []any {
	var out []any
	for i, a := range args {
		t, ok := asTime(a)
		if !ok {
			continue
		}
		if out == nil {
			out = slices.Clone(args) // builders may still hold args
		}
		out[i] = timeToDB(t)
	}
	if out == nil {
		return args
	}
	return out
}

// asTime returns the time v holds, as a time.Time or a non-nil *time.Time.
func asTime(v any) (time.Time, bool) {
	switch t := v.(type) {
	case time.Time:
		return t, true
	case *time.Time:
		if t != nil {
			return *t, true
		}
	}
	return time.Time{}, false
}

func timeFromDB(src any) (time.Time, error) {
	switch v := src.(type) {
	case nil:
		return time.Time{}, nil
	case int64:
		return time.UnixMilli(v), nil
	}
	return time.Time{}, fmt.Errorf("sqlb: cannot read %T %v as a time, want INTEGER Unix milliseconds", src, src)
}

type timeScanner struct{ t *time.Time }

func (s timeScanner) Scan(src any) error {
	t, err := timeFromDB(src)
	*s.t = t
	return err
}

type nullTimeScanner struct{ t **time.Time }

func (s nullTimeScanner) Scan(src any) error {
	if src == nil {
		return nil
	}
	t, err := timeFromDB(src)
	*s.t = &t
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
