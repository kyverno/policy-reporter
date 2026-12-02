package email_test

import (
	"context"
	"testing"

	"github.com/openreports/reports-api/pkg/client/clientset/versioned/fake"
	"github.com/openreports/reports-api/pkg/client/clientset/versioned/typed/openreports.io/v1alpha1"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/kyverno/policy-reporter/pkg/config"
	wg "github.com/kyverno/policy-reporter/pkg/crd/api/policyreport/v1alpha2"
	fakewg "github.com/kyverno/policy-reporter/pkg/crd/client/clientset/versioned/fake"
	"github.com/kyverno/policy-reporter/pkg/crd/client/clientset/versioned/typed/policyreport/v1alpha2"
	"github.com/kyverno/policy-reporter/pkg/email/summary"
	"github.com/kyverno/policy-reporter/pkg/email/violations"
)

func TestEmailPolicyFilters(t *testing.T) {
	results := []wg.PolicyReportResult{
		{Source: "Kyverno", Policy: "team-a", Result: wg.StatusPass},
		{Source: "Kyverno", Policy: "team-a", Result: wg.StatusFail},
		{Source: "Kyverno", Policy: "team-b", Result: wg.StatusPass},
		{Source: "Kyverno", Policy: "team-b", Result: wg.StatusPass},
		{Source: "Kyverno", Policy: "team-b", Result: wg.StatusWarn},
		{Source: "Kyverno", Policy: "team-b", Result: wg.StatusError},
		{Source: "Kyverno", Policy: "team-b", Result: wg.StatusSkip},
		{Source: "Kyverno", Policy: "audit", Result: wg.StatusFail},
	}
	counts := wg.PolicyReportSummary{Pass: 3, Fail: 2, Warn: 1, Error: 1, Skip: 1}
	namespaced := &wg.PolicyReport{
		ObjectMeta: metav1.ObjectMeta{Name: "report", Namespace: "ns"},
		Summary:    counts,
		Results:    results,
	}
	cluster := &wg.ClusterPolicyReport{
		ObjectMeta: metav1.ObjectMeta{Name: "cluster-report"},
		Summary:    counts,
		Results:    results,
	}

	for _, adapter := range []string{"openreports", "wgpolicy"} {
		t.Run(adapter, func(t *testing.T) {
			var orclient v1alpha1.OpenreportsV1alpha1Interface
			var wgclient v1alpha2.Wgpolicyk8sV1alpha2Interface
			if adapter == "openreports" {
				orclient = fake.NewSimpleClientset(namespaced.ToOpenReports(), cluster.ToOpenReports()).OpenreportsV1alpha1()
			} else {
				wgclient = fakewg.NewSimpleClientset(namespaced, cluster).Wgpolicyk8sV1alpha2()
			}

			baseFilter := config.EmailReportFilterFromConfig(nil, config.EmailReportFilter{
				Policies: config.ValueFilter{Include: []string{"team-*"}},
			})
			ctx := context.Background()
			summaryGenerator := summary.NewGenerator(orclient, wgclient, baseFilter, true)
			violationGenerator := violations.NewGenerator(orclient, wgclient, baseFilter, true)
			summaryReports, err := summaryGenerator.LoadReports(ctx)
			require.NoError(t, err)
			violationReports, err := violationGenerator.LoadReports(ctx)
			require.NoError(t, err)

			for _, channel := range []struct {
				name     string
				policies config.ValueFilter
				summary  summary.Summary
				fail     string
			}{
				{name: "include", policies: config.ValueFilter{Include: []string{"team-a"}}, summary: summary.Summary{Pass: 1, Fail: 1}, fail: "team-a"},
				{name: "exclude", policies: config.ValueFilter{Exclude: []string{"team-a"}}, summary: summary.Summary{Pass: 2, Warn: 1, Error: 1, Skip: 1}},
			} {
				t.Run(channel.name, func(t *testing.T) {
					filter := config.EmailReportFilterFromConfig(nil, config.EmailReportFilter{Policies: channel.policies})
					summaries := summary.GenerateSources(summaryReports.Select(filter, true))
					require.Len(t, summaries, 1)
					require.Equal(t, &channel.summary, summaries[0].ClusterScopeSummary)
					require.Equal(t, &channel.summary, summaries[0].NamespaceScopeSummary["ns"])

					details := violations.GenerateSources(violationReports.Select(filter, true))
					require.Len(t, details, 1)
					require.Equal(t, channel.summary.Pass, details[0].ClusterPassed)
					require.Equal(t, channel.summary.Pass, details[0].NamespacePassed["ns"])
					for _, rows := range []map[string][]violations.Result{details[0].ClusterResults, details[0].NamespaceResults["ns"]} {
						require.Len(t, rows[wg.StatusFail], channel.summary.Fail)
						if channel.fail != "" {
							require.Equal(t, channel.fail, rows[wg.StatusFail][0].Policy)
						}
						require.Len(t, rows[wg.StatusWarn], channel.summary.Warn)
						require.Len(t, rows[wg.StatusError], channel.summary.Error)
					}
				})
			}

			filteredOut := config.EmailReportFilterFromConfig(nil, config.EmailReportFilter{
				Policies: config.ValueFilter{Include: []string{"audit"}},
			})
			require.Empty(t, summary.GenerateSources(summaryReports.Select(filteredOut, true)))
			require.Empty(t, violations.GenerateSources(violationReports.Select(filteredOut, true)))
			baseSummaries := summary.GenerateSources(summaryReports)
			baseViolations := violations.GenerateSources(violationReports)
			require.Len(t, baseSummaries, 1)
			require.Len(t, baseViolations, 1)
			require.Equal(t, &summary.Summary{Pass: 3, Fail: 1, Warn: 1, Error: 1, Skip: 1}, baseSummaries[0].ClusterScopeSummary)
			require.Equal(t, 3, baseViolations[0].ClusterPassed)
		})
	}
}
