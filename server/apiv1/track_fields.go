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
