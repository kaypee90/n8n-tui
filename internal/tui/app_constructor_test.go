package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/kaypee90/n8n-tui/internal/config"
)

func TestNewRejectsInvalidConfigBeforeBuildingClient(t *testing.T) {
	tests := []struct {
		name string
		cfg  *config.Config
		want string
	}{
		{
			name: "nil config",
			cfg:  nil,
			want: "configuration is required",
		},
		{
			name: "no configured instances",
			cfg:  &config.Config{},
			want: "at least one instance is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			factoryCalled := false
			_, err := New(tt.cfg, "", func(config.Instance, time.Duration) Client {
				factoryCalled = true
				return nil
			})

			require.EqualError(t, err, tt.want)
			require.False(t, factoryCalled, "invalid config must be rejected before client construction")
		})
	}
}

func TestNewPreservesConfiguredInstanceSelection(t *testing.T) {
	cfg := &config.Config{
		Instances: []config.Instance{
			{Name: "primary", URL: "https://primary.example"},
			{Name: "backup", URL: "https://backup.example"},
		},
		DefaultInstance: "primary",
	}

	for _, tt := range []struct {
		name     string
		instance string
		want     string
	}{
		{name: "default instance", instance: "", want: "primary"},
		{name: "explicit instance", instance: "backup", want: "backup"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			app, err := New(cfg, tt.instance, func(config.Instance, time.Duration) Client {
				calls++
				return nil
			})

			require.NoError(t, err)
			require.Equal(t, 1, calls)
			require.Equal(t, tt.want, app.session.Instance.Name)
		})
	}
}

func TestNewUnknownInstanceDoesNotBuildClient(t *testing.T) {
	cfg := &config.Config{
		Instances: []config.Instance{{Name: "primary", URL: "https://primary.example"}},
	}
	factoryCalled := false

	_, err := New(cfg, "missing", func(config.Instance, time.Duration) Client {
		factoryCalled = true
		return nil
	})

	require.Error(t, err)
	require.True(t, strings.Contains(err.Error(), `instance "missing" is not configured`))
	require.False(t, factoryCalled, "unknown instance must be rejected before client construction")
}

func TestNewRejectsEmptyConfigLoadedThroughConfigLoad(t *testing.T) {
	path := t.TempDir() + "/config.yaml"
	require.NoError(t, os.WriteFile(path, []byte("instances: []\n"), 0o600))

	_, err := config.Load(path)
	require.Error(t, err)
	require.Contains(t, err.Error(), "at least one instance is required")
}
