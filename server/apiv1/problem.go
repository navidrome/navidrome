package apiv1

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/navidrome/navidrome/core/apiauth"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/model"
)

const problemContentType = "application/problem+json"

type clientError struct {
	err    error
	detail string
}

func (e *clientError) Error() string { return e.detail }
func (e *clientError) Unwrap() error { return e.err }

// ClientError marks detail as safe to show clients; err still decides the status and code.
func ClientError(err error, detail string) error {
	return &clientError{err: err, detail: detail}
}

// scopeError names the scope an operation requires, for the insufficient_scope challenge.
type scopeError struct {
	scope string
}

func (e *scopeError) Error() string { return "insufficient scope" }

const tooLargeDetail = "request body too large"

func tooLarge(err error) bool {
	return errors.As(err, new(*http.MaxBytesError))
}

type fieldErrors struct {
	fields []ValidationError
}

func (e *fieldErrors) Error() string { return "validation failed" }
func (e *fieldErrors) Unwrap() error { return model.ErrValidation }

// rule is a validation message. Only a constant converts to it implicitly, so a message never echoes a request.
type rule string

func (r rule) Error() string { return string(r) }

func validationFailed(fields ...ValidationError) error {
	return &fieldErrors{fields: fields}
}

func writeProblem(w http.ResponseWriter, r *http.Request, err error) {
	status, code := classifyError(err)
	if status == http.StatusInternalServerError {
		slog.ErrorContext(r.Context(), "API v1: unexpected error", "path", r.URL.Path, "error", err)
		writeProblemStatus(w, r, status, code, "")
		return
	}
	slog.DebugContext(r.Context(), "API v1: request failed", "path", r.URL.Path, "status", status, "code", code, "error", err)
	if se, ok := errors.AsType[*scopeError](err); ok {
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer error="insufficient_scope", scope=%q`, se.scope))
	}
	var detail string
	if ce, ok := errors.AsType[*clientError](err); ok {
		detail = ce.detail
	}
	if fe, ok := errors.AsType[*fieldErrors](err); ok {
		writeProblemStatus(w, r, status, code, detail, fe.fields...)
		return
	}
	writeProblemStatus(w, r, status, code, detail)
}

func classifyError(err error) (int, ProblemCode) {
	switch {
	case tooLarge(err):
		return http.StatusRequestEntityTooLarge, ProblemCodePayloadTooLarge
	case errors.As(err, new(*scopeError)):
		return http.StatusForbidden, ProblemCodeInsufficientScope
	case errors.Is(err, auth.ErrSetupComplete):
		return http.StatusConflict, ProblemCodeSetupComplete
	case errors.Is(err, apiauth.ErrPasswordManagedExternally):
		return http.StatusConflict, ProblemCodePasswordManagedExternally
	case errors.Is(err, model.ErrNotFound):
		return http.StatusNotFound, ProblemCodeNotFound
	case errors.Is(err, model.ErrNotAuthorized):
		return http.StatusForbidden, ProblemCodeForbidden
	case errors.Is(err, model.ErrInvalidAuth), errors.Is(err, model.ErrExpired):
		return http.StatusUnauthorized, ProblemCodeUnauthorized
	case errors.Is(err, model.ErrValidation):
		return http.StatusBadRequest, ProblemCodeValidation
	case errors.Is(err, model.ErrNotAvailable):
		return http.StatusServiceUnavailable, ProblemCodeUnavailable
	}
	return http.StatusInternalServerError, ProblemCodeInternal
}

func writeProblemStatus(w http.ResponseWriter, r *http.Request, status int, code ProblemCode, detail string, fieldErrors ...ValidationError) {
	p := Problem{Title: http.StatusText(status), Status: status, Code: code}
	if detail != "" {
		p.Detail = &detail
	}
	if len(fieldErrors) > 0 {
		p.Errors = &fieldErrors
	}
	if status == http.StatusInternalServerError {
		if ref := referenceIDFrom(r.Context()); ref != "" {
			p.ReferenceId = &ref
		}
	}
	// Every 401 carries a Bearer challenge; callers may set a more specific one first.
	if status == http.StatusUnauthorized && w.Header().Get("WWW-Authenticate") == "" {
		challenge := "Bearer"
		if _, sent := bearerToken(r); sent {
			challenge = `Bearer error="invalid_token"`
		}
		w.Header().Set("WWW-Authenticate", challenge)
	}
	w.Header().Set("Content-Type", problemContentType)
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(p); err != nil {
		slog.WarnContext(r.Context(), "API v1: could not write problem response", "error", err)
	}
}

func bindingErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
	var fieldErrs []ValidationError
	var required *RequiredParamError
	var invalid *InvalidParamFormatError
	var tooMany *TooManyValuesForParamError
	var unmarshal *UnmarshalingParamError
	switch {
	case errors.As(err, &required):
		fieldErrs = append(fieldErrs, ValidationError{Field: required.ParamName, Message: "is required"})
	case errors.As(err, &invalid):
		fieldErrs = append(fieldErrs, ValidationError{Field: invalid.ParamName, Message: "has an invalid value"})
	case errors.As(err, &tooMany):
		fieldErrs = append(fieldErrs, ValidationError{Field: tooMany.ParamName, Message: "expected a single value"})
	case errors.As(err, &unmarshal):
		fieldErrs = append(fieldErrs, ValidationError{Field: unmarshal.ParamName, Message: "has an invalid value"})
	}
	writeProblemStatus(w, r, http.StatusBadRequest, ProblemCodeValidation, "invalid request parameters", fieldErrs...)
}
