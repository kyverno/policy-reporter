package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kyverno/policy-reporter/pkg/config"
)

func TestLoadPeriodicSyncInterval(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		want    int
		wantErr bool
	}{
		{name: "disabled without interval", content: "periodicSync:\n  enabled: false\n", want: 0},
		{name: "enabled", content: "periodicSync:\n  enabled: true\n  interval: 30\n", want: 30},
		{name: "enabled without interval", content: "periodicSync:\n  enabled: true\n", wantErr: true},
		{name: "enabled with zero interval", content: "periodicSync:\n  enabled: true\n  interval: 0\n", wantErr: true},
		{name: "enabled with negative interval", content: "periodicSync:\n  enabled: true\n  interval: -5\n", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tc.content), 0o600))
			cmd := createCMD()
			require.NoError(t, cmd.Flags().Set("config", path))
			cfg, err := config.Load(cmd)
			if tc.wantErr {
				require.ErrorContains(t, err, "periodicSync.interval")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, cfg.PeriodicSync.Interval)
		})
	}
}
