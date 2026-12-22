package errors

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"

	"github.com/descope/go-sdk/descope"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc"
)

func setup() context.Context {
	return context.Background()
}

func TestMalformedErrors(t *testing.T) {
	ctx := setup()
	// Error code is too short
	sdkErr := &descope.Error{
		Code:        "123",
		Description: "bla bla",
	}
	serviceErr := ServiceErrorFromSdkError(ctx, sdkErr)
	assert.Equal(t, InternalError, serviceErr.Type)
	// Error code is empty
	sdkErr = &descope.Error{
		Code:        "",
		Description: "bla bla",
	}
	serviceErr = ServiceErrorFromSdkError(ctx, sdkErr)
	assert.Equal(t, InternalError, serviceErr.Type)
	// nil error
	serviceErr = ServiceErrorFromSdkError(ctx, nil)
	assert.Equal(t, InternalError, serviceErr.Type)
}

func TestServiceErrorFromSdkError_NoInfo(t *testing.T) {
	ctx := setup()
	sdkErr := &descope.Error{
		Code:        "9999",
		Description: "blappy bloop",
	}
	expectedType := ServiceErrorType{"E179999", sdkErr.Description, http.StatusInternalServerError}
	// nil info
	serviceErr := ServiceErrorFromSdkError(ctx, sdkErr)
	assert.Equal(t, expectedType, serviceErr.Type)
	// empty info
	sdkErr.Info = make(map[string]any)
	serviceErr = ServiceErrorFromSdkError(ctx, sdkErr)
	assert.Equal(t, expectedType, serviceErr.Type)
}

func TestRetryAfterFromSdkError(t *testing.T) {
	var tests = []struct {
		name       string
		statusCode int
		retryAfter any
		expected   []string
	}{
		{"relayed on 429", http.StatusTooManyRequests, 30, []string{"30"}},
		{"missing on 429", http.StatusTooManyRequests, nil, nil},
		{"zero is not relayed", http.StatusTooManyRequests, 0, nil},
		{"unexpected type is not relayed", http.StatusTooManyRequests, "30", nil},
		{"other statuses are untouched", http.StatusBadRequest, 30, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stream runtime.ServerTransportStream
			ctx := grpc.NewContextWithServerTransportStream(setup(), &stream)
			infoMap := map[string]any{descope.ErrorInfoKeys.HTTPResponseStatusCode: tt.statusCode}
			if tt.retryAfter != nil {
				infoMap[descope.ErrorInfoKeys.RateLimitExceededRetryAfter] = tt.retryAfter
			}
			ServiceErrorFromSdkError(ctx, &descope.Error{Code: "E170429", Description: "Rate limit exceeded", Info: infoMap})
			assert.Equal(t, tt.expected, stream.Header().Get(RetryAfterHeader))
		})
	}
}

func TestErrorMappingFromSdkError(t *testing.T) {
	var tests = []struct {
		statusCode int
		expected   int
	}{
		{http.StatusBadRequest, http.StatusBadRequest},
		{http.StatusUnauthorized, http.StatusUnauthorized},
		{http.StatusForbidden, http.StatusForbidden},
		{http.StatusNotFound, http.StatusNotFound},
		{http.StatusTooManyRequests, http.StatusTooManyRequests},
		{999, http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.statusCode), func(t *testing.T) {
			sdkErr := &descope.Error{
				Code:        "E019999",
				Description: "error description",
				Message:     "details",
				Info:        map[string]any{descope.ErrorInfoKeys.HTTPResponseStatusCode: tt.statusCode},
			}
			serviceErr := ServiceErrorFromSdkError(setup(), sdkErr)
			assert.Equal(t, ServiceErrorType{"E179999", "error description", tt.expected}, serviceErr.Type)
			assert.Equal(t, "details", serviceErr.Message)
			assert.ErrorIs(t, serviceErr, sdkErr)
		})
	}
}

func TestServiceErrorKeepsItsType(t *testing.T) {
	assert.Equal(t, UnknownProject.New("no ID"), ServiceErrorFromSdkError(setup(), UnknownProject.New("no ID")))
}

func TestErrorString(t *testing.T) {
	assert.Equal(t, "[E010008]", ServicePanic.New("").Error())
	assert.Equal(t, "[E011003] Request is invalid", ValidationFailure.New("").Error())
	assert.Equal(t, "[E011003] Request is invalid: no dsl", ValidationFailure.New("no dsl").Error())
	assert.Equal(t, "[E011011] boom [error: boom]", ServiceErrorFromSdkError(setup(), errors.New("boom")).Error()) //nolint:forbidigo // stands for a non Descope error
}
