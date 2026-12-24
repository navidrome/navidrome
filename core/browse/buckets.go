package browse

import (
	"strconv"
	"time"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model/criteria"
)

// Field can translate stored codes to the names used for grouping, searching and sorting.
type Field struct {
	Column criteria.GroupField
	Labels map[string]string
}

type Bucket struct {
	Key, Label string
	Count      int
	Offset     *int
	Selected   *bool
	Variants   bool
	number     any
}

func (f Field) byValue() bool {
	return f.Column.Granularity == "" || f.Column.Granularity == "value"
}

func (f Field) bucket(key, label string) Bucket {
	switch {
	case key == "":
		label = ""
	case f.Column.Granularity == "decade":
		label = key + "s"
	case f.Labels != nil || !f.byValue():
		label = key
	}
	return Bucket{Key: key, Label: label}
}

type bucketRun struct {
	bucket     Bucket
	key, label string
	other      int
}

func (r *bucketRun) add(field Field, raw, label string, pos int, finish func()) {
	r.addKey(field, field.Key(raw, label), label, pos, 1, finish)
}

func (r *bucketRun) addKey(field Field, key, label string, pos, count int, finish func()) {
	if r.bucket.Count == 0 || r.key != key {
		if r.bucket.Count > 0 {
			finish()
		}
		r.key, r.label = key, label
		r.bucket = field.bucket(key, label)
		r.bucket.Offset = new(pos)
		if field.Column.Granularity == "letter" && key == "#" {
			r.other++
			r.bucket.Key += strconv.Itoa(r.other)
		}
	} else if field.byValue() && r.label != label {
		r.bucket.Variants = true
	}
	r.bucket.Count += count
}

func (f Field) Key(raw, label string) string {
	if raw == "" || (f.Column.Name == "artist" || f.Column.Name == "albumartist") && label == consts.UnknownArtist {
		return ""
	}
	switch f.Column.Granularity {
	case "letter":
		return initial(raw[0])
	case "decade", "year", "month", "day":
		return f.periodKey(raw)
	default:
		if f.Labels != nil {
			return f.Labels[raw]
		}
		return raw
	}
}

func initial(c byte) string {
	if c >= 'a' && c <= 'z' {
		c -= 'a' - 'A'
	}
	if c >= 'A' && c <= 'Z' {
		return string(c)
	}
	return "#"
}

func (f Field) periodKey(raw string) string {
	if f.Column.Timestamp {
		ms, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return ""
		}
		raw = time.UnixMilli(ms).UTC().Format(time.DateOnly)
	}
	if len(raw) < 4 {
		return ""
	}
	switch f.Column.Granularity {
	case "decade":
		return raw[:3] + "0"
	case "year":
		return raw[:4]
	case "month":
		if len(raw) < 7 {
			return ""
		}
		return raw[:7]
	default:
		return raw
	}
}
