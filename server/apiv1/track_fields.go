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

// trackFields is what the spec's Track schema declares. Paths are dotted, and "<map>.*" stands for any key of a
// map property.
type trackFields struct {
	extras map[string]map[string]bool // each optional property, with its object members
	// types holds every scalar path: top-level scalars, and the scalar members of objects and lists of objects.
	types    map[string]FieldType
	sortable map[string]bool
	nullable map[string]bool // scalar paths the response sends as null when the value is zero
	float32  map[string]bool // number paths the database stores as float32
	// filterable holds the operators an x-filterable mark lists, or nil for all of the field type's.
	filterable map[string][]FilterOperator
}

func newTrackFields(doc *openapi3.T) (trackFields, error) {
	ref := doc.Components.Schemas["Track"]
	if ref == nil || ref.Value == nil {
		return trackFields{}, errors.New("the spec has no Track schema")
	}
	track := ref.Value
	f := trackFields{
		extras: map[string]map[string]bool{}, types: map[string]FieldType{},
		sortable: map[string]bool{}, nullable: map[string]bool{}, float32: map[string]bool{},
		filterable: map[string][]FilterOperator{},
	}
	for name, prop := range track.Properties {
		if !slices.Contains(track.Required, name) {
			f.extras[name] = objectMembers(prop.Value)
		}
		f.addTypes(name, prop.Value)
		if err := f.addSortable(name, prop.Value); err != nil {
			return trackFields{}, err
		}
		if err := f.addFilterable(name, prop.Value); err != nil {
			return trackFields{}, err
		}
	}
	return f, errors.Join(f.checkFieldMap(trackCriteriaFields), checkOperators(doc))
}

// addTypes records the type of the scalar at path, or of each scalar member when path holds objects.
func (f trackFields) addTypes(path string, s *openapi3.Schema) {
	s = unwrap(s)
	if s.Type.Is("array") && s.Items != nil {
		s = unwrap(s.Items.Value)
	}
	if t, ok := scalarType(s); ok {
		f.types[path] = t
		f.nullable[path] = s.Nullable
		f.float32[path] = s.Format == "float"
	}
	for member, ms := range s.Properties {
		if t, ok := scalarType(ms.Value); ok {
			f.types[path+"."+member] = t
			f.nullable[path+"."+member] = ms.Value.Nullable
			f.float32[path+"."+member] = ms.Value.Format == "float"
		}
	}
}

func (f trackFields) addSortable(name string, s *openapi3.Schema) error {
	switch mark := s.Extensions["x-sortable"].(type) {
	case nil:
	case bool:
		if mark {
			f.sortable[name+gg.If(isMap(s), ".*", "")] = true
		}
	case []any:
		for _, sub := range mark {
			key, ok := sub.(string)
			if !ok {
				return fmt.Errorf("track property %s: x-sortable lists a non-string key", name)
			}
			f.sortable[name+"."+key] = true
		}
	default:
		return fmt.Errorf("track property %s: x-sortable must be true or a list of keys", name)
	}
	return nil
}

func (f trackFields) addFilterable(name string, s *openapi3.Schema) error {
	switch mark := s.Extensions["x-filterable"].(type) {
	case nil:
		return nil
	case map[string]any:
		for member, sub := range mark {
			if err := f.markFilterable(name+"."+member, sub); err != nil {
				return err
			}
		}
		return nil
	default:
		return f.markFilterable(name+gg.If(isMap(s), ".*", ""), mark)
	}
}

func (f trackFields) markFilterable(path string, mark any) error {
	t, scalar := f.types[path]
	if !scalar && !strings.HasSuffix(path, ".*") {
		return fmt.Errorf("track field %s: x-filterable needs a scalar field", path)
	}
	switch mark := mark.(type) {
	case bool:
		if !mark {
			return fmt.Errorf("track field %s: x-filterable must be true or a list of operators", path)
		}
		f.filterable[path] = nil
	case []any:
		ops := make([]FilterOperator, 0, len(mark))
		for _, v := range mark {
			name, _ := v.(string)
			op := FilterOperator(name)
			// A map's type depends on the key, so its list is checked against every type it can have.
			allowed := slices.Contains(operatorsByType[t], op) || (!scalar && op.Valid())
			if !allowed {
				return fmt.Errorf("track field %s: x-filterable lists %v, which its type does not allow", path, v)
			}
			ops = append(ops, op)
		}
		f.filterable[path] = ops
	default:
		return fmt.Errorf("track field %s: x-filterable must be true or a list of operators", path)
	}
	return nil
}

// operators returns the filter operators of the field at path, of type t, and whether it is filterable at all.
func (f trackFields) operators(path string, t FieldType) ([]FilterOperator, bool) {
	listed, ok := f.filterable[path]
	if !ok {
		return nil, false
	}
	ops := operatorsByType[t]
	if listed == nil {
		return ops, true
	}
	return slices.DeleteFunc(slices.Clone(ops), func(op FilterOperator) bool { return !slices.Contains(listed, op) }), true
}

// catalog describes every scalar field, and tags.<name> for each of tags.
func (f trackFields) catalog(tags []model.TagName) []Field {
	fields := make([]Field, 0, len(f.types)+len(tags))
	add := func(name, key string, t FieldType, sortable, usable bool) {
		ops, filterable := f.operators(key, t)
		top, _, _ := strings.Cut(name, ".")
		_, extra := f.extras[top]
		fields = append(fields, Field{
			Name: name, Type: t, Operators: gg.If(usable, ops, []FilterOperator{}), Filterable: filterable && usable,
			Sortable: sortable && usable, Base: !extra,
		})
	}
	for path, t := range f.types {
		add(path, path, t, f.sortable[path], true)
	}
	for _, tag := range tags {
		if name := string(tag); validTagName(name) {
			add("tags."+name, "tags.*", tagType(name), f.sortable["tags.*"], queryableTagName(name))
		}
	}
	slices.SortFunc(fields, func(a, b Field) int { return strings.Compare(a.Name, b.Name) })
	return fields
}

// tagType is the field type of a tag, by its type in the tag mappings.
func tagType(name string) FieldType {
	switch model.TagMappings()[model.TagName(name)].Type {
	case model.TagTypeInteger:
		return FieldTypeInteger
	case model.TagTypeFloat:
		return FieldTypeNumber
	case model.TagTypeDate:
		return FieldTypeDate
	case model.TagTypeUUID:
		return FieldTypeUuid
	case model.TagTypeString, model.TagTypePair:
	}
	return FieldTypeString
}

func scalarType(s *openapi3.Schema) (FieldType, bool) {
	s = unwrap(s)
	switch {
	case s.Type.Is("string") && s.Format == "date-time":
		return FieldTypeDateTime, true
	case s.Type.Is("string") && s.Format == "partial-date":
		return FieldTypeDate, true
	case s.Type.Is("string") && s.Format == "uuid":
		return FieldTypeUuid, true
	case s.Type.Is("string"):
		return FieldTypeString, true
	case s.Type.Is("integer"):
		return FieldTypeInteger, true
	case s.Type.Is("number"):
		return FieldTypeNumber, true
	case s.Type.Is("boolean"):
		return FieldTypeBoolean, true
	}
	return "", false
}

func isMap(s *openapi3.Schema) bool {
	return s.AdditionalProperties.Schema != nil
}

// unwrap returns the schema an allOf wraps, as the spec does to add a description to a reference.
func unwrap(s *openapi3.Schema) *openapi3.Schema {
	for _, sub := range s.AllOf {
		s = sub.Value
	}
	return s
}

// objectMembers returns the property names of an object schema, also when it is wrapped in allOf.
func objectMembers(s *openapi3.Schema) map[string]bool {
	s = unwrap(s)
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

// trackCriteriaFields maps each sortable or filterable spec path to its criteria field. "tags.*" stands for every
// tags.<name>, which maps to the tag <name>.
var trackCriteriaFields = map[string]string{
	"title":                      "title",
	"release.id":                 "album_id",
	"release.name":               "album",
	"displayArtist":              "artist",
	"displayReleaseArtist":       "albumartist",
	"artists.id":                 "artist_id",
	"artists.name":               "artist",
	"releaseArtists.id":          "albumartist_id",
	"releaseArtists.name":        "albumartist",
	"genres.id":                  "genre_id",
	"genres.name":                "genre",
	"trackNumber":                "tracknumber",
	"discNumber":                 "discnumber",
	"discSubtitle":               "discsubtitle",
	"year":                       "year",
	"duration":                   "duration",
	"compilation":                "compilation",
	"missing":                    "missing",
	"audio.codec":                "codec",
	"audio.bitRate":              "bitrate",
	"audio.sampleRate":           "samplerate",
	"audio.bitDepth":             "bitdepth",
	"audio.channels":             "channels",
	"file.size":                  "size",
	"file.suffix":                "filetype",
	"file.path":                  "filepath",
	"library.id":                 "library_id",
	"musicBrainz.recordingId":    "mbz_recording_id",
	"musicBrainz.releaseTrackId": "mbz_release_track_id",
	"musicBrainz.albumId":        "mbz_album_id",
	"musicBrainz.releaseGroupId": "mbz_release_group_id",
	"explicitStatus":             "explicitstatus",
	"replayGain.trackGain":       "rgtrackgain",
	"replayGain.trackPeak":       "rgtrackpeak",
	"replayGain.albumGain":       "rgalbumgain",
	"replayGain.albumPeak":       "rgalbumpeak",
	"dates.recordingDate":        "date",
	"dates.originalDate":         "originaldate",
	"dates.releaseDate":          "releasedate",
	"addedAt":                    "dateadded",
	"updatedAt":                  "datemodified",
	"tags.*":                     "",
}

// checkFieldMap fails unless m has exactly the spec's sortable and filterable paths, naming every path only one
// side has.
func (f trackFields) checkFieldMap(m map[string]string) error {
	marked := maps.Clone(f.sortable)
	for path := range f.filterable {
		marked[path] = true
	}
	notInMap := slices.DeleteFunc(slices.Sorted(maps.Keys(marked)), func(k string) bool { _, ok := m[k]; return ok })
	notInSpec := slices.DeleteFunc(slices.Sorted(maps.Keys(m)), func(k string) bool { return marked[k] })
	if len(notInMap) == 0 && len(notInSpec) == 0 {
		return nil
	}
	return fmt.Errorf("sortable or filterable in the spec but not mapped: %v; mapped but neither in the spec: %v", notInMap, notInSpec)
}

// parseSort returns the criteria sort of raw.
func (f trackFields) parseSort(raw string) (string, error) {
	if raw == "" {
		return "title", nil
	}
	if raw == "random" {
		return raw, nil
	}
	keys := strings.Split(raw, ",")
	fields := make([]string, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		name, desc := strings.CutPrefix(key, "-")
		field := trackCriteriaFields[name]
		tag, isTag := strings.CutPrefix(name, "tags.")
		switch {
		case name == "random":
			return "", invalidSort("random must be the only key, without -")
		case isTag && f.sortable["tags.*"] && queryableTagName(tag):
			field = tag
		case isTag || !f.sortable[name]:
			return "", invalidSort("unknown sort key")
		}
		if seen[name] {
			return "", invalidSort("repeated sort key")
		}
		seen[name] = true
		fields = append(fields, gg.If(desc, "-", "")+field)
	}
	return strings.Join(fields, ","), nil
}

// queryableTagName reports whether sort and filter can use the tag, which needs its name in a JSON path.
func queryableTagName(name string) bool {
	_, err := sqlb.JSONPath(name)
	return validTagName(name) && err == nil
}

func invalidSort(msg string) error {
	return validationFailed(ValidationError{Field: "sort", Message: msg})
}
