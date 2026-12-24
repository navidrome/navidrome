package migrations

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/pressly/goose/v3"
)

func init() {
	goose.AddMigrationContext(upLowercaseAndFillCodec, downLowercaseAndFillCodec)
}

func upLowercaseAndFillCodec(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `UPDATE media_file SET codec = lower(codec) WHERE codec <> lower(codec)`); err != nil {
		return fmt.Errorf("lowercasing codecs: %w", err)
	}
	// Same mapping as codecFromSuffix in model/metadata, except m4a: old scans gave AAC a bit depth of 16,
	// so only a high bit depth or a lossless bit rate (kbps) marks ALAC.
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
			WHEN 'm4a' THEN CASE WHEN coalesce(bit_depth, 0) > 16 OR bit_rate > 500 THEN 'alac' ELSE 'aac' END
			WHEN 'm4b' THEN 'aac' WHEN 'm4p' THEN 'aac' WHEN 'm4r' THEN 'aac'
			ELSE codec
		END
		WHERE codec = ''`); err != nil {
		return fmt.Errorf("filling codecs from suffix: %w", err)
	}
	return nil
}

func downLowercaseAndFillCodec(context.Context, *sql.Tx) error {
	return nil
}
