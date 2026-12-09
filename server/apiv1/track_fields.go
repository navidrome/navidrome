package apiv1

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
)

// trackFields is what the spec's Track schema declares: each optional property with its object members, and the
// dotted paths x-sortable allows, with "<map>.*" for any key of a map property.
type trackFields struct {
	extras   map[string]map[string]bool
	sortable map[string]bool
}

func newTrackFields(doc *openapi3.T) (trackFields, error) {
	ref := doc.Components.Schemas["Track"]
	if ref == nil || ref.Value == nil {
		return trackFields{}, errors.New("the spec has no Track schema")
	}
	track := ref.Value
	f := trackFields{extras: map[string]map[string]bool{}, sortable: map[string]bool{}}
	for name, prop := range track.Properties {
		if !slices.Contains(track.Required, name) {
			f.extras[name] = objectMembers(prop.Value)
		}
		switch mark := prop.Value.Extensions["x-sortable"].(type) {
		case nil:
		case bool:
			if mark {
				f.sortable[name+gg.If(prop.Value.AdditionalProperties.Schema != nil, ".*", "")] = true
			}
		case []any:
			for _, sub := range mark {
				key, ok := sub.(string)
				if !ok {
					return trackFields{}, fmt.Errorf("track property %s: x-sortable lists a non-string key", name)
				}
				f.sortable[name+"."+key] = true
			}
		default:
			return trackFields{}, fmt.Errorf("track property %s: x-sortable must be true or a list of keys", name)
		}
	}
	return f, f.checkSortMap(trackSortFields)
}

// objectMembers returns the property names of an object schema, also when it is wrapped in allOf.
func objectMembers(s *openapi3.Schema) map[string]bool {
	for _, sub := range s.AllOf {
		s = sub.Value
	}
	if len(s.Properties) == 0 {
		return nil
	}
	members := make(map[string]bool, len(s.Properties))
	for name := range s.Properties {
		members[name] = true
	}
	return members
}

// includeSet maps each requested extra to the members asked, or to nil when the whole extra was asked.
type includeSet map[string]map[string]bool

func (inc includeSet) has(extra string) bool {
	_, ok := inc[extra]
	return ok
}

// asked reports, for each member of extra, whether it was asked by name or with the whole extra.
func (inc includeSet) asked(extra string) func(member string) bool {
	members, ok := inc[extra]
	return func(member string) bool { return ok && (members == nil || members[member]) }
}

func (f trackFields) parseIncludes(raw []string) (includeSet, error) {
	inc := includeSet{}
	for _, v := range raw {
		name, member, single := strings.Cut(v, ".")
		_, known := f.extras[name]
		switch {
		case !known || (single && !f.validMember(name, member)):
			return nil, validationFailed(ValidationError{Field: "include", Message: "unknown field"})
		case !single:
			inc[name] = nil
		case !inc.has(name):
			inc[name] = map[string]bool{member: true}
		case inc[name] != nil:
			inc[name][member] = true
		}
	}
	return inc, nil
}

// validMember reports whether member names a part of the extra: a tag, a role, or a property of an object.
func (f trackFields) validMember(extra, member string) bool {
	switch extra {
	case "tags":
		return validTagName(member)
	case "participants":
		return slices.ContainsFunc(slices.Collect(maps.Values(model.AllRoles)), func(r model.Role) bool { return apiRole(r) == member })
	}
	return f.extras[extra][member]
}

// validTagName accepts only names the scanner can store as tags: columns, roles and aliases resolve elsewhere.
func validTagName(name string) bool {
	f, ok := criteria.LookupField(name)
	return ok && f.IsTag && f.Alias == "" && name == strings.ToLower(name)
}

// trackSortFields maps each sortable spec path to its criteria field. "tags.*" stands for every tags.<name>,
// which sorts by the tag <name>.
var trackSortFields = map[string]string{
	"title":                "title",
	"release.name":         "album",
	"displayArtist":        "artist",
	"displayReleaseArtist": "albumartist",
	"trackNumber":          "tracknumber",
	"discNumber":           "discnumber",
	"year":                 "year",
	"duration":             "duration",
	"audio.bitRate":        "bitrate",
	"file.size":            "size",
	"file.suffix":          "filetype",
	"addedAt":              "dateadded",
	"updatedAt":            "datemodified",
	"tags.*":               "",
}

// checkSortMap fails unless m has exactly the spec's sortable paths, naming every path only one side has.
func (f trackFields) checkSortMap(m map[string]string) error {
	notInMap := slices.DeleteFunc(slices.Sorted(maps.Keys(f.sortable)), func(k string) bool { _, ok := m[k]; return ok })
	notInSpec := slices.DeleteFunc(slices.Sorted(maps.Keys(m)), func(k string) bool { return f.sortable[k] })
	if len(notInMap) == 0 && len(notInSpec) == 0 {
		return nil
	}
	return fmt.Errorf("sortable in the spec but not mapped: %v; mapped but not sortable in the spec: %v", notInMap, notInSpec)
}

// parseSort reads only trackSortFields, since newTrackFields proved it holds exactly the spec's sortable paths.
func parseSort(raw string) ([]criteria.SortField, error) {
	switch raw {
	case "":
		return []criteria.SortField{{Field: "title"}}, nil
	case "random":
		return []criteria.SortField{{Field: "random"}}, nil
	}
	keys := strings.Split(raw, ",")
	fields := make([]criteria.SortField, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		name, desc := strings.CutPrefix(key, "-")
		field := trackSortFields[name]
		tag, isTag := strings.CutPrefix(name, "tags.")
		switch {
		case name == "random":
			return nil, invalidSort("random must be the only key, without -")
		case isTag && validTagName(tag) && sortableTagName(tag):
			field = tag
		case isTag || field == "":
			return nil, invalidSort("unknown sort key")
		}
		if seen[name] {
			return nil, invalidSort("repeated sort key")
		}
		seen[name] = true
		fields = append(fields, criteria.SortField{Field: field, Desc: desc})
	}
	return fields, nil
}

// sortableTagName reports whether the database can sort by the tag, which needs its name in a JSON path.
func sortableTagName(name string) bool {
	_, err := sqlb.JSONPath(name)
	return err == nil
}

func invalidSort(msg string) error {
	return validationFailed(ValidationError{Field: "sort", Message: msg})
}
