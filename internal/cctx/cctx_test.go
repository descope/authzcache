package cctx

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
)

func TestProjectID(t *testing.T) {
	assert.Equal(t, "unknown", ProjectID(t.Context()))
	assert.Equal(t, "P1", ProjectID(AddProjectID(t.Context(), "P1")))
}

func TestGoLogsAPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := &strings.Builder{}
		Go(zerolog.New(logs).WithContext(t.Context()), func(context.Context) { panic("boom") })
		synctest.Wait()
		assert.Contains(t, logs.String(), `"recovery_panic":"boom"`)
		assert.Contains(t, logs.String(), `"GID":"`)
	})
}
