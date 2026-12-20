package apiv1

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/utils/gg"
)

// entityConfig is what the Go side adds to a spec schema: how its paths reach the criteria SQL.
type entityConfig struct {
	schema string
	// criteria maps each sortable or filterable spec path to its criteria field. tags.<name> maps to the tag <name>,
	// and participants.<role>.<member> to the role's field plus the suffix held under participants.*.<member>.
	criteria     map[string]string
	aliases      map[string]string
	validTag     func(name string) bool // which names tags.<name> accepts
	knows        func(field string) bool
	placeholders map[string]criteria.Expression
	defaultSort  string
	baseFilter   criteria.Expression
}

// entityFields is what a spec schema declares. Paths are dotted, and "<map>.*" stands for any key of a map property.
type entityFields struct {
	entityConfig
	extras map[string]map[string]bool // each optional property, with its object members
	// types holds every scalar path: top-level scalars, and the scalar members of objects and lists of objects.
	types      map[string]FieldType
	sortable   map[string]bool
	buckets    map[string][]Granularity
	aggregates map[string][]Aggregate
	multi      map[string]bool
	nullable   map[string]bool // scalar paths the response sends as null when the value is zero
	float32    map[string]bool // number paths the database stores as float32
	// filterable holds the operators an x-filterable mark lists, or nil for all of the field type's.
	filterable map[string][]FilterOperator
}

var trackConfig = entityConfig{
	schema: "Track", criteria: trackCriteriaFields, validTag: validTagName, knows: persistence.TrackCriteriaField,
	placeholders: trackPlaceholders, defaultSort: "title",
}

func newTrackFields(doc *openapi3.T) (entityFields, error) { return newEntityFields(doc, trackConfig) }

var releaseConfig = entityConfig{
	schema: "Release", criteria: releaseCriteriaFields, validTag: releaseTagName, knows: persistence.AlbumCriteriaField,
	defaultSort: "name", baseFilter: criteria.IsNot{"album": consts.UnknownAlbum},
}

func newReleaseFields(doc *openapi3.T) (entityFields, error) {
	return newEntityFields(doc, releaseConfig)
}

var artistConfig = entityConfig{
	schema: "Artist", knows: persistence.ArtistCriteriaField, defaultSort: "name",
	validTag: func(string) bool { return false },
	aliases:  map[string]string{"role": "roles", "library.id": "libraries.id"},
	criteria: map[string]string{
		"roles":         "artistrole",
		"libraries.id":  "library_id",
		"name":          "artistname",
		"releaseCount":  "artistalbumcount",
		"trackCount":    "artistsongcount",
		"addedAt":       "dateadded",
		"updatedAt":     "datemodified",
		"sortName":      "sortartist",
		"musicBrainzId": "mbz_artist_id",
		"missing":       "missing",
	},
}

func newEntityFields(doc *openapi3.T, cfg entityConfig) (entityFields, error) {
	ref := doc.Components.Schemas[cfg.schema]
	if ref == nil || ref.Value == nil {
		return entityFields{}, fmt.Errorf("the spec has no %s schema", cfg.schema)
	}
	schema := ref.Value
	f := entityFields{
		entityConfig: cfg,
		extras:       map[string]map[string]bool{}, types: map[string]FieldType{},
		sortable: map[string]bool{}, nullable: map[string]bool{}, float32: map[string]bool{},
		filterable: map[string][]FilterOperator{},
		buckets:    map[string][]Granularity{}, aggregates: map[string][]Aggregate{}, multi: map[string]bool{},
	}
	for name, prop := range schema.Properties {
		if !slices.Contains(schema.Required, name) {
			f.extras[name] = objectMembers(prop.Value)
		}
		f.addTypes(name, prop.Value)
		f.groupFields(name, prop.Value)
		if err := f.addSortable(name, prop.Value); err != nil {
			return entityFields{}, err
		}
		if err := f.addFilterable(name, prop.Value); err != nil {
			return entityFields{}, err
		}
	}
	if cfg.schema == "Track" {
		f.types["release.year"], f.types["release.addedAt"] = FieldTypeInteger, FieldTypeDateTime
	}
	if _, ok := f.filterable["tags.*"]; ok {
		f.filterable["tags.*.id"] = tagIDOperators
	}
	return f, errors.Join(f.checkFieldMap(cfg.criteria), f.checkCriteria())
}

// tagIDOperators are the operators of tags.<name>.id, and the ones a filter on a tag's or genre's name runs on ids.
var tagIDOperators = []FilterOperator{FilterOperatorEq, FilterOperatorNe, FilterOperatorIn, FilterOperatorNotIn}

// hasTagIDs reports whether the criteria can match the stored ids of the tag's values.
func hasTagIDs(name string) bool {
	f, ok := criteria.LookupField(name + "_id")
	return ok && (f.IsTagID || name == string(model.TagGenre))
}

// addTypes records the type of the scalar at path, or of each scalar member when path holds objects.
func (f entityFields) addTypes(path string, s *openapi3.Schema) {
	s = unwrap(s)
	// A map of objects has its members under <map>.*; a map of scalars, like tags, types each key on its own.
	entries := isMap(s)
	if entries {
		path, s = path+".*", unwrap(s.AdditionalProperties.Schema.Value)
	}
	if s.Type.Is("array") && s.Items != nil {
		s = unwrap(s.Items.Value)
	}
	if t, ok := scalarType(s); ok && !entries {
		f.types[path] = t
		f.nullable[path] = s.Nullable
		f.float32[path] = s.Format == "float"
	}
	for member, ms := range s.Properties {
		value := unwrap(ms.Value)
		if isMap(value) {
			value = value.AdditionalProperties.Schema.Value
		}
		if t, ok := scalarType(value); ok {
			f.types[path+"."+member] = t
			f.nullable[path+"."+member] = value.Nullable
			f.float32[path+"."+member] = value.Format == "float"
		}
	}
}

func (f entityFields) addSortable(name string, s *openapi3.Schema) error {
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
				return fmt.Errorf("%s property %s: x-sortable lists a non-string key", f.schema, name)
			}
			f.sortable[name+gg.If(isMap(s), ".*", "")+"."+key] = true
		}
	default:
		return fmt.Errorf("%s property %s: x-sortable must be true or a list of keys", f.schema, name)
	}
	return nil
}

func (f entityFields) addFilterable(name string, s *openapi3.Schema) error {
	switch mark := s.Extensions["x-filterable"].(type) {
	case nil:
		return nil
	case map[string]any:
		for member, sub := range mark {
			if err := f.markFilterable(name+gg.If(isMap(s), ".*", "")+"."+member, sub); err != nil {
				return err
			}
		}
		return nil
	default:
		return f.markFilterable(name+gg.If(isMap(s), ".*", ""), mark)
	}
}

func (f entityFields) markFilterable(path string, mark any) error {
	t, scalar := f.types[path]
	if !scalar && !strings.HasSuffix(path, ".*") {
		return fmt.Errorf("%s field %s: x-filterable needs a scalar field", f.schema, path)
	}
	switch mark := mark.(type) {
	case bool:
		if !mark {
			return fmt.Errorf("%s field %s: x-filterable must be true or a list of operators", f.schema, path)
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
				return fmt.Errorf("%s field %s: x-filterable lists %v, which its type does not allow", f.schema, path, v)
			}
			ops = append(ops, op)
		}
		f.filterable[path] = ops
	default:
		return fmt.Errorf("%s field %s: x-filterable must be true or a list of operators", f.schema, path)
	}
	return nil
}

// operators returns the filter operators of the field at path, of type t, and whether it is filterable at all.
func (f entityFields) operators(path string, t FieldType) ([]FilterOperator, bool) {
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

func (f entityFields) groupFields(name string, s *openapi3.Schema) {
	key := name
	if isMap(s) {
		key += ".*"
	}
	readGroupMarks(f.buckets, key, s.Extensions["x-buckets"])
	readGroupMarks(f.aggregates, key, s.Extensions["x-aggregates"])
	if len(f.buckets[key]) > 0 {
		f.multi[key] = s.Type.Is("array") || isMap(s)
		if key != "tags.*" && f.types[key] == "" {
			f.types[key] = FieldTypeRef
		}
	}
}

func readGroupMarks[T ~string](dst map[string][]T, path string, mark any) {
	switch m := mark.(type) {
	case []any:
		for _, v := range m {
			dst[path] = append(dst[path], T(v.(string)))
		}
	case map[string]any:
		for member, sub := range m {
			readGroupMarks(dst, path+"."+member, sub)
		}
	}
}

// catalog describes every scalar field, and tags.<name> for each of tags.
func (f entityFields) catalog(tags []model.TagName) []Field {
	fields := make([]Field, 0, len(f.types)+len(tags))
	add := func(name, key string, t FieldType, sortable, usable bool) {
		ops, filterable := f.operators(key, t)
		top, member, _ := strings.Cut(name, ".")
		_, extra := f.extras[top]
		field := Field{
			Name: name, Type: t, Operators: gg.If(usable, ops, []FilterOperator{}), Filterable: filterable && usable,
			Sortable: sortable && usable, Base: !extra,
			Browsable: key == "tags.*" && usable && !strings.Contains(member, "/") && (model.TagName(member) == model.TagGenre || model.TagMappings()[model.TagName(member)].Browsable),
		}
		if usable {
			field.Buckets, field.Aggregates, field.MultiValued = f.buckets[key], f.aggregates[key], f.multi[key]
		}
		fields = append(fields, field)
	}
	for path, t := range f.types {
		if path == "participants.*" {
			for role := range apiRoles() {
				add("participants."+role, path, t, false, true)
			}
			continue
		}
		if prefix, member, entries := strings.Cut(path, ".*."); entries {
			for role := range apiRoles() {
				add(prefix+"."+role+"."+member, path, t, f.sortable[path], true)
			}
			continue
		}
		add(path, path, t, f.sortable[path], true)
	}
	for _, tag := range tags {
		if name := string(tag); f.validTag(name) {
			add("tags."+name, "tags.*", tagType(name), f.sortable["tags.*"], f.queryableTagName(name))
			if _, filterable := f.filterable["tags.*.id"]; filterable && hasTagIDs(name) {
				add("tags."+name+".id", "tags.*.id", FieldTypeString, false, f.queryableTagName(name))
			}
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

func (f entityFields) parseIncludes(raw []string) (includeSet, error) {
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
func (f entityFields) validMember(extra, member string) bool {
	switch extra {
	case "tags":
		return f.validTag(member)
	case "participants":
		_, ok := apiRoles()[member]
		return ok
	}
	return f.extras[extra][member]
}

// validTagName accepts only names the scanner can store as tags: columns, roles and aliases resolve elsewhere.
func validTagName(name string) bool {
	f, ok := criteria.LookupField(name)
	return ok && f.IsTag && f.Alias == "" && name == strings.ToLower(name)
}

var trackCriteriaFields = map[string]string{
	"title":                      "title",
	"release.id":                 "album_id",
	"release.name":               "album",
	"release.year":               "albumyear",
	"release.addedAt":            "albumadded",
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
	"musicBrainz.artistIds":      "mbz.artist_ids",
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
	"tags.*.id":                  "_id",
	"participants.*.name":        "",
	"participants.*.id":          "_id",
	"participants.*.subRole":     ".subrole",
}

var releaseCriteriaFields = map[string]string{
	"name":                       "album",
	"displayArtist":              "albumartist",
	"artists.id":                 "albumartist_id",
	"artists.name":               "albumartist",
	"genres.id":                  "genre_id",
	"genres.name":                "genre",
	"year":                       "year",
	"trackCount":                 "albumsongcount",
	"duration":                   "duration",
	"compilation":                "compilation",
	"explicitStatus":             "explicitstatus",
	"size":                       "size",
	"missing":                    "missing",
	"library.id":                 "library_id",
	"musicBrainz.artistIds":      "mbz.artist_ids",
	"musicBrainz.albumId":        "mbz_album_id",
	"musicBrainz.releaseGroupId": "mbz_release_group_id",
	"replayGain.albumGain":       "rgalbumgain",
	"replayGain.albumPeak":       "rgalbumpeak",
	"dates.recordingDate":        "date",
	"dates.originalDate":         "originaldate",
	"dates.releaseDate":          "releasedate",
	"addedAt":                    "dateadded",
	"updatedAt":                  "datemodified",
	"tags.*":                     "",
	"tags.*.id":                  "_id",
	"participants.*.name":        "",
	"participants.*.id":          "_id",
	"participants.*.subRole":     ".subrole",
}

// releaseTagName accepts the tags the scanner stores on albums, the only ones a release has.
func releaseTagName(name string) bool {
	_, albumLevel := model.AlbumLevelTags()[model.TagName(name)]
	return albumLevel && validTagName(name)
}

// apiRoles holds the roles a track or release can credit, by API name. maincredit only sums up artists' credits.
var apiRoles = sync.OnceValue(func() map[string]model.Role {
	roles := make(map[string]model.Role, len(model.AllRoles))
	for _, r := range model.AllRoles {
		if r != model.RoleMainCredit {
			roles[apiRole(r)] = r
		}
	}
	return roles
})

// queryField resolves a list field to its spec path, criteria field and scalar type.
func (f entityFields) queryField(path string) (key, field string, t FieldType) {
	key, field, dynamic := f.expand(path)
	if !dynamic {
		key, field = path, f.criteria[path]
	}
	switch key {
	case "tags.*":
		t = tagType(field)
	case "tags.*.id":
		t = FieldTypeString
	default:
		t = f.types[key]
	}
	return key, field, t
}

// expand resolves a tags.<name>[.name|.id] or participants.<role>.<member> path to its spec path, empty when
// unusable, and its criteria field.
func (f entityFields) expand(path string) (key, field string, dynamic bool) {
	if tag, isTag := strings.CutPrefix(path, "tags."); isTag {
		if name, isID := strings.CutSuffix(tag, ".id"); isID {
			return gg.If(f.queryableTagName(name) && hasTagIDs(name), "tags.*.id", ""), name + "_id", true
		}
		tag = strings.TrimSuffix(tag, ".name")
		return gg.If(f.queryableTagName(tag), "tags.*", ""), tag, true
	}
	if rest, isRole := strings.CutPrefix(path, "participants."); isRole {
		name, member, _ := strings.Cut(rest, ".")
		key = "participants.*." + member
		role, known := apiRoles()[name]
		suffix, mapped := f.criteria[key]
		return gg.If(known && mapped, key, ""), role.String() + suffix, true
	}
	return "", "", false
}

// checkFieldMap fails unless m has exactly the spec's sortable and filterable paths, naming every path only one
// side has.
func (f entityFields) checkFieldMap(m map[string]string) error {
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

// checkCriteria fails on a criteria field the entity's SQL does not know, which a sort or filter would fail on.
func (f entityFields) checkCriteria() error {
	var unknown []string
	check := func(path, name string) {
		if !f.knows(name) {
			unknown = append(unknown, path+": "+name)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(f.criteria)) {
		field := f.criteria[path]
		switch {
		case strings.HasPrefix(path, "tags.*"):
			continue
		case strings.HasPrefix(path, "participants.*."):
			for _, r := range apiRoles() {
				check(path, r.String()+field)
			}
		default:
			check(path, field)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	return fmt.Errorf("%s criteria fields unknown to its entity: %v", f.schema, unknown)
}

// parseSort returns the criteria sort of raw.
func (f entityFields) parseSort(raw string) (string, error) {
	if raw == "" {
		return f.criteria[f.defaultSort], nil
	}
	if raw == "random" {
		return raw, nil
	}
	keys := strings.Split(raw, ",")
	fields := make([]string, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for i, key := range keys {
		name, desc := strings.CutPrefix(key, "-")
		name = cmp.Or(f.aliases[name], name)
		spec, field, _ := f.queryField(name)
		switch {
		case name == "random":
			return "", invalidSort("random must be the only key, without -")
		case !f.sortable[spec]:
			return "", invalidSort("unknown sort key")
		}
		if seen[name] {
			return "", invalidSort("repeated sort key")
		}
		seen[name] = true
		direction := gg.If(desc, "-", "")
		fields = append(fields, direction+field)
		// A final release.name already orders by release id, disc and track.
		if strings.HasPrefix(name, "release.") {
			if i+1 < len(keys) && strings.HasPrefix(strings.TrimPrefix(keys[i+1], "-"), "release.") {
				continue
			}
			if i+1 < len(keys) || name != "release.name" {
				fields = append(fields, direction+"album_id")
			}
		}
	}
	return strings.Join(fields, ","), nil
}

// queryableTagName reports whether sort and filter can use the tag, which needs its name in a JSON path.
func (f entityFields) queryableTagName(name string) bool {
	_, err := sqlb.JSONPath(name)
	return f.validTag(name) && err == nil
}

func invalidSort(msg string) error {
	return validationFailed(ValidationError{Field: "sort", Message: msg})
}
