package model

import (
	"path/filepath"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
)

// UploadedImagePath returns the absolute filesystem path for a manually uploaded entity cover
// image. It returns "" unless filename is a plain file name, so it can't leave the artwork folder.
func UploadedImagePath(entityType, filename string) string {
	if !isPlainFileName(filename) {
		return ""
	}
	return filepath.Join(conf.Server().DataFolder.String(), consts.ArtworkFolder, entityType, filename)
}

func isPlainFileName(name string) bool {
	return name != "." && filepath.IsLocal(name) && filepath.Base(name) == name
}
