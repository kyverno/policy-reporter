package send

import (
	"flag"
	"strings"
	"sync"

	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/kyverno/policy-reporter/pkg/config"
	"github.com/kyverno/policy-reporter/pkg/email/violations"
)

func NewViolationsCMD() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "violations",
		Short: "Send a violations e-mail to the configured emails",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := config.Load(cmd)
			if err != nil {
				return err
			}
			logger, err := config.SetupLogger(c)
			if err != nil {
				return err
			}
			if err := config.SetupMemLimit(cmd.Context(), c); err != nil {
				logger.Error("failed to setup memlimit", zap.Error(err))
				return err
			}

			var k8sConfig *rest.Config
			if c.K8sClient.Kubeconfig != "" {
				k8sConfig, err = clientcmd.BuildConfigFromFlags("", c.K8sClient.Kubeconfig)
			} else {
				k8sConfig, err = rest.InClusterConfig()
			}
			if err != nil {
				return err
			}

			resolver := config.NewResolver(c, k8sConfig)

			generator, err := resolver.ViolationsGenerator()
			if err != nil {
				return err
			}

			reports, err := generator.LoadReports(cmd.Context())
			if err != nil {
				logger.Error("failed to generate report data", zap.Error(err))
				return err
			}

			data := violations.GenerateSources(reports)
			reporter := resolver.ViolationsReporter()

			wg := &sync.WaitGroup{}
			wg.Add(1 + len(c.EmailReports.Violations.Channels))

			go func() {
				defer wg.Done()

				if len(c.EmailReports.Violations.To) == 0 {
					logger.Info("skipped - no email configured")
					return
				}

				report, err := reporter.EmailReport(data, c.EmailReports.Violations.Format, c.EmailReports.Violations.AttachmentFormat)
				if err != nil {
					logger.Error("failed to create report", zap.Error(err))
					return
				}

				err = resolver.EmailClient().Send(report, c.EmailReports.Violations.To)
				if err != nil {
					logger.Error("failed to send report", zap.Error(err))
					return
				}

				logger.Sugar().Infof("email sent to %s\n", strings.Join(c.EmailReports.Violations.To, ", "))
			}()

			nsclient, err := resolver.NamespaceClient()
			if err != nil {
				logger.Error("failed to get namespace client", zap.Error(err))
				return err
			}

			for _, ch := range c.EmailReports.Violations.Channels {
				go func(channel config.EmailReport) {
					defer wg.Done()

					if len(channel.To) == 0 {
						logger.Info("skipped - no channel email configured")
						return
					}

					filter := config.EmailReportFilterFromConfig(nsclient, channel.Filter)
					clusterReports := !channel.Filter.DisableClusterReports
					var sources []violations.Source
					if filter.HasPolicyFilter() {
						sources = violations.GenerateSources(reports.Select(filter, clusterReports))
					} else {
						sources = violations.FilterSources(data, filter, clusterReports)
					}
					if len(sources) == 0 {
						logger.Info("skip email - no results to send")
						return
					}

					report, err := reporter.EmailReport(sources, channel.Format, channel.AttachmentFormat)
					if err != nil {
						logger.Error("failed to create report", zap.Error(err))
						return
					}

					err = resolver.EmailClient().Send(report, channel.To)
					if err != nil {
						logger.Error("failed to send report", zap.Error(err))
						return
					}

					logger.Sugar().Infof("email sent to %s\n", strings.Join(channel.To, ", "))
				}(ch)
			}

			wg.Wait()

			return nil
		},
	}

	cmd.PersistentFlags().Bool("auto-memory-enabled", true, "Enable automatic GOMEMLIMIT configuration based on container or system memory.")
	cmd.PersistentFlags().Float64("auto-memory-ratio", 0.9, "The ratio of reserved GOMEMLIMIT memory to the detected maximum container or system memory. Must be greater than 0 and less than or equal to 1.")
	flag.Parse()

	return cmd
}
