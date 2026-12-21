package apiv1

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/navidrome/navidrome/core/artwork"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/server/imghttp"
	"github.com/navidrome/navidrome/utils/req"
)

// imageTypes is the Image type of each artwork kind API v1 serves.
var imageTypes = map[model.Kind]ImageType{
	model.KindAlbumArtwork:     ImageTypeFront,
	model.KindMediaFileArtwork: ImageTypeFront,
	model.KindDiscArtwork:      ImageTypeDisc,
	model.KindArtistArtwork:    ImageTypePortrait,
}

// toImage maps an item's artwork id and hydrated image state; nil means the server knows the item has none.
func toImage(artID model.ArtworkID, img model.ItemImage) *Image {
	typ, ok := imageTypes[artID.Kind]
	if !ok || artID.ID == "" || img.ImageAbsent {
		return nil
	}
	out := &Image{
		Id: artID.String(), Type: typ,
		Width: nullable(img.ImageWidth), Height: nullable(img.ImageHeight),
		DominantColor: nullable(img.DominantColor), ThumbHash: nullable(img.ThumbHash),
	}
	if artID.Kind == model.KindDiscArtwork {
		if _, disc, err := model.ParseDiscArtworkID(artID.ID); err == nil {
			out.Disc = &disc
		}
	}
	return out
}

// toImages lists an item's images, primary first. Navidrome keeps only the primary.
func toImages(primary *Image) []Image {
	if primary == nil {
		return []Image{}
	}
	return []Image{*primary}
}

// visibleImage parses id, answering not found unless API v1 serves its kind and the caller can see its item.
func visibleImage(ctx context.Context, ds model.DataStore, id string) (model.ArtworkID, error) {
	artID, err := model.ParseArtworkID(id)
	if _, served := imageTypes[artID.Kind]; err != nil || !served || !artwork.EntityExists(ctx, ds, artID) {
		return artID, model.ErrNotFound
	}
	return artID, nil
}

// getImage is routed by hand, as the image handlers of the other APIs are: it writes bytes, not JSON.
// The gate has already validated size and fit.
func (rt *Router) getImage(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	artID, err := visibleImage(ctx, rt.ds, chi.URLParam(r, "id"))
	if err != nil {
		writeProblem(w, r, err)
		return
	}
	p := req.Params(r)
	size := p.IntOr("size", 0)
	img, err := rt.artwork.Get(ctx, artID, size, size > 0 && p.StringOr("fit", "") == "cover")
	switch {
	case errors.Is(err, context.Canceled):
		return
	case errors.Is(err, artwork.ErrUnavailable):
		err = model.ErrNotFound
	}
	if err != nil {
		writeProblem(w, r, err)
		return
	}
	defer img.Close()
	if imghttp.WriteImageHeaders(w, r, img, artID.Hash, imghttp.Private) {
		return
	}
	if err := imghttp.WriteImage(w, r, img); err != nil {
		writeProblem(w, r, err)
	}
}
