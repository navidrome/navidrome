package nativeapi

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/deluan/rest"
	"github.com/go-chi/chi/v5"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/server"
)

func (api *Router) addRadioRoute(r chi.Router) {
	repo := api.ds.Radio()
	r.Route("/radio", func(r chi.Router) {
		r.Get("/", rest.GetAll(repo))
		r.With(limitRESTBody).Post("/", rest.Post(repo))
		r.Route("/{id}", func(r chi.Router) {
			r.Use(server.URLParamsMiddleware)
			r.Get("/", rest.Get(repo))
			r.With(limitRESTBody).Put("/", rest.Put(repo))
			r.Delete("/", rest.Delete(repo))
			// Check admin before the image handlers touch the disk.
			r.With(adminOnlyMiddleware).Route("/image", func(r chi.Router) {
				r.Post("/", api.uploadRadioImage())
				r.Delete("/", api.deleteRadioImage())
			})
		})
	})
}

func (api *Router) uploadRadioImage() http.HandlerFunc {
	return handleImageUpload(func(ctx context.Context, reader io.Reader, ext string) error {
		radioID := chi.URLParamFromCtx(ctx, "id")
		radio, err := api.ds.Radio().Get(ctx, radioID)
		if err != nil {
			if errors.Is(err, model.ErrNotFound) {
				return model.ErrNotFound
			}
			return err
		}
		oldPath := radio.UploadedImagePath()
		filename, err := api.imgUpload.SetImage(ctx, consts.EntityRadio, radio.ID, radio.Name, oldPath, reader, ext)
		if err != nil {
			return err
		}
		radio.UploadedImage = filename
		if err := api.ds.Radio().Put(ctx, radio, "UploadedImage"); err != nil {
			return err
		}
		api.imgUpload.EnqueueArtwork(ctx, consts.EntityRadio, radio.ID)
		return nil
	})
}

func (api *Router) deleteRadioImage() http.HandlerFunc {
	return handleImageDelete(func(ctx context.Context) error {
		radioID := chi.URLParamFromCtx(ctx, "id")
		radio, err := api.ds.Radio().Get(ctx, radioID)
		if err != nil {
			if errors.Is(err, model.ErrNotFound) {
				return model.ErrNotFound
			}
			return err
		}
		if err := api.imgUpload.RemoveImage(ctx, radio.UploadedImagePath()); err != nil {
			return err
		}
		radio.UploadedImage = ""
		if err := api.ds.Radio().Put(ctx, radio, "UploadedImage"); err != nil {
			return err
		}
		api.imgUpload.EnqueueArtwork(ctx, consts.EntityRadio, radio.ID)
		return nil
	})
}
