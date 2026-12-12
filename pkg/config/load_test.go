package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	"github.com/kyverno/policy-reporter/pkg/config"
)

func TestLoadMCPOAuth(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(`mcp:
  enabled: true
  oauth:
    enabled: true
    issuer: https://id.example.test
    resourceURL: https://reports.example.test/mcp
    audience: policy-reporter
    scopes: [reports:read]
`), 0o600))
	cmd := createCMD()
	require.NoError(t, cmd.Flags().Set("config", file))
	loaded, err := config.Load(cmd)
	require.NoError(t, err)
	require.True(t, loaded.MCP.Enabled)
	require.True(t, loaded.MCP.OAuth.Enabled)
	require.Equal(t, "https://id.example.test", loaded.MCP.OAuth.Issuer)
	require.Equal(t, "https://reports.example.test/mcp", loaded.MCP.OAuth.ResourceURL)
	require.Equal(t, "policy-reporter", loaded.MCP.OAuth.Audience)
	require.Equal(t, []string{"reports:read"}, loaded.MCP.OAuth.Scopes)
}

func createCMD() *cobra.Command {
	cmd := &cobra.Command{}

	cmd.Flags().StringP("kubeconfig", "k", "", "absolute path to the kubeconfig file")
	cmd.Flags().StringP("config", "c", "", "target configuration file")
	cmd.Flags().IntP("port", "p", 8080, "http port for the optional rest api")
	cmd.Flags().StringP("dbfile", "d", "sqlite-database.db", "path to the SQLite DB File")
	cmd.Flags().BoolP("metrics-enabled", "m", false, "Enable Policy Reporter's Metrics API")
	cmd.Flags().BoolP("rest-enabled", "r", false, "Enable Policy Reporter's REST API")
	cmd.Flags().Bool("profile", false, "Enable application profiling with pprof")
	cmd.Flags().StringP("template-dir", "t", "./templates", "template directory for email reports")
	cmd.Flags().String("lease-name", "policy-reporter", "name of the LeaseLock")
	cmd.Flags().String("pod-name", "policy-reporter", "name of the pod, used for leaderelection")
	cmd.Flags().Duration("report-resync-period", config.DefaultReportResyncPeriod, "report informer resync period")

	return cmd
}

func Test_Load(t *testing.T) {
	t.Parallel()
	cmd := createCMD()

	_ = cmd.Flags().Set("kubeconfig", "./config")
	_ = cmd.Flags().Set("port", "8081")
	_ = cmd.Flags().Set("rest-enabled", "1")
	_ = cmd.Flags().Set("metrics-enabled", "1")
	_ = cmd.Flags().Set("profile", "1")
	_ = cmd.Flags().Set("template-dir", "/app/templates")
	_ = cmd.Flags().Set("dbfile", "")
	_ = cmd.Flags().Set("pod-name", "policy-reporter")
	_ = cmd.Flags().Set("lease-name", "policy-reporter")

	c, err := config.Load(cmd)
	if err != nil {
		t.Errorf("Unexpected Error: %s", err)
	}

	if c.K8sClient.Kubeconfig != "./config" {
		t.Errorf("Unexpected TemplateDir Config: %s", c.K8sClient.Kubeconfig)
	}
	if c.API.Port != 8081 {
		t.Errorf("Unexpected Port Config: %d", c.API.Port)
	}
	if c.REST.Enabled != true {
		t.Errorf("Unexpected REST Config: %v", c.REST.Enabled)
	}
	if c.Metrics.Enabled != true {
		t.Errorf("Unexpected Metrics Config: %v", c.Metrics.Enabled)
	}
	if c.Profiling.Enabled != true {
		t.Errorf("Unexpected Profiling Config: %v", c.Profiling.Enabled)
	}
	if c.Templates.Dir != "/app/templates" {
		t.Errorf("Unexpected TemplateDir Config: %s", c.Templates.Dir)
	}
	if c.DBFile != "sqlite-database.db" {
		t.Errorf("Unexpected DBFile Config: %s", c.DBFile)
	}
}
