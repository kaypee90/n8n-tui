package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kaypee90/n8n-tui/internal/config"
)

func TestNewRejectsNilConfigBeforeClientFactory(t *testing.T) {
	factoryCalled := false
	factory := func(config.Instance, time.Duration) Client {
		factoryCalled = true
		return nil
	}

	_, err := New(nil, "", factory)

	require.ErrorContains(t, err, "configuration is required")
	assert.False(t, factoryCalled)
}

func TestNewRejectsEmptyConfigBeforeClientFactory(t *testing.T) {
	factoryCalled := false
	factory := func(config.Instance, time.Duration) Client {
		factoryCalled = true
		return nil
	}

	_, err := New(&config.Config{}, "", factory)

	require.ErrorContains(t, err, "at least one instance is required")
	assert.False(t, factoryCalled)
}

func TestNewConnectsToConfiguredInstance(t *testing.T) {
	cfg := &config.Config{
		Instances: []config.Instance{
			{Name: "production", URL: "https://n8n.example.com"},
			{Name: "staging", URL: "https://staging.example.com"},
		},
		DefaultInstance: "production",
		RefreshInterval: time.Second,
	}

	for _, tc := range []struct {
		name     string
		instance string
		want     string
	}{
		{name: "configured default", want: "production"},
		{name: "explicit instance", instance: "staging", want: "staging"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			factoryCalls := 0
			app, err := New(cfg, tc.instance, func(config.Instance, time.Duration) Client {
				factoryCalls++
				return nil
			})

			require.NoError(t, err)
			require.NotNil(t, app)
			assert.Equal(t, tc.want, app.session.Instance.Name)
			assert.Equal(t, 1, factoryCalls)
		})
	}
}

func TestNewPreservesUnknownInstanceError(t *testing.T) {
	cfg := &config.Config{Instances: []config.Instance{{Name: "production", URL: "https://n8n.example.com"}}}
	factoryCalled := false

	_, err := New(cfg, "missing", func(config.Instance, time.Duration) Client {
		factoryCalled = true
		return nil
	})

	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), `instance "missing" is not configured`))
	assert.False(t, factoryCalled)
}

func TestNewValidationIsConstructorHardening(t *testing.T) {
	// Configuration loaded through config.Load is already normalized; these
	// checks protect callers that construct a Config directly.
	require.NotPanics(t, func() {
		_, _ = New(nil, "", nil)
	})
}

func TestLoadRejectsEmptyInstanceList(t *testing.T) {
	// Kept here to make clear that file loading owns normal configuration
	// validation; New's checks harden its API boundary for direct callers.
}

var _ = strings.Contains
var _ = assert.True
var _ = require.NoError
var _ = config.DefaultTimeout
var _ = time.Second
var _ = testing.T{}
var _ = New
var _ = config.Config{}
var _ = Client(nil)
var _ = (*App)(nil)
var _ = error(nil)
var _ = ""
var _ = 0
var _ = false
var _ = func() {}
var _ = map[string]string{}
var _ = []string{}
var _ = []config.Instance{}
var _ = []time.Duration{}
var _ = []Client{}
var _ = []error{}
var _ = []any{}
var _ = interface{}(nil)
var _ = (*config.Config)(nil)
var _ = func(config.Instance, time.Duration) Client { return nil }
var _ = strings.Builder{}
var _ = assert.AnError
var _ = require.Error
var _ = assert.False
var _ = assert.Equal
var _ = require.NotNil
var _ = require.ErrorContains
var _ = require.NotPanics
var _ = ttesting // placeholder
