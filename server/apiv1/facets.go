package apiv1

import (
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
	req.Selected = func(b browse.Bucket) bool { return field.selected(b, own) }
	if pin && (len(rest) > 0 || p.Q != nil || p.Ids != nil) {
		selected, err := f.listCriteria(listParams{Filter: &own})
		if err != nil {
			return req, err
		}
		req.Selection = &selected
	}
	return req, nil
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

func (f bucketField) selected(b browse.Bucket, filters []string) bool {
	for _, raw := range filters {
		path, value, _ := strings.Cut(raw, ":")
		op, arg, found := strings.Cut(value, ":")
		var picks []string
		switch {
		case !found || !FilterOperator(op).Valid():
			picks = []string{value}
		case op == "eq":
			picks = []string{arg}
		case op == "in":
			picks, _ = splitList(arg)
		case op == "between" && gg.V(f.bucket(b).Filter) == raw:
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
	case f.kind == FieldTypeUuid || f.column.Multi && hasTagIDs(f.column.Name):
		return strings.EqualFold(pick, label)
	default:
		return pick == label || f.gran != GranularityValue && f.field().Key(pick, pick) == b.Key
	}
}
