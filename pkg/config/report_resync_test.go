package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/kyverno/policy-reporter/pkg/config"
)

func TestLoadReportResyncPeriod(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		flag    string
		want    time.Duration
		wantErr bool
	}{
		{name: "default", content: "{}", want: 15 * time.Minute},
		{name: "twelve hours", content: "reportResyncPeriod: 12h", want: 12 * time.Hour},
		{name: "disabled", content: "reportResyncPeriod: \"0\"", want: 0},
		{name: "numeric zero", content: "reportResyncPeriod: 0", want: 0},
		{name: "negative", content: "reportResyncPeriod: -1m", wantErr: true},
		{name: "invalid", content: "reportResyncPeriod: invalid", wantErr: true},
		{name: "flag disables", content: "reportResyncPeriod: 12h", flag: "0", want: 0},
		{name: "flag overrides", content: "reportResyncPeriod: \"0\"", flag: "12h", want: 12 * time.Hour},
		{name: "negative flag", content: "{}", flag: "-1m", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "resync.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tc.content), 0o600))
			cmd := createCMD()
			require.NoError(t, cmd.Flags().Set("config", path))
			if tc.flag != "" {
				require.NoError(t, cmd.Flags().Set("report-resync-period", tc.flag))
			}
			cfg, err := config.Load(cmd)
			if tc.wantErr {
				require.ErrorContains(t, err, "reportResyncPeriod")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, cfg.ReportResyncPeriod)
		})
	}
}
