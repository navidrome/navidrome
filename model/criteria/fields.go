package criteria

import "strings"

// FieldInfo contains semantic metadata about a criteria field.
type FieldInfo struct {
	Alias   string // If set, this field is a backward-compat alias for another canonical name
	IsTag   bool
	IsTagID bool // a <tag>_id field: matches the stored ids of the tag's values, not the values
	IsRole  bool
	Numeric bool
	Boolean bool
	// Nullable: isMissing/isPresent are supported on this column field. For numeric/boolean
	// fields, missing means NULL; for string fields it means NULL or empty string.
	Nullable bool
	// Timestamp: the field is a time, so a YYYY-MM-DD or RFC 3339 value is compared as an instant.
	Timestamp bool

	tagAlias string // If set, a tag name from mappings.yaml that resolves to this field
	name     string // Canonical name, populated by LookupField from the map key
}

// Name returns the canonical field name (the map key used to register this field).
func (f FieldInfo) Name() string {
	return f.name
}

var fieldMap = map[string]FieldInfo{
	"id":                   {},
	"title":                {},
	"album":                {Nullable: true},
	"hascoverart":          {Boolean: true},
	"tracknumber":          {},
	"discnumber":           {},
	"year":                 {},
	"date":                 {tagAlias: "recordingdate"},
	"originalyear":         {},
	"originaldate":         {},
	"releaseyear":          {},
	"releasedate":          {},
	"size":                 {},
	"compilation":          {Boolean: true},
	"missing":              {Boolean: true},
	"explicitstatus":       {Nullable: true},
	"dateadded":            {Timestamp: true},
	"datemodified":         {Timestamp: true},
	"discsubtitle":         {Nullable: true},
	"comment":              {Nullable: true},
	"lyrics":               {Nullable: true},
	"haslyrics":            {Boolean: true},
	"lyricstiming":         {Nullable: true},
	"sorttitle":            {Nullable: true},
	"sortalbum":            {Nullable: true},
	"sortartist":           {Nullable: true},
	"sortalbumartist":      {Nullable: true},
	"albumcomment":         {Nullable: true},
	"catalognumber":        {Nullable: true},
	"filepath":             {},
	"filetype":             {},
	"codec":                {},
	"duration":             {},
	"bitrate":              {},
	"bitdepth":             {Numeric: true, Nullable: true},
	"samplerate":           {},
	"bpm":                  {Numeric: true, Nullable: true},
	"channels":             {},
	"loved":                {Boolean: true},
	"dateloved":            {Timestamp: true},
	"lastplayed":           {Timestamp: true},
	"daterated":            {Timestamp: true},
	"playcount":            {},
	"rating":               {},
	"averagerating":        {Numeric: true},
	"albumrating":          {},
	"albumloved":           {Boolean: true},
	"albumplaycount":       {},
	"albumlastplayed":      {Timestamp: true},
	"albumdateloved":       {Timestamp: true},
	"albumdaterated":       {Timestamp: true},
	"albumdateadded":       {Timestamp: true},
	"albumdatemodified":    {Timestamp: true},
	"albumduration":        {},
	"albumsongcount":       {},
	"albumsize":            {},
	"artistrating":         {},
	"artistloved":          {Boolean: true},
	"artistplaycount":      {},
	"artistlastplayed":     {Timestamp: true},
	"artistdateloved":      {Timestamp: true},
	"artistdaterated":      {Timestamp: true},
	"mbz_album_id":         {Nullable: true},
	"mbz_album_artist_id":  {Nullable: true},
	"mbz_artist_id":        {Nullable: true},
	"mbz_recording_id":     {Nullable: true},
	"mbz_release_track_id": {Nullable: true},
	"mbz_release_group_id": {Nullable: true},
	"rgalbumgain":          {Numeric: true, Nullable: true},
	"rgalbumpeak":          {Numeric: true, Nullable: true},
	"rgtrackgain":          {Numeric: true, Nullable: true},
	"rgtrackpeak":          {Numeric: true, Nullable: true},
	"library_id":           {Numeric: true},
	"album_id":             {},
	"artist_id":            {},
	"albumartist_id":       {},
	"genre":                {IsTag: true},
	"genre_id":             {},

	// Backward compatibility: albumtype is an alias for the releasetype tag.
	"albumtype": {Alias: "releasetype", IsTag: true},

	// Backward compatibility: the replaygain_* tag names (as written in metadata and in the
	// PR #5256 example) are aliases for the canonical rg* column fields. Without these, the tag
	// names would be registered as empty tags from mappings.yaml and isMissing would always match.
	"replaygain_album_gain": {Alias: "rgalbumgain", Numeric: true, Nullable: true},
	"replaygain_album_peak": {Alias: "rgalbumpeak", Numeric: true, Nullable: true},
	"replaygain_track_gain": {Alias: "rgtrackgain", Numeric: true, Nullable: true},
	"replaygain_track_peak": {Alias: "rgtrackpeak", Numeric: true, Nullable: true},

	// Pseudo-field for random sorting
	"random": {},
}

// AllFieldNames returns the names of all registered criteria fields.
func AllFieldNames() []string {
	names := make([]string, 0, len(fieldMap))
	for name := range fieldMap {
		names = append(names, name)
	}
	return names
}

// LookupField returns semantic metadata for a criteria field name.
func LookupField(name string) (FieldInfo, bool) {
	key := strings.ToLower(name)
	f, ok := fieldMap[key]
	if ok {
		if f.Alias != "" {
			f.name = f.Alias
		} else {
			f.name = key
		}
	}
	return f, ok
}

// ColumnField keeps entity-specific columns independent of mapped tags and roles with the same name.
func ColumnField(name string) FieldInfo {
	f, ok := LookupField(name)
	if !ok || f.IsTag || f.IsRole {
		return FieldInfo{name: name}
	}
	return f
}

// AddRoles adds roles to the field map. This is used to add all artist roles to the field map, so they can be used in
// smart playlists. Each role also gets a <role>_id field, which matches its artists by id.
func AddRoles(roles []string) {
	for _, role := range roles {
		name := strings.ToLower(role)
		if _, ok := fieldMap[name]; !ok {
			fieldMap[name] = FieldInfo{IsRole: true}
		}
		if _, ok := fieldMap[name+"_id"]; !ok {
			fieldMap[name+"_id"] = FieldInfo{}
		}
	}
}

// AddTagNames adds tag names to the field map. This is used to add all tags mapped in the `mappings.yaml`
// configuration file. Each tag also gets a <tag>_id field, unless that name is taken.
func AddTagNames(tagNames []string) {
	for _, tagName := range tagNames {
		name := strings.ToLower(tagName)
		if _, ok := fieldMap[name]; ok {
			continue
		}
		for key, fm := range fieldMap {
			if fm.tagAlias == name {
				fm.Alias = key
				fm.tagAlias = ""
				fieldMap[name] = fm
				break
			}
		}
		if _, ok := fieldMap[name]; !ok {
			fieldMap[name] = FieldInfo{IsTag: true}
		}
	}
	for _, tagName := range tagNames {
		name := strings.ToLower(tagName)
		if f := fieldMap[name]; f.IsTag && f.Alias == "" {
			if _, ok := fieldMap[name+"_id"]; !ok {
				fieldMap[name+"_id"] = FieldInfo{IsTag: true, IsTagID: true}
			}
		}
	}
}

// AddNumericTags adds tags that should be treated as numbers.
func AddNumericTags(tagNames []string) {
	for _, tagName := range tagNames {
		name := strings.ToLower(tagName)
		if fm, ok := fieldMap[name]; ok {
			fm.Numeric = true
			fieldMap[name] = fm
		} else {
			fieldMap[name] = FieldInfo{IsTag: true, Numeric: true}
		}
	}
}
