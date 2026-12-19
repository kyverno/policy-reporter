package secrets_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	metafake "k8s.io/client-go/metadata/fake"

	"github.com/kyverno/policy-reporter/pkg/crd/api/targetconfig"
	"github.com/kyverno/policy-reporter/pkg/crd/api/targetconfig/v1alpha1"
	"github.com/kyverno/policy-reporter/pkg/kubernetes/secrets"
	"github.com/kyverno/policy-reporter/pkg/target"
	"github.com/kyverno/policy-reporter/pkg/target/factory"
	"github.com/kyverno/policy-reporter/pkg/target/webhook"
)

func NewFakeMetaClient() (*metafake.FakeMetadataClient, metafake.MetadataClient) {
	s := metafake.NewTestScheme()
	metav1.AddMetaToScheme(s)

	client := metafake.NewSimpleMetadataClient(s)
	return client, client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}).Namespace("default").(metafake.MetadataClient)
}

func Test_SecretInformer(t *testing.T) {
	t.Parallel()
	stop := make(chan struct{})
	t.Cleanup(func() {
		close(stop)
	})

	t.Run("update secretRef", func(t *testing.T) {
		t.Parallel()
		collection := target.NewCollection(
			&target.Target{
				ID:   uuid.NewString(),
				Type: target.Webhook,
				Client: webhook.NewClient(webhook.Options{
					ClientOptions: target.ClientOptions{
						Name: "Webhook",
					},
				}),
				Config: &targetconfig.Config[v1alpha1.WebhookOptions]{
					Name:      "Webhook",
					SecretRef: secretName,
					Config:    &v1alpha1.WebhookOptions{},
				},
				ParentConfig: &targetconfig.Config[v1alpha1.WebhookOptions]{Config: &v1alpha1.WebhookOptions{}},
			},
		)

		client, secret := NewFakeMetaClient()

		informer := secrets.NewInformer(client, factory.NewFactory(secrets.NewClient(newFakeClient()), target.NewResultFilterFactory(nil, nil)), "default")

		err := informer.Sync(collection, stop)
		assert.Nil(t, err)

		assert.True(t, informer.HasSynced())

		secret.CreateFake(&metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: "default"}}, metav1.CreateOptions{})
		time.Sleep(1 * time.Second)

		secret.UpdateFake(&metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: "default"}}, metav1.UpdateOptions{})
		time.Sleep(1 * time.Second)

		assert.Equal(t, collection.Targets()[0].Config.(*targetconfig.Config[v1alpha1.WebhookOptions]).Config.Webhook, "http://localhost:9200/webhook")
	})
}

func Test_SecretInformer_UpdatesJiraAlertManagerAndSplunk(t *testing.T) {
	t.Parallel()
	stop := make(chan struct{})
	t.Cleanup(func() {
		close(stop)
	})

	jira := &target.Target{
		ID:           uuid.NewString(),
		Type:         target.Jira,
		Config:       &targetconfig.Config[v1alpha1.JiraOptions]{Name: "Jira", SecretRef: secretName, Config: &v1alpha1.JiraOptions{}},
		ParentConfig: &targetconfig.Config[v1alpha1.JiraOptions]{Config: &v1alpha1.JiraOptions{}},
	}
	alertmanager := &target.Target{
		ID:           uuid.NewString(),
		Type:         target.AlertManager,
		Config:       &targetconfig.Config[v1alpha1.HostOptions]{Name: "AlertManager", SecretRef: secretName, Config: &v1alpha1.HostOptions{}},
		ParentConfig: &targetconfig.Config[v1alpha1.HostOptions]{Config: &v1alpha1.HostOptions{}},
	}
	splunk := &target.Target{
		ID:           uuid.NewString(),
		Type:         target.Splunk,
		Config:       &targetconfig.Config[v1alpha1.SplunkOptions]{Name: "Splunk", SecretRef: secretName, Config: &v1alpha1.SplunkOptions{}},
		ParentConfig: &targetconfig.Config[v1alpha1.SplunkOptions]{Config: &v1alpha1.SplunkOptions{}},
	}

	collection := target.NewCollection(jira, alertmanager, splunk)
	client, secret := NewFakeMetaClient()
	informer := secrets.NewInformer(client, factory.NewFactory(secrets.NewClient(newFakeClient()), target.NewResultFilterFactory(nil, nil)), "default")

	err := informer.Sync(collection, stop)
	assert.Nil(t, err)

	secret.CreateFake(&metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: "default"}}, metav1.CreateOptions{})
	time.Sleep(500 * time.Millisecond)

	secret.UpdateFake(&metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: "default"}}, metav1.UpdateOptions{})
	time.Sleep(1 * time.Second)

	updated := map[string]*target.Target{}
	for _, t := range collection.Targets() {
		updated[t.Type] = t
	}
	assert.Len(t, updated, 3)

	assert.Equal(t, jira.ID, updated[target.Jira].ID)
	assert.Equal(t, "http://localhost:9200", updated[target.Jira].Config.(*targetconfig.Config[v1alpha1.JiraOptions]).Config.Host)
	assert.Equal(t, "username", updated[target.Jira].Config.(*targetconfig.Config[v1alpha1.JiraOptions]).Config.Username)
	assert.Equal(t, "token", updated[target.Jira].Config.(*targetconfig.Config[v1alpha1.JiraOptions]).Config.APIToken)

	assert.Equal(t, alertmanager.ID, updated[target.AlertManager].ID)
	assert.Equal(t, "http://localhost:9200", updated[target.AlertManager].Config.(*targetconfig.Config[v1alpha1.HostOptions]).Config.Host)

	assert.Equal(t, splunk.ID, updated[target.Splunk].ID)
	assert.Equal(t, "http://localhost:9200", updated[target.Splunk].Config.(*targetconfig.Config[v1alpha1.SplunkOptions]).Config.Host)
	assert.Equal(t, "token", updated[target.Splunk].Config.(*targetconfig.Config[v1alpha1.SplunkOptions]).Config.Token)
}

func Test_SecretInformer_KeepsTargetWhenSecretReadFails(t *testing.T) {
	t.Parallel()
	stop := make(chan struct{})
	t.Cleanup(func() {
		close(stop)
	})

	original := &target.Target{
		ID:     uuid.NewString(),
		Type:   target.Webhook,
		Client: webhook.NewClient(webhook.Options{ClientOptions: target.ClientOptions{Name: "Webhook"}}),
		Config: &targetconfig.Config[v1alpha1.WebhookOptions]{
			Name:      "Webhook",
			SecretRef: "missing-secret",
			Config:    &v1alpha1.WebhookOptions{},
		},
		ParentConfig: &targetconfig.Config[v1alpha1.WebhookOptions]{Config: &v1alpha1.WebhookOptions{}},
	}

	collection := target.NewCollection(original)
	client, secret := NewFakeMetaClient()
	informer := secrets.NewInformer(client, factory.NewFactory(secrets.NewClient(newFakeClient()), target.NewResultFilterFactory(nil, nil)), "default")

	err := informer.Sync(collection, stop)
	assert.Nil(t, err)

	secret.CreateFake(&metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: "missing-secret", Namespace: "default"}}, metav1.CreateOptions{})
	time.Sleep(500 * time.Millisecond)

	secret.UpdateFake(&metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: "missing-secret", Namespace: "default"}}, metav1.UpdateOptions{})
	time.Sleep(1 * time.Second)

	assert.Same(t, original, collection.Targets()[0])
	assert.Equal(t, original.ID, collection.Targets()[0].ID)
}

func Test_SecretInformer_HasSyncedIsSafeDuringSync(t *testing.T) {
	t.Parallel()
	stop := make(chan struct{})
	t.Cleanup(func() {
		close(stop)
	})

	client, _ := NewFakeMetaClient()
	informer := secrets.NewInformer(client, factory.NewFactory(secrets.NewClient(newFakeClient()), target.NewResultFilterFactory(nil, nil)), "default")

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 1000; i++ {
			_ = informer.HasSynced()
		}
	}()

	err := informer.Sync(target.NewCollection(), stop)
	assert.Nil(t, err)
	<-done
	assert.True(t, informer.HasSynced())
}
