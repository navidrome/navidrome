package nativeapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/navidrome/navidrome/core"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/req"
)

func doInspect(ctx context.Context, ds model.DataStore, id string) (*core.InspectOutput, error) {
	file, err := ds.MediaFile().Get(ctx, id)
	if err != nil {
		return nil, err
	}

	if file.Missing {
		return nil, model.ErrNotFound
	}

	lib, err := ds.Library().Get(ctx, file.LibraryID)
	if err != nil {
		return nil, err
	}

	return core.Inspect(ctx, file.AbsolutePath(), *lib, file.FolderID)
}

func inspect(ds model.DataStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		p := req.Params(r)
		id, err := p.String("id")

		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		output, err := doInspect(ctx, ds, id)
		if errors.Is(err, model.ErrNotFound) {
			slog.WarnContext(ctx, "could not find file", "id", id)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}

		if err != nil {
			slog.ErrorContext(ctx, "Error reading tags", "id", id, "error", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		output.MappedTags = nil
		response, err := json.Marshal(output)
		if err != nil {
			slog.ErrorContext(ctx, "Error marshalling json", "error", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")

		if _, err := w.Write(response); err != nil {
			slog.ErrorContext(ctx, "Error sending response to client", "error", err)
		}
	}
}
