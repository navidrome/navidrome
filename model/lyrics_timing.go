package model

import (
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"unicode"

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

// LyricsFileKey returns the same key for names that a filesystem may take as equal: it ignores case and Unicode form.
func LyricsFileKey(name string) string {
	return strings.Map(func(r rune) rune {
		// The smallest rune of the folding orbit, to agree with strings.EqualFold
		lowest := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			lowest = min(lowest, f)
		}
		return lowest
	}, norm.NFC.String(name))
}

// ResolveLyricsTiming returns the timing of the lyrics that LyricsPriority picks for a track, leaving out plugins.
// lyricsFiles is Folder.LyricsFiles as JSON, and embedded is the timing of the lyrics in the track's tags.
func ResolveLyricsTiming(mediaPath, lyricsFiles, embedded string) string {
	timings := timingsByName(lyricsFiles)
	stem := strings.TrimSuffix(path.Base(mediaPath), path.Ext(mediaPath))
	for _, source := range LyricsSources() {
		timing := ""
		if IsEmbeddedLyrics(source) {
			timing = embedded
		} else if len(timings) > 0 && IsLyricsFileSuffix(source) {
			var ok bool
			if timing, ok = timings[stem+source]; !ok {
				timing = timings[LyricsFileKey(stem+source)]
			}
		}
		if timing != "" {
			return timing
		}
	}
	return ""
}

type parsedLyricsFiles struct {
	json    string
	timings map[string]string
}

// A query resolves one track at a time, so parsing a big folder for each of its tracks would be quadratic.
// The size of the JSON picks the slot, which keeps a few big folders in the cache at once.
var parsedLyricsFilesCache [16]atomic.Pointer[parsedLyricsFiles]

// timingsByName reads Folder.LyricsFiles from JSON, with each timing under the file name and its LyricsFileKey.
func timingsByName(lyricsFiles string) map[string]string {
	if lyricsFiles == "{}" {
		return nil
	}
	slot := &parsedLyricsFilesCache[len(lyricsFiles)%len(parsedLyricsFilesCache)]
	if p := slot.Load(); p != nil && p.json == lyricsFiles {
		return p.timings
	}
	var timings map[string]string
	// Bad JSON leaves no sidecars: an error here would fail the whole query.
	_ = json.Unmarshal([]byte(lyricsFiles), &timings)
	for _, name := range slices.Sorted(maps.Keys(timings)) {
		key := LyricsFileKey(name)
		if _, exact := timings[key]; !exact {
			timings[key] = timings[name]
		}
	}
	slot.Store(&parsedLyricsFiles{json: lyricsFiles, timings: timings})
	return timings
}
