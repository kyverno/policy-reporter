package target_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/kyverno/policy-reporter/pkg/crd/api/targetconfig"
	"github.com/kyverno/policy-reporter/pkg/crd/api/targetconfig/v1alpha1"
	"github.com/kyverno/policy-reporter/pkg/target"
	"github.com/kyverno/policy-reporter/pkg/target/discord"
	"github.com/kyverno/policy-reporter/pkg/target/slack"
	"github.com/kyverno/policy-reporter/pkg/target/webhook"
)

type heartbeatClient struct {
	target.Client
	heartbeats atomic.Int64
}

func (h *heartbeatClient) SendHeartbeat() {
	h.heartbeats.Add(1)
}

func TestCollection(t *testing.T) {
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
			Config:       &targetconfig.Config[v1alpha1.WebhookOptions]{SecretRef: "webhook-secret"},
			ParentConfig: &targetconfig.Config[v1alpha1.WebhookOptions]{},
		},
		&target.Target{
			ID:   uuid.NewString(),
			Type: target.Slack,
			Client: slack.NewClient(slack.Options{
				ClientOptions: target.ClientOptions{
					Name: "Slack",
				},
			}),
			Config:       &targetconfig.Config[v1alpha1.SlackOptions]{},
			ParentConfig: &targetconfig.Config[v1alpha1.SlackOptions]{SecretRef: "slack-secret"},
		},
		&target.Target{
			ID:   uuid.NewString(),
			Type: target.Discord,
			Client: discord.NewClient(discord.Options{
				ClientOptions: target.ClientOptions{
					Name: "Discord",
				},
			}),
			Config:       &targetconfig.Config[v1alpha1.WebhookOptions]{},
			ParentConfig: &targetconfig.Config[v1alpha1.WebhookOptions]{SecretRef: "slack-secret"},
		},
	)

	t.Run("empty returns if the collection has any target", func(t *testing.T) {
		t.Parallel()
		assert.True(t, target.NewCollection().Empty())
		assert.False(t, collection.Empty())
	})

	t.Run("length returns the amount of targets within a collection", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, collection.Length(), 3)
	})

	t.Run("clients returns all clients of the given targets", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, len(collection.Clients()), 3)
	})

	t.Run("client searches for a configured target with the given name", func(t *testing.T) {
		t.Parallel()
		assert.NotNil(t, collection.Client("Webhook"))
		assert.NotNil(t, collection.Client("Discord"))
		assert.NotNil(t, collection.Client("Slack"))
		assert.Nil(t, collection.Client("Invalid"))
	})

	t.Run("usesSecret checks if at least on target has a secretRef configured", func(t *testing.T) {
		t.Parallel()
		assert.False(t, target.NewCollection().UsesSecrets())
		assert.True(t, collection.UsesSecrets())
	})

	t.Run("SingleSendClients only returns clients which do not support batch sending", func(t *testing.T) {
		t.Parallel()
		for _, c := range collection.SingleSendClients() {
			assert.Equal(t, target.SingleSend, c.Type())
		}
	})

	t.Run("BatchSendClients only returns clients which do support batch sending", func(t *testing.T) {
		t.Parallel()
		for _, c := range collection.BatchSendClients() {
			assert.Equal(t, target.BatchSend, c.Type())
		}
	})
}

func TestCollectionUpdate(t *testing.T) {
	t.Parallel()

	newTarget := func(id, name string) *target.Target {
		return &target.Target{
			ID:   id,
			Type: target.Slack,
			Client: slack.NewClient(slack.Options{
				ClientOptions: target.ClientOptions{Name: name},
			}),
			Config:       &targetconfig.Config[v1alpha1.SlackOptions]{Name: name},
			ParentConfig: &targetconfig.Config[v1alpha1.SlackOptions]{},
		}
	}

	t.Run("replaces a target added with AddTarget instead of adding a second entry", func(t *testing.T) {
		t.Parallel()
		collection := target.NewCollection()

		original := newTarget(uuid.NewString(), "original")
		collection.AddTarget("target-config", original)

		updated := newTarget(original.ID, "updated")
		collection.Update(updated)

		assert.Equal(t, 1, collection.Length())
		assert.Len(t, collection.Clients(), 1)
		assert.Equal(t, "updated", collection.Targets()[0].Client.Name())
	})

	t.Run("keeps replacing the same entry on repeated updates", func(t *testing.T) {
		t.Parallel()
		collection := target.NewCollection()

		original := newTarget(uuid.NewString(), "original")
		collection.AddTarget("target-config", original)

		collection.Update(newTarget(original.ID, "first"))
		collection.Update(newTarget(original.ID, "second"))

		assert.Equal(t, 1, collection.Length())
		assert.Equal(t, "second", collection.Targets()[0].Client.Name())
	})

	t.Run("adds the target under its ID if it does not exist yet", func(t *testing.T) {
		t.Parallel()
		collection := target.NewCollection()

		collection.Update(newTarget(uuid.NewString(), "new"))

		assert.Equal(t, 1, collection.Length())
	})

	t.Run("does not touch other targets", func(t *testing.T) {
		t.Parallel()
		collection := target.NewCollection()

		first := newTarget(uuid.NewString(), "first")
		second := newTarget(uuid.NewString(), "second")
		collection.AddTarget("first-config", first)
		collection.AddTarget("second-config", second)

		collection.Update(newTarget(first.ID, "first-updated"))

		assert.Equal(t, 2, collection.Length())
		assert.NotNil(t, collection.Client("first-updated"))
		assert.NotNil(t, collection.Client("second"))
		assert.Nil(t, collection.Client("first"))
	})
}

func TestCollectionConcurrency(t *testing.T) {
	t.Parallel()

	collection := target.NewCollection()
	keys := []string{"t0", "t1", "t2"}
	ids := []string{uuid.NewString(), uuid.NewString(), uuid.NewString()}

	newTarget := func(id string) *target.Target {
		return &target.Target{
			ID:           id,
			Type:         target.Slack,
			Client:       slack.NewClient(slack.Options{ClientOptions: target.ClientOptions{Name: "slack"}}),
			Config:       &targetconfig.Config[v1alpha1.SlackOptions]{Name: "slack"},
			ParentConfig: &targetconfig.Config[v1alpha1.SlackOptions]{},
		}
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(2)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				idx := (worker + i) % len(ids)
				switch i % 3 {
				case 0:
					collection.AddTarget(keys[idx], newTarget(ids[idx]))
				case 1:
					collection.Update(newTarget(ids[idx]))
				case 2:
					collection.RemoveTarget(keys[idx])
				}
			}
		}(g)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				_ = collection.Targets()
				_ = collection.Clients()
				_ = collection.Length()
				_ = collection.SingleSendClients()
				_ = collection.BatchSendClients()
				_ = collection.SyncClients()
			}
		}()
	}

	wg.Wait()
}

func TestCollectionKeepalive(t *testing.T) {
	t.Parallel()

	newHeartbeatTarget := func(id string) (*target.Target, *heartbeatClient) {
		hc := &heartbeatClient{
			Client: slack.NewClient(slack.Options{ClientOptions: target.ClientOptions{Name: "slack"}}),
		}

		return &target.Target{
			ID:           id,
			Type:         target.Slack,
			Client:       hc,
			Keepalive:    5 * time.Millisecond,
			Config:       &targetconfig.Config[v1alpha1.SlackOptions]{Name: "slack"},
			ParentConfig: &targetconfig.Config[v1alpha1.SlackOptions]{},
		}, hc
	}

	tests := []struct {
		name          string
		expectStopped bool
		apply         func(c *target.Collection, key string, existing, replacement *target.Target)
	}{
		{
			name:          "stops old keepalive when replaced via AddTarget",
			expectStopped: true,
			apply: func(c *target.Collection, key string, _, replacement *target.Target) {
				c.AddTarget(key, replacement)
			},
		},
		{
			name:          "stops old keepalive when replaced via Update",
			expectStopped: true,
			apply: func(c *target.Collection, _ string, _, replacement *target.Target) {
				c.Update(replacement)
			},
		},
		{
			name:          "keeps keepalive running when same instance is re-added",
			expectStopped: false,
			apply: func(c *target.Collection, key string, existing, _ *target.Target) {
				c.AddTarget(key, existing)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			collection := target.NewCollection()
			id := uuid.NewString()

			oldTarget, oldClient := newHeartbeatTarget(id)
			oldTarget.StartKeepalive()
			t.Cleanup(oldTarget.StopKeepalive)

			assert.Eventually(t, func() bool {
				return oldClient.heartbeats.Load() > 0
			}, time.Second, 2*time.Millisecond)

			collection.AddTarget("target-config", oldTarget)
			newTarget, _ := newHeartbeatTarget(id)
			tt.apply(collection, "target-config", oldTarget, newTarget)

			if tt.expectStopped {
				time.Sleep(15 * time.Millisecond)
				countAfterStop := oldClient.heartbeats.Load()
				time.Sleep(30 * time.Millisecond)
				assert.Equal(t, countAfterStop, oldClient.heartbeats.Load())
			} else {
				before := oldClient.heartbeats.Load()
				assert.Eventually(t, func() bool {
					return oldClient.heartbeats.Load() > before
				}, time.Second, 2*time.Millisecond)
			}
		})
	}
}
