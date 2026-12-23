package nativeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"path"
	"strings"
	"sync"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/resources"
)

type translation struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Data      string `json:"data"`
	TermCount int    `json:"termCount"`
}

func newTranslationRepository() rest.Repository[translation] {
	return &translationRepository{}
}

type translationRepository struct{}

func (r *translationRepository) Read(_ context.Context, id string) (*translation, error) {
	translations, _ := loadTranslations()
	if t, ok := translations[id]; ok {
		return &t, nil
	}
	return nil, rest.ErrNotFound
}

// Count simple implementation, does not support any `options`
func (r *translationRepository) Count(context.Context, ...rest.QueryOptions) (int64, error) {
	_, count := loadTranslations()
	return count, nil
}

// ReadAll leaves Data empty to keep the list small, and ignores all `options`
func (r *translationRepository) ReadAll(context.Context, ...rest.QueryOptions) ([]translation, error) {
	translations, _ := loadTranslations()
	var result []translation
	for _, t := range translations {
		t.Data = ""
		result = append(result, t)
	}
	return result, nil
}

var loadTranslations = sync.OnceValues(func() (map[string]translation, int64) {
	translations := make(map[string]translation)
	fsys := resources.FS()
	dir, err := fsys.Open(consts.I18nFolder)
	if err != nil {
		slog.Error("Error opening translation folder", "error", err)
		return translations, 0
	}
	files, err := dir.(fs.ReadDirFile).ReadDir(-1)
	if err != nil {
		slog.Error("Error reading translation folder", "error", err)
		return translations, 0
	}
	var languages []string
	for _, f := range files {
		t, err := loadTranslation(fsys, f.Name())
		if err != nil {
			slog.Error("Error loading translation file", "file", f.Name(), "error", err)
			continue
		}
		translations[t.ID] = t
		languages = append(languages, t.ID)
	}
	slog.Info("Loaded translations", "languages", languages)
	return translations, int64(len(translations))
})

func loadTranslation(fsys fs.FS, fileName string) (translation translation, err error) {
	// Get id and full path
	name := path.Base(fileName)
	id := strings.TrimSuffix(name, path.Ext(name))
	filePath := path.Join(consts.I18nFolder, name)

	// Load translation from json file
	file, err := fsys.Open(filePath)
	if err != nil {
		return translation, err
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return translation, err
	}
	var out map[string]any
	if err = json.Unmarshal(data, &out); err != nil {
		return translation, err
	}

	// Compress JSON
	buf := new(bytes.Buffer)
	if err = json.Compact(buf, data); err != nil {
		return translation, err
	}

	translation.Data = buf.String()
	translation.Name = out["languageName"].(string)
	translation.ID = id
	translation.TermCount = countTranslatedTerms(out)
	return translation, nil
}

// countTranslatedTerms counts non-empty leaf values, matching the UI's notion of a translated term
func countTranslatedTerms(obj map[string]any) int {
	count := 0
	for _, v := range obj {
		switch v := v.(type) {
		case map[string]any:
			count += countTranslatedTerms(v)
		case string:
			if v != "" {
				count++
			}
		default:
			count++
		}
	}
	return count
}

var _ rest.Repository[translation] = (*translationRepository)(nil)
