package summary

import (
	"context"
	"sync"

	"github.com/openreports/reports-api/pkg/client/clientset/versioned/typed/openreports.io/v1alpha1"
	"go.uber.org/zap"

	"github.com/kyverno/policy-reporter/pkg/crd/client/clientset/versioned/typed/policyreport/v1alpha2"
	"github.com/kyverno/policy-reporter/pkg/email"
)

type Generator struct {
	openreportsClient v1alpha1.OpenreportsV1alpha1Interface
	wgpolicyClient    v1alpha2.Wgpolicyk8sV1alpha2Interface
	filter            email.Filter
	clusterReports    bool
}

func (o *Generator) LoadReports(ctx context.Context) (email.Reports, error) {
	return email.LoadReports(ctx, o.openreportsClient, o.wgpolicyClient, o.filter, o.clusterReports)
}

func (o *Generator) GenerateData(ctx context.Context) ([]Source, error) {
	reports, err := o.LoadReports(ctx)
	if err != nil {
		return []Source{}, err
	}
	return GenerateSources(reports), nil
}

func GenerateSources(reports email.Reports) []Source {
	sources := make(map[string]*Source)
	getSource := func(name string) *Source {
		if source, ok := sources[name]; ok {
			return source
		}
		source := NewSource(name, reports.ClusterReports)
		sources[name] = source
		return source
	}

	for _, report := range reports.Cluster {
		getSource(report.GetSource()).AddClusterSummary(report)
		zap.L().Info("Processed ClusterPolicyReport", zap.String("name", report.GetName()))
	}
	for _, report := range reports.Namespaced {
		getSource(report.GetSource()).AddNamespacedSummary(report.GetNamespace(), report.GetSummary())
		zap.L().Info("Processed Report", zap.String("name", report.GetName()))
	}

	list := make([]Source, 0, len(sources))
	for _, source := range sources {
		list = append(list, *source)
	}
	return list
}

func NewGenerator(orclient v1alpha1.OpenreportsV1alpha1Interface, wgpolicyclient v1alpha2.Wgpolicyk8sV1alpha2Interface, filter email.Filter, clusterReports bool) *Generator {
	return &Generator{orclient, wgpolicyclient, filter, clusterReports}
}

// FilterSources applies source, namespace, and cluster filters to aggregated data.
func FilterSources(sources []Source, filter email.Filter, clusterReports bool) []Source {
	newSources := make([]Source, 0)

	mx := sync.Mutex{}
	wg := &sync.WaitGroup{}
	wg.Add(len(sources))

	for _, s := range sources {
		go func(source Source) {
			defer wg.Done()

			if !filter.ValidateSource(source.Name) {
				return
			}

			newSource := NewSource(source.Name, clusterReports)

			if clusterReports {
				newSource.ClusterScopeSummary = source.ClusterScopeSummary
			}

			for ns, results := range source.NamespaceScopeSummary {
				if !filter.ValidateNamespace(ns) {
					continue
				}

				newSource.NamespaceScopeSummary[ns] = results
			}

			if !clusterReports && len(newSource.NamespaceScopeSummary) == 0 {
				return
			}

			mx.Lock()
			newSources = append(newSources, *newSource)
			mx.Unlock()
		}(s)
	}

	wg.Wait()

	return newSources
}
