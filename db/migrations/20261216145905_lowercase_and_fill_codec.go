package migrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pressly/goose/v3"
)

func init() {
	goose.AddMigrationContext(upLowercaseAndFillCodec, downLowercaseAndFillCodec)
}

func upLowercaseAndFillCodec(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `UPDATE media_file SET codec = lower(codec) WHERE codec <> lower(codec)`); err != nil {
		return fmt.Errorf("lowercasing codecs: %w", err)
	}
	// Same mapping as MediaFile.inferCodecFromSuffix, which AudioCodec already returned for these rows.
	if _, err := tx.ExecContext(ctx, `
		UPDATE media_file SET codec = CASE lower(suffix)
			WHEN 'mp3' THEN 'mp3' WHEN 'mpga' THEN 'mp3'
			WHEN 'mp2' THEN 'mp2'
			WHEN 'ogg' THEN 'vorbis' WHEN 'oga' THEN 'vorbis'
			WHEN 'opus' THEN 'opus'
			WHEN 'mpc' THEN 'mpc'
			WHEN 'wma' THEN 'wma'
			WHEN 'flac' THEN 'flac'
			WHEN 'wav' THEN 'pcm' WHEN 'aif' THEN 'pcm' WHEN 'aiff' THEN 'pcm' WHEN 'aifc' THEN 'pcm'
			WHEN 'ape' THEN 'ape'
			WHEN 'wv' THEN 'wv' WHEN 'wvp' THEN 'wv'
			WHEN 'tta' THEN 'tta'
			WHEN 'tak' THEN 'tak'
			WHEN 'shn' THEN 'shn'
			WHEN 'dsf' THEN 'dsd' WHEN 'dff' THEN 'dsd'
			WHEN 'm4a' THEN CASE WHEN coalesce(bit_depth, 0) > 0 THEN 'alac' ELSE 'aac' END
			WHEN 'm4b' THEN 'aac' WHEN 'm4p' THEN 'aac' WHEN 'm4r' THEN 'aac'
			ELSE codec
		END
		WHERE codec = ''`); err != nil {
		return fmt.Errorf("filling codecs from suffix: %w", err)
	}
	if err := rewriteColumn(ctx, tx, "playlist", "rules", lowercaseCodecRules); err != nil {
		return fmt.Errorf("lowercasing codec rules: %w", err)
	}
	return nil
}

// lowercaseCodecRules lowercases codec values in smart playlist rules, since is/isNot compare case-sensitively.
func lowercaseCodecRules(s string) (string, bool) {
	var root map[string]any
	if err := json.Unmarshal([]byte(s), &root); err != nil {
		return s, false
	}
	if !lowercaseCodecNode(root) {
		return s, false
	}
	out, err := json.Marshal(root)
	if err != nil {
		return s, false
	}
	return string(out), true
}

func lowercaseCodecNode(node any) bool {
	changed := false
	switch v := node.(type) {
	case map[string]any:
		for k, val := range v {
			if strings.EqualFold(k, "codec") {
				if n, ok := lowercaseCodecValue(val); ok {
					v[k] = n
					changed = true
				}
				continue
			}
			if lowercaseCodecNode(val) {
				changed = true
			}
		}
	case []any:
		for _, item := range v {
			if lowercaseCodecNode(item) {
				changed = true
			}
		}
	}
	return changed
}

func lowercaseCodecValue(val any) (any, bool) {
	switch v := val.(type) {
	case string:
		if l := strings.ToLower(v); l != v {
			return l, true
		}
	case []any:
		changed := false
		for i, item := range v {
			if s, ok := item.(string); ok && strings.ToLower(s) != s {
				v[i] = strings.ToLower(s)
				changed = true
			}
		}
		return v, changed
	}
	return val, false
}

func downLowercaseAndFillCodec(context.Context, *sql.Tx) error {
	return nil
}
