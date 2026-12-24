package model

import (
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/navidrome/navidrome/conf"
	"golang.org/x/text/unicode/norm"
)

// LyricsTiming tells how precisely lyrics follow the song. It is empty when there are no lyrics.
type LyricsTiming string

const (
	LyricsTimingPlain LyricsTiming = "plain" // no times
	LyricsTimingLine  LyricsTiming = "line"  // a time per line
	LyricsTimingWord  LyricsTiming = "word"  // a time per word
)

// Timing returns the most precise timing of the lyrics in the list.
func (ll LyricList) Timing() LyricsTiming {
	var timing LyricsTiming
	for _, l := range ll {
		if slices.ContainsFunc(l.Line, func(line Line) bool { return len(line.Cue) > 0 }) {
			return LyricsTimingWord
		}
		if l.Synced {
			timing = LyricsTimingLine
		} else if timing == "" {
			timing = LyricsTimingPlain
		}
	}
	return timing
}

// LyricsSources returns the sources in LyricsPriority, in order.
func LyricsSources() []string {
	var res []string
	for p := range strings.SplitSeq(conf.Server().LyricsPriority, ",") {
		if p = strings.TrimSpace(p); p != "" {
			res = append(res, p)
		}
	}
	return res
}

// IsEmbeddedLyrics reports whether a source in LyricsPriority is the lyrics in the track's tags.
func IsEmbeddedLyrics(source string) bool {
	return strings.EqualFold(source, "embedded")
}

// IsLyricsFileSuffix reports whether a source in LyricsPriority is a sidecar suffix, like ".lrc".
func IsLyricsFileSuffix(source string) bool {
	return strings.HasPrefix(source, ".")
}

// FindLyricsFile returns the name in files that is the track's sidecar for suffix. It matches loosely, as the
// filesystem may do.
func FindLyricsFile(files []string, mediaPath, suffix string) (string, bool) {
	name := norm.NFC.String(path.Base(strings.TrimSuffix(mediaPath, path.Ext(mediaPath)) + suffix))
	i := slices.IndexFunc(files, func(f string) bool { return strings.EqualFold(norm.NFC.String(f), name) })
	if i < 0 {
		return "", false
	}
	return files[i], true
}

// ResolveLyricsTiming returns the timing of the lyrics that LyricsPriority picks for a track, leaving out plugins.
// lyricsFiles is Folder.LyricsFiles as JSON, and embedded is the timing of the lyrics in the track's tags.
func ResolveLyricsTiming(mediaPath, lyricsFiles, embedded string) string {
	var timings map[string]string
	if lyricsFiles != "{}" {
		// Bad JSON leaves no sidecars: an error here would fail the whole query.
		_ = json.Unmarshal([]byte(lyricsFiles), &timings)
	}
	files := slices.Sorted(maps.Keys(timings))
	for _, source := range LyricsSources() {
		timing := ""
		if IsEmbeddedLyrics(source) {
			timing = embedded
		} else if len(files) > 0 && IsLyricsFileSuffix(source) {
			name, _ := FindLyricsFile(files, mediaPath, source)
			timing = timings[name]
		}
		if timing != "" {
			return timing
		}
	}
	return ""
}
