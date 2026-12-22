package errors

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/descope/authzcache/internal/cctx"
	"github.com/descope/go-sdk/descope"
	"github.com/rs/zerolog"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// codePrefix marks errors relayed by authzcache, in place of the prefix of the Descope service that returned them
const codePrefix = "E17"

// RetryAfterHeader relays Descope's backoff to callers behind the cache
const RetryAfterHeader = "Retry-After"

// ServiceErrorType is a kind of error, with the code and HTTP status that callers receive
type ServiceErrorType struct {
	Code        string
	Description string // empty for internal errors, whose details stay in the logs
	Status      int
}

var (
	UnknownProject      = ServiceErrorType{codePrefix + "2005", "Unknown project id", http.StatusBadRequest}
	CELConditionCompile = ServiceErrorType{codePrefix + "2016", "CEL condition expression is invalid", http.StatusBadRequest}

	// The codes that all Descope APIs share
	ServicePanic      = ServiceErrorType{"E010008", "", http.StatusInternalServerError}
	UntypedError      = ServiceErrorType{"E010009", "Unknown server error", http.StatusInternalServerError}
	BadRequest        = ServiceErrorType{"E011001", "Request is malformed", http.StatusBadRequest}
	ValidationFailure = ServiceErrorType{"E011003", "Request is invalid", http.StatusBadRequest}
	PayloadTooLarge   = ServiceErrorType{"E011005", "Request body is too large", http.StatusRequestEntityTooLarge}
	EndpointNotFound  = ServiceErrorType{"E011006", "Request endpoint not found", http.StatusNotFound}
	InternalError     = ServiceErrorType{"E011011", "", http.StatusInternalServerError}
)

type ServiceError struct {
	Type    ServiceErrorType
	Message string
	cause   error
}

func (t ServiceErrorType) New(message string) ServiceError {
	return ServiceError{Type: t, Message: message}
}

// NewWithLog also writes the error and its cause to the given log event
func (t ServiceErrorType) NewWithLog(event *zerolog.Event, cause error, message string) ServiceError {
	event.Err(t.New(message)).AnErr("cause", cause).Msg(message)
	return ServiceError{Type: t, Message: message, cause: cause}
}

func (e ServiceError) Error() string {
	s := "[" + e.Type.Code + "]"
	switch {
	case e.Type.Description != "" && e.Message != "":
		s += " " + e.Type.Description + ": " + e.Message
	case e.Type.Description != "" || e.Message != "":
		s += " " + e.Type.Description + e.Message
	}
	if e.cause != nil {
		s += " [error: " + e.cause.Error() + "]"
	}
	return s
}

func (e ServiceError) Unwrap() error {
	return e.cause
}

func ServiceErrorFromSdkError(ctx context.Context, err error) ServiceError {
	if de, ok := err.(*descope.Error); ok && len(de.Code) >= 4 {
		status, _ := de.Info[descope.ErrorInfoKeys.HTTPResponseStatusCode].(int)
		switch status {
		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		case http.StatusTooManyRequests:
			setRetryAfter(ctx, de)
		default:
			cctx.Logger(ctx).Error().Msg(fmt.Sprintf("Unknown http status code from SDK: %v\n", status))
			status = http.StatusInternalServerError
		}
		errorType := ServiceErrorType{Code: codePrefix + de.Code[len(de.Code)-4:], Description: de.Description, Status: status}
		return errorType.NewWithLog(cctx.Logger(ctx).Warn(), de, de.Message)
	}
	// got malformed or non descope error
	if err == nil {
		return InternalError.NewWithLog(cctx.Logger(ctx).Error(), nil, "nil error")
	}
	res := InternalError.NewWithLog(cctx.Logger(ctx).Error(), err, err.Error())
	var serviceErr ServiceError
	if errors.As(err, &serviceErr) {
		return serviceErr
	}
	return res
}

// setRetryAfter passes the SDK's parsed Retry-After seconds on as grpc header metadata for the gateway error handler
func setRetryAfter(ctx context.Context, de *descope.Error) {
	seconds, ok := de.Info[descope.ErrorInfoKeys.RateLimitExceededRetryAfter].(int)
	if !ok || seconds <= 0 {
		return
	}
	if err := grpc.SetHeader(ctx, metadata.Pairs(RetryAfterHeader, strconv.Itoa(seconds))); err != nil {
		cctx.Logger(ctx).Warn().Err(err).Msg("Failed to set Retry-After header metadata")
	}
}
