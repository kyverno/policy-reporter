package email

import (
	"context"

	reportsv1alpha1 "github.com/openreports/reports-api/apis/openreports.io/v1alpha1"
	"github.com/openreports/reports-api/pkg/client/clientset/versioned/typed/openreports.io/v1alpha1"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/kyverno/policy-reporter/pkg/crd/client/clientset/versioned/typed/policyreport/v1alpha2"
	"github.com/kyverno/policy-reporter/pkg/openreports"
	"github.com/kyverno/policy-reporter/pkg/validate"
)

type Reports struct {
	Cluster        []openreports.ReportInterface
	Namespaced     []openreports.ReportInterface
	ClusterReports bool
}

func LoadReports(ctx context.Context, orclient v1alpha1.OpenreportsV1alpha1Interface, wgclient v1alpha2.Wgpolicyk8sV1alpha2Interface, filter Filter, clusterReports bool) (Reports, error) {
	var reports Reports
	if orclient != nil {
		if clusterReports {
			list, err := orclient.ClusterReports().List(ctx, v1.ListOptions{})
			if err != nil {
				return Reports{}, err
			}
			for _, report := range list.Items {
				reports.Cluster = append(reports.Cluster, &openreports.ClusterReportAdapter{ClusterReport: &report})
			}
		}

		list, err := orclient.Reports(v1.NamespaceAll).List(ctx, v1.ListOptions{})
		if err != nil {
			return Reports{}, err
		}
		for _, report := range list.Items {
			reports.Namespaced = append(reports.Namespaced, &openreports.ReportAdapter{Report: &report})
		}
	}

	if wgclient != nil {
		if clusterReports {
			list, err := wgclient.ClusterPolicyReports().List(ctx, v1.ListOptions{})
			if err != nil {
				return Reports{}, err
			}
			for _, report := range list.Items {
				reports.Cluster = append(reports.Cluster, &openreports.ClusterReportAdapter{ClusterReport: report.ToOpenReports()})
			}
		}

		list, err := wgclient.PolicyReports(v1.NamespaceAll).List(ctx, v1.ListOptions{})
		if err != nil {
			return Reports{}, err
		}
		for _, report := range list.Items {
			reports.Namespaced = append(reports.Namespaced, &openreports.ReportAdapter{Report: report.ToOpenReports()})
		}
	}

	return reports.Select(filter, clusterReports), nil
}

// Select leaves the selected reports available for further filtering by each channel.
func (r Reports) Select(filter Filter, clusterReports bool) Reports {
	selected := Reports{ClusterReports: clusterReports}
	if clusterReports {
		for _, report := range r.Cluster {
			if report := selectReport(report, filter); report != nil {
				selected.Cluster = append(selected.Cluster, report)
			}
		}
	}
	for _, report := range r.Namespaced {
		if !filter.ValidateNamespace(report.GetNamespace()) {
			continue
		}
		if report := selectReport(report, filter); report != nil {
			selected.Namespaced = append(selected.Namespaced, report)
		}
	}
	return selected
}

// selectedReport keeps the source, results, and counts available to channel workers.
type selectedReport struct {
	openreports.ReportInterface
	source  string
	results []openreports.ResultAdapter
	summary reportsv1alpha1.ReportSummary
}

func (r *selectedReport) GetSource() string                         { return r.source }
func (r *selectedReport) GetResults() []openreports.ResultAdapter   { return r.results }
func (r *selectedReport) GetSummary() reportsv1alpha1.ReportSummary { return r.summary }

func selectReport(report openreports.ReportInterface, filter Filter) openreports.ReportInterface {
	results := report.GetResults()
	if len(results) == 0 {
		return nil
	}
	source := report.GetSource()
	if !filter.ValidateSource(source) {
		return nil
	}

	selected := &selectedReport{ReportInterface: report, source: source}
	if !filter.HasPolicyFilter() {
		selected.results = results
		selected.summary = report.GetSummary()
		return selected
	}

	for _, result := range results {
		if !validate.MatchRuleSet(result.Policy, filter.policies) {
			continue
		}
		selected.results = append(selected.results, result)
		switch result.Result {
		case openreports.StatusPass:
			selected.summary.Pass++
		case openreports.StatusFail:
			selected.summary.Fail++
		case openreports.StatusWarn:
			selected.summary.Warn++
		case openreports.StatusError:
			selected.summary.Error++
		case openreports.StatusSkip:
			selected.summary.Skip++
		}
	}
	if len(selected.results) == 0 {
		return nil
	}
	return selected
}
