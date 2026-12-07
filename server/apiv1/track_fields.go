package apiv1

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/navidrome/navidrome/model/criteria"
)

// trackFields is what the spec's Track schema declares: extras are its optional properties, and sortable
// holds the dotted paths its x-sortable marks allow, with "<map>.*" for any key of a map property.
type trackFields struct {
	extras   map[string]bool
	sortable map[string]bool
}

func newTrackFields(doc *openapi3.T) (trackFields, error) {
	ref := doc.Components.Schemas["Track"]
	if ref == nil || ref.Value == nil {
		return trackFields{}, errors.New("the spec has no Track schema")
	}
	track := ref.Value
	f := trackFields{extras: map[string]bool{}, sortable: map[string]bool{}}
	for name, prop := range track.Properties {
		if !slices.Contains(track.Required, name) {
			f.extras[name] = true
		}
		switch mark := prop.Value.Extensions["x-sortable"].(type) {
		case nil:
		case bool:
			switch {
			case !mark:
			case prop.Value.AdditionalProperties.Schema != nil:
				f.sortable[name+".*"] = true
			default:
				f.sortable[name] = true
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
	return f, nil
}

type includeSet struct {
	extras   map[string]bool
	allTags  bool
	tagNames []string
}

func (f trackFields) parseIncludes(raw []string) (includeSet, error) {
	inc := includeSet{extras: map[string]bool{}}
	for _, v := range raw {
		name, tag, single := strings.Cut(v, ".")
		switch {
		case !f.extras[name] || (single && (name != "tags" || !validTagName(tag))):
			return includeSet{}, validationFailed(ValidationError{Field: "include", Message: "unknown field"})
		case single:
			inc.tagNames = append(inc.tagNames, tag)
		case name == "tags":
			inc.allTags = true
		default:
			inc.extras[name] = true
		}
	}
	return inc, nil
}

// validTagName accepts only names the scanner can store as tags: columns, roles and aliases resolve elsewhere.
func validTagName(name string) bool {
	f, ok := criteria.LookupField(name)
	return ok && f.IsTag && f.Alias == "" && name == strings.ToLower(name)
}

// trackSortFields maps each sortable spec path to its criteria field. "tags.*" stands for every tags.<name>,
// which sorts by the tag <name>.
var trackSortFields = map[string]string{
	"title":              "title",
	"album.name":         "album",
	"displayArtist":      "artist",
	"displayAlbumArtist": "albumartist",
	"trackNumber":        "tracknumber",
	"discNumber":         "discnumber",
	"year":               "year",
	"duration":           "duration",
	"bitRate":            "bitrate",
	"size":               "size",
	"format":             "filetype",
	"addedAt":            "dateadded",
	"updatedAt":          "datemodified",
	"tags.*":             "",
}

// checkSortMap fails unless m has exactly the spec's sortable paths, naming every path only one side has.
func (f trackFields) checkSortMap(m map[string]string) error {
	var notInMap, notInSpec []string
	for key := range f.sortable {
		if _, ok := m[key]; !ok {
			notInMap = append(notInMap, key)
		}
	}
	for key := range m {
		if !f.sortable[key] {
			notInSpec = append(notInSpec, key)
		}
	}
	if len(notInMap) == 0 && len(notInSpec) == 0 {
		return nil
	}
	slices.Sort(notInMap)
	slices.Sort(notInSpec)
	return fmt.Errorf("sortable in the spec but not mapped: %v; mapped but not sortable in the spec: %v", notInMap, notInSpec)
}

// parseSort returns no fields for random: the caller builds the random sort itself.
func (f trackFields) parseSort(raw string) ([]criteria.SortField, bool, error) {
	switch raw {
	case "":
		return []criteria.SortField{{Field: "title"}}, false, nil
	case "random":
		return nil, true, nil
	}
	keys := strings.Split(raw, ",")
	fields := make([]criteria.SortField, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		name, desc := strings.CutPrefix(key, "-")
		var field string
		tag, isTag := strings.CutPrefix(name, "tags.")
		switch {
		case name == "random":
			return nil, false, invalidSort("random must be the only key, without -")
		case isTag && f.sortable["tags.*"] && validTagName(tag):
			field = tag
		case !isTag && f.sortable[name]:
			field = trackSortFields[name]
		default:
			return nil, false, invalidSort("unknown sort key")
		}
		if seen[name] {
			return nil, false, invalidSort("repeated sort key")
		}
		seen[name] = true
		fields = append(fields, criteria.SortField{Field: field, Desc: desc})
	}
	return fields, false, nil
}

func invalidSort(msg string) error {
	return validationFailed(ValidationError{Field: "sort", Message: msg})
}
