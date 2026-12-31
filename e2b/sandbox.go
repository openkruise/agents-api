package e2b

import (
	"context"
	"fmt"

	"github.com/openkruise/agents-api/e2b/api"
	"github.com/openkruise/agents-api/runtime"
)

// SandboxOption configures sandbox creation or connection behavior.
type SandboxOption func(*sandboxOptions)

// sandboxOptions holds all configurable parameters for creating or connecting to a sandbox.
type sandboxOptions struct {
	// Connection config options
	configOpts []ConnectionConfigOption

	// Create-specific options
	timeout             int32
	autoPause           *bool
	autoResume          *api.SandboxAutoResumeConfig
	allowInternetAccess *bool
	network             *api.SandboxNetworkConfig
	metadata            map[string]string
	envVars             map[string]string
	mcp                 map[string]interface{}
	volumeMounts        []api.SandboxVolumeMount
}

// WithTimeout sets the sandbox timeout in seconds.
func WithTimeout(timeout int32) SandboxOption {
	return func(o *sandboxOptions) {
		o.timeout = timeout
	}
}

// WithMetadata sets metadata key-value pairs for the sandbox.
func WithMetadata(metadata map[string]string) SandboxOption {
	return func(o *sandboxOptions) {
		o.metadata = metadata
	}
}

// WithEnvVars sets environment variables for the sandbox.
func WithEnvVars(envVars map[string]string) SandboxOption {
	return func(o *sandboxOptions) {
		o.envVars = envVars
	}
}

// WithAutoPause sets the auto-pause behavior.
func WithAutoPause(autoPause bool) SandboxOption {
	return func(o *sandboxOptions) {
		o.autoPause = &autoPause
	}
}

// WithSecure is kept only so that existing callers keep compiling.
//
// Deprecated: Kruise Agents ignores the secure field. The option no longer
// sets it: the create request carries no `secure` field whatever value is
// given here. CreateSandboxOpts.Secure remains for a deployment that needs
// the field on the wire.
func WithSecure(bool) SandboxOption {
	return func(*sandboxOptions) {}
}

// WithAutoResume sets the auto-resume configuration for the sandbox.
func WithAutoResume(autoResume *api.SandboxAutoResumeConfig) SandboxOption {
	return func(o *sandboxOptions) {
		o.autoResume = autoResume
	}
}

// WithAllowInternetAccess controls whether the sandbox can access the internet.
func WithAllowInternetAccess(allow bool) SandboxOption {
	return func(o *sandboxOptions) {
		o.allowInternetAccess = &allow
	}
}

// WithNetwork sets the network configuration for the sandbox.
func WithNetwork(network *api.SandboxNetworkConfig) SandboxOption {
	return func(o *sandboxOptions) {
		o.network = network
	}
}

// WithMcp sets the MCP configuration for the sandbox.
func WithMcp(mcp map[string]interface{}) SandboxOption {
	return func(o *sandboxOptions) {
		o.mcp = mcp
	}
}

// WithVolumeMounts sets the volume mounts for the sandbox.
func WithVolumeMounts(volumeMounts []api.SandboxVolumeMount) SandboxOption {
	return func(o *sandboxOptions) {
		o.volumeMounts = volumeMounts
	}
}

// WithConfig applies one or more ConnectionConfigOption to the sandbox.
func WithConfig(configOpts ...ConnectionConfigOption) SandboxOption {
	return func(o *sandboxOptions) {
		o.configOpts = append(o.configOpts, configOpts...)
	}
}

// Sandbox combines the management API (lifecycle) with the in-sandbox envd
// client (data plane: Files, Commands) via the embedded runtime.Client.
type Sandbox struct {
	*runtime.Client

	templateID  string
	envdVersion string
	config      *ConnectionConfig
	api         *SandboxApi
}

// Create creates a new sandbox from a template (defaults to "code-interpreter").
func Create(ctx context.Context, template string, opts ...SandboxOption) (*Sandbox, error) {
	options := applySandboxOptions(opts)
	config := NewConnectionConfig(options.configOpts...)

	if template == "" {
		template = "code-interpreter"
	}

	createOpts := CreateSandboxOpts{
		Template:            template,
		Timeout:             options.timeout,
		AutoPause:           options.autoPause,
		AutoResume:          options.autoResume,
		AllowInternetAccess: options.allowInternetAccess,
		Network:             options.network,
		Metadata:            options.metadata,
		EnvVars:             options.envVars,
		Mcp:                 options.mcp,
		VolumeMounts:        options.volumeMounts,
	}
	if createOpts.Timeout <= 0 {
		createOpts.Timeout = int32(defaultSandboxTimeout)
	}

	api := NewSandboxApi(config)

	resp, err := api.CreateSandbox(ctx, createOpts)
	if err != nil {
		// CreateSandbox already prefixes its errors ("failed to create sandbox: ...").
		return nil, err
	}

	sb := newSandbox(config, api, resp.SandboxID, resp.EnvdAccessToken, resp.TemplateID, resp.EnvdVersion)
	return sb, nil
}

// Connect connects to an existing sandbox by its ID, resuming it if paused.
func Connect(ctx context.Context, sandboxID string, opts ...SandboxOption) (*Sandbox, error) {
	options := applySandboxOptions(opts)
	config := NewConnectionConfig(options.configOpts...)

	timeout := options.timeout
	if timeout <= 0 {
		timeout = int32(defaultSandboxTimeout)
	}

	api := NewSandboxApi(config)

	resp, err := api.ConnectSandbox(ctx, sandboxID, timeout)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to sandbox: %w", err)
	}

	sb := newSandbox(config, api, resp.GetSandboxID(), resp.GetEnvdAccessToken(), resp.GetTemplateID(), resp.GetEnvdVersion())
	return sb, nil
}

// applySandboxOptions merges all SandboxOption into a sandboxOptions struct.
func applySandboxOptions(opts []SandboxOption) *sandboxOptions {
	options := &sandboxOptions{}
	for _, opt := range opts {
		opt(options)
	}
	return options
}

// newSandbox initializes a Sandbox with an envd client and management API.
func newSandbox(config *ConnectionConfig, api *SandboxApi, sandboxID, EnvdAccessToken, templateID, envdVersion string) *Sandbox {
	config.AccessToken = EnvdAccessToken
	client := runtime.NewWithConfig(sandboxID, config.toEnvdConfig(sandboxID))

	return &Sandbox{
		Client:      client,
		templateID:  templateID,
		envdVersion: envdVersion,
		config:      config,
		api:         api,
	}
}

// TemplateID returns the template identifier.
func (s *Sandbox) TemplateID() string {
	return s.templateID
}

// EnvdVersion returns the envd version reported by the management API.
func (s *Sandbox) EnvdVersion() string {
	return s.envdVersion
}

// GetInfo returns detailed information about this sandbox.
func (s *Sandbox) GetInfo(ctx context.Context) (*SandboxInfo, error) {
	return s.api.GetInfo(ctx, s.SandboxID())
}

// SetTimeout sets a new timeout for this sandbox.
func (s *Sandbox) SetTimeout(ctx context.Context, timeout int32) error {
	return s.api.SetTimeout(ctx, s.SandboxID(), timeout)
}

// Pause pauses this sandbox.
func (s *Sandbox) Pause(ctx context.Context) (string, error) {
	return s.api.Pause(ctx, s.SandboxID())
}

// Kill kills this sandbox.
func (s *Sandbox) Kill(ctx context.Context) (bool, error) {
	return s.api.Kill(ctx, s.SandboxID())
}

// UpdateNetwork replaces the network configuration of this sandbox.
// The configuration is replaced as a whole: fields that are left out are cleared.
func (s *Sandbox) UpdateNetwork(ctx context.Context, network SandboxNetworkUpdate) error {
	return s.api.UpdateNetwork(ctx, s.SandboxID(), network)
}

// CreateSnapshot creates a snapshot of this sandbox.
// The returned SnapshotID can be passed to Create to create a new sandbox from the snapshot.
func (s *Sandbox) CreateSnapshot(ctx context.Context, opts ...CreateSnapshotOpts) (*SnapshotInfo, error) {
	return s.api.CreateSnapshot(ctx, s.SandboxID(), opts...)
}

// ListSnapshots lists the snapshots created from this sandbox.
// As in the official SDK, the list is always scoped to this sandbox.
func (s *Sandbox) ListSnapshots(ctx context.Context, opts ...ListSnapshotsOpts) (*SnapshotListResult, error) {
	var o ListSnapshotsOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	o.SandboxID = s.SandboxID()
	return s.api.ListSnapshots(ctx, o)
}

// Close is an alias for Kill, intended for use with defer.
func (s *Sandbox) Close(ctx context.Context) error {
	_, err := s.Kill(ctx)
	return err
}
