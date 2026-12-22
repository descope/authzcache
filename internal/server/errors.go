package server

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/descope/authzcache/internal/cctx"
	se "github.com/descope/authzcache/pkg/authzcache/errors"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var wrongTypeRegex = regexp.MustCompile(`invalid value for ([A-Za-z0-9_]+) type`)

// errorBody is the error format of all Descope APIs, which the SDKs parse
type errorBody struct {
	ErrorCode        string `json:"errorCode,omitempty"`
	ErrorDescription string `json:"errorDescription,omitempty"`
	ErrorMessage     string `json:"errorMessage,omitempty"`
	Message          string `json:"message,omitempty"` // deprecated, kept for older callers
}

func writeError(ctx context.Context, _ *runtime.ServeMux, marshaler runtime.Marshaler, w http.ResponseWriter, r *http.Request, err error) {
	var serviceErr se.ServiceError
	fromAPI := errors.As(err, &serviceErr)
	if !fromAPI {
		serviceErr = gatewayError(r, err)
	}
	body := errorBody{ErrorCode: serviceErr.Type.Code, ErrorDescription: serviceErr.Type.Description, ErrorMessage: serviceErr.Message}
	if fromAPI {
		body.Message = serviceErr.Message
	}
	if body.ErrorDescription == "" {
		body.ErrorDescription = "Internal server error"
	}
	if !fromAPI || serviceErr.Type.Description == "" {
		cctx.Logger(ctx).Warn().Err(err).
			Str("method", r.Method).
			Str("path", r.URL.Path).
			Bool("internal_error", serviceErr.Type == se.UntypedError).
			Msg("Request failed")
	}

	if md, ok := runtime.ServerMetadataFromContext(ctx); ok {
		if values := md.HeaderMD.Get(se.RetryAfterHeader); len(values) > 0 {
			w.Header().Set(se.RetryAfterHeader, values[0])
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(serviceErr.Type.Status)
	buf, err := marshaler.Marshal(body)
	if err == nil {
		_, err = w.Write(buf)
	}
	if err != nil {
		cctx.Logger(ctx).Err(err).Msg("Failed to write response body") // notest
	}
}

// gatewayError describes a request that was rejected before it reached the API
func gatewayError(r *http.Request, err error) se.ServiceError {
	st := status.Convert(err)
	switch st.Code() {
	case codes.InvalidArgument:
		message := ""
		if matches := wrongTypeRegex.FindStringSubmatch(st.Message()); matches != nil {
			message = "Unexpected value for field of type " + matches[1]
		}
		if strings.HasPrefix(st.Message(), "invalid character ") {
			message = "Request body must be valid json"
		}
		return se.BadRequest.New(message)
	case codes.ResourceExhausted:
		return se.PayloadTooLarge.New(st.Message())
	case codes.NotFound:
		return se.EndpointNotFound.New("The path " + r.URL.Path + " is invalid or doesn't support " + r.Method + " requests")
	default:
		return se.UntypedError.New("")
	}
}

// writeRoutingError answers a wrong method like an unknown path
func writeRoutingError(ctx context.Context, mux *runtime.ServeMux, marshaler runtime.Marshaler, w http.ResponseWriter, r *http.Request, httpStatus int) {
	if httpStatus == http.StatusMethodNotAllowed {
		httpStatus = http.StatusNotFound
	}
	runtime.DefaultRoutingErrorHandler(ctx, mux, marshaler, w, r, httpStatus)
}
