package target

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"github.com/kyverno/policy-reporter/pkg/crd/api/targetconfig"
	"github.com/kyverno/policy-reporter/pkg/crd/api/targetconfig/v1alpha1"
	"github.com/kyverno/policy-reporter/pkg/helper"
)

type TargetType = string

const (
	Loki          TargetType = "Loki"
	Elasticsearch TargetType = "Elasticsearch"
	Slack         TargetType = "Slack"
	Discord       TargetType = "Discord"
	Teams         TargetType = "Teams"
	GoogleChat    TargetType = "GoogleChat"
	Jira          TargetType = "Jira"
	Telegram      TargetType = "Telegram"
	Webhook       TargetType = "Webhook"
	S3            TargetType = "S3"
	Kinesis       TargetType = "Kinesis"
	SecurityHub   TargetType = "SecurityHub"
	GCS           TargetType = "GCS"
	AlertManager  TargetType = "AlertManager"
	Splunk        TargetType = "Splunk"
)

type Targets struct {
	Loki          *targetconfig.Config[v1alpha1.LokiOptions]          `mapstructure:"loki"`
	Elasticsearch *targetconfig.Config[v1alpha1.ElasticsearchOptions] `mapstructure:"elasticsearch"`
	Slack         *targetconfig.Config[v1alpha1.SlackOptions]         `mapstructure:"slack"`
	Discord       *targetconfig.Config[v1alpha1.WebhookOptions]       `mapstructure:"discord"`
	Teams         *targetconfig.Config[v1alpha1.WebhookOptions]       `mapstructure:"teams"`
	Webhook       *targetconfig.Config[v1alpha1.WebhookOptions]       `mapstructure:"webhook"`
	GoogleChat    *targetconfig.Config[v1alpha1.WebhookOptions]       `mapstructure:"googleChat"`
	Jira          *targetconfig.Config[v1alpha1.JiraOptions]          `mapstructure:"jira"`
	Telegram      *targetconfig.Config[v1alpha1.TelegramOptions]      `mapstructure:"telegram"`
	S3            *targetconfig.Config[v1alpha1.S3Options]            `mapstructure:"s3"`
	Kinesis       *targetconfig.Config[v1alpha1.KinesisOptions]       `mapstructure:"kinesis"`
	SecurityHub   *targetconfig.Config[v1alpha1.SecurityHubOptions]   `mapstructure:"securityHub"`
	GCS           *targetconfig.Config[v1alpha1.GCSOptions]           `mapstructure:"gcs"`
	AlertManager  *targetconfig.Config[v1alpha1.HostOptions]          `mapstructure:"alertManager"`
	Splunk        *targetconfig.Config[v1alpha1.SplunkOptions]        `mapstructure:"splunk"`
}

type TargetConfig interface {
	Secret() string
}

type Target struct {
	ID               string
	Type             TargetType
	Client           Client
	ParentConfig     TargetConfig
	Config           TargetConfig
	Keepalive        time.Duration
	keepaliveRunning uint32 // Simple atomic flag
	cancelKeepalive  context.CancelFunc
}

func (t *Target) Secret() string {
	if t.Config.Secret() != "" {
		return t.Config.Secret()
	}

	return t.ParentConfig.Secret()
}

func (t *Target) StartKeepalive() {
	// Simple atomic check to prevent duplicates
	if !atomic.CompareAndSwapUint32(&t.keepaliveRunning, 0, 1) {
		zap.L().Info("keepalive already started for target: ", zap.String("target", t.Type))
		return
	}
	zap.L().Info("starting keepalive for target: ", zap.String("target", t.Type))

	ctx, cancel := context.WithCancel(context.Background())
	t.cancelKeepalive = cancel

	go func() {
		defer atomic.StoreUint32(&t.keepaliveRunning, 0)

		ticker := time.NewTicker(t.Keepalive)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				t.Client.SendHeartbeat()
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (t *Target) StopKeepalive() {
	if t.cancelKeepalive != nil {
		zap.L().Info("stopping keepalive for target: ", zap.String("target", t.Type))
		t.cancelKeepalive()
		t.cancelKeepalive = nil
		atomic.StoreUint32(&t.keepaliveRunning, 0)
	}
}

type Collection struct {
	mx      *sync.RWMutex
	targets map[string]*Target
}

func (c *Collection) AddTarget(key string, t *Target) {
	c.mx.Lock()
	if existing, exists := c.targets[key]; exists && existing != nil && existing != t {
		existing.StopKeepalive()
	}
	c.targets[key] = t
	c.mx.Unlock()
}

func (c *Collection) RemoveTarget(key string) {
	c.mx.Lock()
	if target, exists := c.targets[key]; exists {
		target.StopKeepalive()
		delete(c.targets, key)
	}
	c.mx.Unlock()
}

func (c *Collection) Update(t *Target) {
	c.mx.Lock()
	defer c.mx.Unlock()

	key := t.ID
	for k, existing := range c.targets {
		if existing != nil && existing.ID == t.ID {
			key = k
			break
		}
	}

	if existing, exists := c.targets[key]; exists && existing != nil && existing != t {
		existing.StopKeepalive()
	}

	c.targets[key] = t
}

func (c *Collection) Reset(ctx context.Context) bool {
	clients := c.SyncClients()

	for _, c := range clients {
		if err := c.Reset(ctx); err != nil {
			zap.L().Error("failed to reset target", zap.String("type", c.Type()), zap.String("name", c.Name()))
		}
	}

	return true
}

func (c *Collection) Targets() []*Target {
	c.mx.RLock()
	defer c.mx.RUnlock()

	return helper.ToList(c.targets)
}

func (c *Collection) Clients() []Client {
	c.mx.RLock()
	defer c.mx.RUnlock()

	filterFunc := func(t *Target) Client {
		return t.Client
	}

	return helper.MapSlice(c.targets, filterFunc)
}

func (c *Collection) Client(name string) Client {
	return helper.Find(c.Clients(), func(c Client) bool {
		return c.Name() == name
	}, nil)
}

func (c *Collection) SingleSendClients() []Client {
	return helper.Filter(c.Clients(), func(c Client) bool {
		return c.Type() == SingleSend
	})
}

func (c *Collection) SyncClients() []Client {
	return helper.Filter(c.Clients(), func(c Client) bool {
		return c.Type() == SyncSend
	})
}

func (c *Collection) BatchSendClients() []Client {
	return helper.Filter(c.Clients(), func(c Client) bool {
		return c.Type() == BatchSend
	})
}

func (c *Collection) UsesSecrets() bool {
	useSecrets := helper.Filter(c.Targets(), func(t *Target) bool {
		return t.Secret() != ""
	})

	return len(useSecrets) > 0
}

func (c *Collection) Empty() bool {
	return c.Length() == 0
}

func (c *Collection) Length() int {
	c.mx.RLock()
	defer c.mx.RUnlock()

	return len(c.targets)
}

// NewCollection creates a new target Collection.
func NewCollection(targets ...*Target) *Collection {
	collection := &Collection{
		targets: make(map[string]*Target, 0),
		mx:      new(sync.RWMutex),
	}

	for _, t := range targets {
		if t != nil {
			collection.Update(t)
		}
	}

	return collection
}
