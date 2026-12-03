package tui

import (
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

	require.ErrorContains(t, err, `instance "missing" is not configured`)
	assert.False(t, factoryCalled)
}

func TestNewRejectsNilConfigWithoutPanic(t *testing.T) {
	require.NotPanics(t, func() {
		_, _ = New(nil, "", nil)
	})
}
