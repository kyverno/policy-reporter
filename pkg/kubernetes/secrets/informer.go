package secrets

import (
	"fmt"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/metadata/metadatainformer"
	"k8s.io/client-go/tools/cache"

	"github.com/kyverno/policy-reporter/pkg/crd/api/targetconfig"
	"github.com/kyverno/policy-reporter/pkg/target"
)

type Informer interface {
	Sync(targets *target.Collection, stopper chan struct{}) error
	HasSynced() bool
}

type informer struct {
	metaClient metadata.Interface
	synced     atomic.Bool
	stopChan   chan struct{}
	factory    target.Factory
	namespace  string
}

func (k *informer) HasSynced() bool {
	return k.synced.Load()
}

func (k *informer) Sync(targets *target.Collection, stopper chan struct{}) error {
	k.stopChan = stopper

	factory := metadatainformer.NewFilteredSharedInformerFactory(k.metaClient, 15*time.Minute, k.namespace, nil)

	informer := k.configureInformer(targets, factory.ForResource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}).Informer())

	factory.Start(stopper)

	if informer != nil && !cache.WaitForCacheSync(stopper, informer.HasSynced) {
		return fmt.Errorf("failed to sync secrets")
	}

	k.synced.Store(true)

	zap.L().Info("secret informer sync completed")

	return nil
}

func (k *informer) configureInformer(targets *target.Collection, informer cache.SharedIndexInformer) cache.SharedIndexInformer {
	informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		UpdateFunc: func(_, newObj interface{}) {
			if s, ok := newObj.(*v1.PartialObjectMetadata); ok {
				for _, t := range targets.Targets() {
					if t.Secret() == s.Name {
						targets.Update(k.UpdateTarget(t, s.Name))
					}
				}
			}
		},
	})

	informer.SetWatchErrorHandler(func(_ *cache.Reflector, _ error) {
		k.synced.Store(false)
	})

	return informer
}

func (k *informer) UpdateTarget(t *target.Target, secret string) *target.Target {
	updatedTarget := t
	switch t.Type {
	case target.Loki:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateLokiTarget)
	case target.Elasticsearch:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateElasticsearchTarget)
	case target.Slack:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateSlackTarget)
	case target.Discord:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateDiscordTarget)
	case target.Teams:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateTeamsTarget)
	case target.Webhook:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateWebhookTarget)
	case target.Telegram:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateTelegramTarget)
	case target.GoogleChat:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateGoogleChatTarget)
	case target.S3:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateS3Target)
	case target.Kinesis:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateKinesisTarget)
	case target.SecurityHub:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateSecurityHubTarget)
	case target.GCS:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateGCSTarget)
	case target.Jira:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateJiraTarget)
	case target.AlertManager:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateAlertManagerTarget)
	case target.Splunk:
		updatedTarget = createClients(t.Config, t.ParentConfig, k.factory.CreateSplunkTarget)
	}

	if updatedTarget == nil {
		zap.L().Warn("failed to rebuild target on secret update, keeping existing target", zap.String("target", t.ID), zap.String("type", t.Type))
		return t
	}

	updatedTarget.ID = t.ID

	return updatedTarget
}

// NewPolicyReportClient new Client for Policy Report Kubernetes API
func NewInformer(metaClient metadata.Interface, factory target.Factory, namespace string) Informer {
	return &informer{
		metaClient: metaClient,
		factory:    factory,
		namespace:  namespace,
	}
}

func createClients[T any](config, parent any, mapper func(*targetconfig.Config[T], *targetconfig.Config[T]) *target.Target) *target.Target {
	return mapper(config.(*targetconfig.Config[T]), parent.(*targetconfig.Config[T]))
}
