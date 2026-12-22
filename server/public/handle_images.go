package public

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/navidrome/navidrome/core/artwork"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/server/imghttp"
	"github.com/navidrome/navidrome/utils/req"
)

func (pub *Router) handleImages(w http.ResponseWriter, r *http.Request) {
	// If context is already canceled, discard request without further processing
	if r.Context().Err() != nil {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	p := req.Params(r)
	id, _ := p.String(":id")
	if id == "" {
		slog.WarnContext(r.Context(), "No id provided")
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}

	artId, err := decodeArtworkID(id)
	if err != nil {
		slog.ErrorContext(r.Context(), "Error decoding artwork id", "id", id, "error", err)
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	// The token is the authorization, so the entity check must ask "is it still there", not
	// "may this user see it" -- the latter would hide a shared private playlist.
	ctx = request.WithUser(ctx, model.User{IsAdmin: true})
	size := p.IntOr("size", 0)
	square := p.BoolOr("square", false)

	img, err := pub.artwork.Get(ctx, artId, size, square)
	switch {
	case errors.Is(err, context.Canceled):
		return
	case errors.Is(err, model.ErrNotFound):
		slog.WarnContext(r.Context(), "Couldn't find coverArt", "id", id, "error", err)
		http.Error(w, "Artwork not found", http.StatusNotFound)
		return
	case errors.Is(err, artwork.ErrUnavailable):
		slog.DebugContext(r.Context(), "Item does not have artwork", "id", id, "error", err)
		http.Error(w, "Artwork not found", http.StatusNotFound)
		return
	case err != nil:
		slog.ErrorContext(r.Context(), "Error retrieving coverArt", "id", id, "error", err)
		http.Error(w, "Error retrieving coverArt", http.StatusInternalServerError)
		return
	}

	defer img.Close()
	if imghttp.WriteImageHeaders(w, r, img, artId.Hash) {
		return
	}
	if err := imghttp.WriteImage(w, r, img); err != nil {
		slog.WarnContext(ctx, "Error sending image", "error", err)
		http.Error(w, "Error sending image", http.StatusInternalServerError)
	}
}

func decodeArtworkID(tokenString string) (model.ArtworkID, error) {
	token, err := auth.PublicTokenAuth.Decode(tokenString)
	if err != nil {
		return model.ArtworkID{}, err
	}
	if token == nil {
		return model.ArtworkID{}, errors.New("unauthorized")
	}
	c := auth.ClaimsFromToken(token)
	if c.ID == "" {
		return model.ArtworkID{}, errors.New("required claim \"id\" not found")
	}
	artID, err := model.ParseArtworkID(c.ID)
	if err == nil {
		return artID, nil
	}
	// Try to default to mediafile artworkId (if used with a mediafileShare token)
	return model.ParseArtworkID("mf-" + c.ID)
}
