package config

import (
	"context"
	"sync"
	"testing"
	"time"

	reportsv1alpha1 "github.com/openreports/reports-api/apis/openreports.io/v1alpha1"
	orfake "github.com/openreports/reports-api/pkg/client/clientset/versioned/fake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"

	"github.com/kyverno/policy-reporter/pkg/crd/api/policyreport/v1alpha2"
	wgfake "github.com/kyverno/policy-reporter/pkg/crd/client/clientset/versioned/fake"
	"github.com/kyverno/policy-reporter/pkg/email"
	"github.com/kyverno/policy-reporter/pkg/report"
)

func TestEmailClient_GraphAPI(t *testing.T) {
	graphClientType := email.NewGraphAPIClient("", "", "", "", email.GraphAPIClientOptions{})

	t.Run("returns graph api client when enabled", func(t *testing.T) {
		cfg := &Config{
			EmailReports: EmailReports{
				GraphAPI: GraphAPI{
					Enabled:      true,
					Tenant:       "tenant",
					ClientID:     "client",
					ClientSecret: "secret",
					UserID:       "user",
				},
			},
		}
		resolver := NewResolver(cfg, &rest.Config{})

		assert.IsType(t, graphClientType, resolver.EmailClient())
	})

	t.Run("returns smtp client when graph api is disabled", func(t *testing.T) {
		cfg := &Config{
			EmailReports: EmailReports{
				GraphAPI: GraphAPI{Enabled: false},
			},
		}
		resolver := NewResolver(cfg, &rest.Config{})

		assert.IsType(t, &email.Client{}, resolver.EmailClient())
	})

	t.Run("custom endpoints", func(t *testing.T) {
		cfg := &Config{
			EmailReports: EmailReports{
				GraphAPI: GraphAPI{
					Enabled:         true,
					Tenant:          "tenant",
					ClientID:        "client-alt",
					ClientSecret:    "secret",
					UserID:          "user-alt",
					AzureADEndpoint: "https://login.microsoftonline.de",
					GraphEndpoint:   "https://graph.microsoft.de",
				},
			},
		}
		resolver := NewResolver(cfg, &rest.Config{})

		assert.IsType(t, graphClientType, resolver.EmailClient())
	})
}

func TestGraphAPIClientSecret(t *testing.T) {
	t.Run("resolves clientSecret from referenced secret", func(t *testing.T) {
		graphAPI := GraphAPI{
			ClientSecret: "inline-secret",
			SecretRef:    "graph-secret",
		}

		resolver := NewResolver(&Config{Namespace: "default"}, &rest.Config{})
		resolver.k8sClient = fake.NewClientset(&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "graph-secret",
				Namespace: "default",
			},
			Data: map[string][]byte{
				"clientSecret": []byte("resolved-secret-value"),
			},
		})

		assert.Equal(t, "resolved-secret-value", resolver.graphAPIClientSecret(graphAPI))
	})

	t.Run("falls back to inline clientSecret without secretRef", func(t *testing.T) {
		graphAPI := GraphAPI{ClientSecret: "inline-secret"}

		resolver := NewResolver(&Config{Namespace: "default"}, &rest.Config{})

		assert.Equal(t, "inline-secret", resolver.graphAPIClientSecret(graphAPI))
	})

	t.Run("falls back to inline clientSecret when secret is missing", func(t *testing.T) {
		graphAPI := GraphAPI{
			ClientSecret: "inline-secret",
			SecretRef:    "missing-secret",
		}

		resolver := NewResolver(&Config{Namespace: "default"}, &rest.Config{})
		resolver.k8sClient = fake.NewClientset()

		assert.Equal(t, "inline-secret", resolver.graphAPIClientSecret(graphAPI))
	})

	t.Run("falls back to inline clientSecret when key is missing", func(t *testing.T) {
		graphAPI := GraphAPI{
			ClientSecret: "inline-secret",
			SecretRef:    "graph-secret",
		}

		resolver := NewResolver(&Config{Namespace: "default"}, &rest.Config{})
		resolver.k8sClient = fake.NewClientset(&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "graph-secret",
				Namespace: "default",
			},
			Data: map[string][]byte{
				"other": []byte("value"),
			},
		})

		assert.Equal(t, "inline-secret", resolver.graphAPIClientSecret(graphAPI))
	})
}

func TestORQueueAppliesSourceFilterResources(t *testing.T) {
	cfg := &Config{
		SourceFilters: []SourceFilter{
			{
				Selector: SourceSelector{Source: "kyverno"},
				Resources: ValueFilter{
					Exclude: []string{"deployments.apps/v1"},
				},
			},
		},
	}

	excludedScope := &corev1.ObjectReference{
		APIVersion: "apps/v1",
		Kind:       "Deployment",
		Name:       "web",
		Namespace:  "default",
	}
	allowedScope := &corev1.ObjectReference{
		APIVersion: "v1",
		Kind:       "Pod",
		Name:       "web-pod",
		Namespace:  "default",
	}

	tests := []struct {
		name  string
		setup func(r *Resolver) (run func(stop chan struct{}), add func(name string) error, err error)
	}{
		{
			name: "ORQueue",
			setup: func(r *Resolver) (func(chan struct{}), func(string) error, error) {
				r.orClient = orfake.NewSimpleClientset(
					&reportsv1alpha1.Report{
						ObjectMeta: metav1.ObjectMeta{Name: "excluded-deployment", Namespace: "default"},
						Source:     "kyverno",
						Scope:      excludedScope,
					},
					&reportsv1alpha1.Report{
						ObjectMeta: metav1.ObjectMeta{Name: "allowed-pod", Namespace: "default"},
						Source:     "kyverno",
						Scope:      allowedScope,
					},
				).OpenreportsV1alpha1()

				q, err := r.ORQueue()
				if err != nil {
					return nil, nil, err
				}
				return func(stop chan struct{}) { q.Run(1, stop) }, func(name string) error {
					return q.Add(&metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"}})
				}, nil
			},
		},
		{
			name: "WGPolicyQueue",
			setup: func(r *Resolver) (func(chan struct{}), func(string) error, error) {
				r.wgClient = wgfake.NewSimpleClientset(
					&v1alpha2.PolicyReport{
						ObjectMeta: metav1.ObjectMeta{Name: "excluded-deployment", Namespace: "default"},
						Scope:      excludedScope,
						Results:    []v1alpha2.PolicyReportResult{{Source: "kyverno"}},
					},
					&v1alpha2.PolicyReport{
						ObjectMeta: metav1.ObjectMeta{Name: "allowed-pod", Namespace: "default"},
						Scope:      allowedScope,
						Results:    []v1alpha2.PolicyReportResult{{Source: "kyverno"}},
					},
				).Wgpolicyk8sV1alpha2()

				q, err := r.WGPolicyQueue()
				if err != nil {
					return nil, nil, err
				}
				return func(stop chan struct{}) { q.Run(1, stop) }, func(name string) error {
					return q.Add(&metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"}})
				}, nil
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolver := NewResolver(cfg, &rest.Config{})
			resolver.k8sClient = fake.NewClientset()

			run, add, err := tt.setup(resolver)
			require.NoError(t, err)

			var mu sync.Mutex
			var published []string
			allowedDone := make(chan struct{})

			resolver.EventPublisher().RegisterListener("test", func(_ context.Context, event report.LifecycleEvent) {
				mu.Lock()
				defer mu.Unlock()
				published = append(published, event.PolicyReport.GetName())
				if event.PolicyReport.GetName() == "allowed-pod" {
					close(allowedDone)
				}
			})

			stop := make(chan struct{})
			defer close(stop)
			go run(stop)

			require.NoError(t, add("excluded-deployment"))
			require.NoError(t, add("allowed-pod"))

			select {
			case <-allowedDone:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for allowed-pod report event")
			}

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, []string{"allowed-pod"}, published)
		})
	}
}
