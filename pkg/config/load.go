package config

import (
	"fmt"
	"log"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/kyverno/policy-reporter/pkg/email"
)

func Load(cmd *cobra.Command) (*Config, error) {
	v := viper.New()
	v.SetConfigType("yaml") // Set config type explicitly
	v.SetConfigFile("")     // Don't watch for file changes

	v.SetDefault("leaderElection.releaseOnCancel", true)
	v.SetDefault("leaderElection.leaseDuration", 15)
	v.SetDefault("leaderElection.renewDeadline", 10)
	v.SetDefault("leaderElection.retryPeriod", 2)
	v.SetDefault("reportResyncPeriod", DefaultReportResyncPeriod)

	cfgFile := ""

	configFlag := cmd.Flags().Lookup("config")
	if configFlag != nil {
		cfgFile = configFlag.Value.String()
	}

	if cfgFile != "" {
		v.SetConfigFile(cfgFile)
	} else {
		v.AddConfigPath(".")
		v.SetConfigName("config")
	}

	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	if err := v.ReadInConfig(); err != nil {
		log.Printf("[INFO] No configuration file found: %v\n", err)
	}

	if flag := cmd.Flags().Lookup("worker"); flag != nil {
		v.BindPFlag("worker", flag)
	}

	if flag := cmd.Flags().Lookup("report-resync-period"); flag != nil {
		v.BindPFlag("reportResyncPeriod", flag)
	}

	if flag := cmd.Flags().Lookup("kubeconfig"); flag != nil {
		v.BindPFlag("k8sClient.kubeconfig", flag)
	}

	if flag := cmd.Flags().Lookup("qps"); flag != nil {
		v.BindPFlag("k8sClient.qps", flag)
	}

	if flag := cmd.Flags().Lookup("burst"); flag != nil {
		v.BindPFlag("k8sClient.burst", flag)
	}

	if flag := cmd.Flags().Lookup("port"); flag != nil {
		v.BindPFlag("api.port", flag)
	}

	if flag := cmd.Flags().Lookup("rest-enabled"); flag != nil {
		v.BindPFlag("rest.enabled", flag)
	}

	if flag := cmd.Flags().Lookup("mcp-enabled"); flag != nil {
		v.BindPFlag("mcp.enabled", flag)
	}

	if flag := cmd.Flags().Lookup("mcp-port"); flag != nil {
		v.BindPFlag("mcp.port", flag)
	}

	if flag := cmd.Flags().Lookup("metrics-enabled"); flag != nil {
		v.BindPFlag("metrics.enabled", flag)
	}

	if flag := cmd.Flags().Lookup("profile"); flag != nil {
		v.BindPFlag("profiling.enabled", flag)
	}

	if flag := cmd.Flags().Lookup("dbfile"); flag != nil {
		v.BindPFlag("dbfile", flag)
	}

	if flag := cmd.Flags().Lookup("template-dir"); flag != nil {
		v.BindPFlag("templates.dir", flag)
	}

	if flag := cmd.Flags().Lookup("lease-name"); flag != nil {
		v.BindPFlag("leaderElection.lockName", flag)
	}

	if flag := cmd.Flags().Lookup("pod-name"); flag != nil {
		v.BindPFlag("leaderElection.podName", flag)
	}

	if flag := cmd.Flags().Lookup("openreports"); flag != nil {
		v.BindPFlag("openreports", flag)
	}

	if flag := cmd.Flags().Lookup("auto-memory-ratio"); flag != nil {
		v.BindPFlag("autoMemoryLimit.ratio", flag)
	}

	if flag := cmd.Flags().Lookup("auto-memory-enabled"); flag != nil {
		v.BindPFlag("autoMemoryLimit.enabled", flag)
	}

	if err := v.BindEnv("leaderElection.podName", "POD_NAME"); err != nil {
		log.Printf("[WARNING] failed to bind env POD_NAME")
	}

	if err := v.BindEnv("leaderElection.namespace", "POD_NAMESPACE"); err != nil {
		log.Printf("[WARNING] failed to bind env POD_NAMESPACE")
	}

	if err := v.BindEnv("namespace", "POD_NAMESPACE"); err != nil {
		log.Printf("[WARNING] failed to bind env POD_NAMESPACE")
	}

	// bind SMTP config from environment vars, if existing
	_ = v.BindEnv("emailReports.smtp.username", "EMAIL_REPORTS_SMTP_USERNAME")
	_ = v.BindEnv("emailReports.smtp.password", "EMAIL_REPORTS_SMTP_PASSWORD")
	_ = v.BindEnv("emailReports.smtp.encryption", "EMAIL_REPORTS_SMTP_ENCRYPTION")
	_ = v.BindEnv("emailReports.smtp.host", "EMAIL_REPORTS_SMTP_HOST")
	_ = v.BindEnv("emailReports.smtp.port", "EMAIL_REPORTS_SMTP_PORT")
	_ = v.BindEnv("emailReports.smtp.from", "EMAIL_REPORTS_SMTP_FROM")
	// bind graphAPI config from environment vars, if existing
	_ = v.BindEnv("emailReports.graphAPI.clientSecret", "EMAIL_REPORTS_GRAPHAPI_CLIENTSECRET")
	_ = v.BindEnv("emailReports.graphAPI.tenant", "EMAIL_REPORTS_GRAPHAPI_TENANT")
	_ = v.BindEnv("emailReports.graphAPI.clientID", "EMAIL_REPORTS_GRAPHAPI_CLIENTID")
	_ = v.BindEnv("emailReports.graphAPI.userID", "EMAIL_REPORTS_GRAPHAPI_USERID")
	_ = v.BindEnv("emailReports.graphAPI.azureADEndpoint", "EMAIL_REPORTS_GRAPHAPI_AZUREADENDPOINT")
	_ = v.BindEnv("emailReports.graphAPI.graphEndpoint", "EMAIL_REPORTS_GRAPHAPI_GRAPHENDPOINT")
	// bind slack webhook from environment vars, if existing
	_ = v.BindEnv("slack.webhook", "SLACK_WEBHOOK")
	// bind ui host from environment vars, if existing
	_ = v.BindEnv("ui.host", "UI_HOST")

	c := &Config{}

	if err := v.Unmarshal(c); err != nil {
		return nil, err
	}
	if c.ReportResyncPeriod < 0 {
		return nil, fmt.Errorf("reportResyncPeriod must be non-negative; use 0 to disable resync")
	}
	if c.PeriodicSync.Enabled && c.PeriodicSync.Interval <= 0 {
		return nil, fmt.Errorf("periodicSync.interval must be a positive number of minutes when periodicSync is enabled")
	}
	for _, report := range []struct {
		name   string
		config EmailReport
	}{
		{"summary", c.EmailReports.Summary}, {"violations", c.EmailReports.Violations},
	} {
		if err := validateEmailReport(report.config, "emailReports."+report.name); err != nil {
			return nil, err
		}
	}

	if c.DBFile == "" {
		c.DBFile = "sqlite-database.db"
	}

	return c, nil
}

func validateEmailReport(report EmailReport, path string) error {
	if err := email.ValidateAttachmentFormat(report.AttachmentFormat); err != nil {
		return fmt.Errorf("%s.attachmentFormat: %w", path, err)
	}
	for i, channel := range report.Channels {
		if err := validateEmailReport(channel, fmt.Sprintf("%s.channels[%d]", path, i)); err != nil {
			return err
		}
	}
	return nil
}
