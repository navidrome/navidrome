package apiv1

import (
	"slices"
	"strings"

	"github.com/navidrome/navidrome/core/browse"
	"github.com/navidrome/navidrome/utils/gg"
)

func (f entityFields) facetRequest(p listParams, field bucketField, pin bool) (browse.FacetRequest, error) {
	req := browse.FacetRequest{Field: field.field(), WantTotal: p.wantTotal(), PinSelected: pin}
	if field.gran == GranularityValue && (field.kind == FieldTypeInteger || field.kind == FieldTypeNumber) {
		req.NumericLabel = func(label string) any { return scalarValue(field.kind, label) }
	}
	own, rest := f.splitFacetFilters(field, gg.V(p.Filter))
	if gg.V(p.FacetMode) != FacetModeConjunctive {
		p.Filter = &rest
	}
	var err error
	req.Criteria, err = f.listCriteria(p)
	if err != nil || len(own) == 0 {
		return req, err
	}
	if field.gran == GranularityLetter {
		own = slices.DeleteFunc(own, func(raw string) bool {
			_, picks := facetPicks(raw)
			return len(picks) == 0
		})
		if len(own) == 0 {
			return req, nil
		}
	} else {
		req.Selected = func(b browse.Bucket) bool { return field.selected(b, own) }
	}
	if field.gran == GranularityLetter || pin && (len(rest) > 0 || p.Q != nil || p.Ids != nil) {
		filters := selectionFilters(own, rest, pin)
		selected, err := f.listCriteria(listParams{Filter: &filters})
		if err != nil {
			return req, err
		}
		req.Selection = &selected
	}
	return req, nil
}

func selectionFilters(own, rest []string, pin bool) []string {
	// Omitting missing would hide missing items even when the request includes them.
	for _, raw := range rest {
		if !strings.HasPrefix(raw, "missing:") {
			continue
		}
		if pin {
			// A selected value filtered out by either status still gets a zero-count pin.
			return append(own, "missing:true", "missing:false")
		}
		own = append(own, raw)
	}
	return own
}

func (f entityFields) ownsFilter(b bucketField, path string) bool {
	if b.path == path || b.path+".name" == path || b.path+".id" == path {
		return true
	}
	// A tag or participant can also have a dedicated path, such as genres or releaseArtists.
	_, name, _ := f.queryField(path)
	return b.column.Multi && (name == b.column.Name || name == b.column.Name+"_id")
}

func (f entityFields) splitFacetFilters(field bucketField, filters []string) (own, rest []string) {
	for _, raw := range filters {
		path, _, _ := strings.Cut(raw, ":")
		if f.ownsFilter(field, path) {
			own = append(own, raw)
		} else {
			rest = append(rest, raw)
		}
	}
	return own, rest
}

func facetPicks(raw string) (string, []string) {
	path, value, _ := strings.Cut(raw, ":")
	op, arg, found := strings.Cut(value, ":")
	switch {
	case !found || !FilterOperator(op).Valid():
		return path, []string{value}
	case op == "eq":
		return path, []string{arg}
	case op == "in":
		picks, _ := splitList(arg)
		return path, picks
	}
	return path, nil
}

func (f bucketField) selected(b browse.Bucket, filters []string) bool {
	for _, raw := range filters {
		path, picks := facetPicks(raw)
		if len(picks) == 0 && f.gran != GranularityValue && gg.V(f.bucket(b).Filter) == raw {
			return true
		}
		for _, pick := range picks {
			if f.matchesPick(b, path, pick) {
				return true
			}
		}
	}
	return false
}

func (f bucketField) matchesPick(b browse.Bucket, path, pick string) bool {
	if strings.HasSuffix(path, ".id") {
		return pick == b.Key
	}
	label := b.Label
	switch {
	case f.path == "audio.codec":
		return strings.ToLower(pick) == label
	case f.gran == GranularityValue && (f.kind == FieldTypeInteger || f.kind == FieldTypeNumber):
		return scalarValue(f.kind, pick) == scalarValue(f.kind, label)
	case f.kind == FieldTypeUuid || f.column.Multi && hasTagIDs(f.column.Name):
		return strings.EqualFold(pick, label)
	default:
		return pick == label || f.gran != GranularityValue && f.field().Key(pick, pick) == b.Key
	}
}
