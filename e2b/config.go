package e2b

import (
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/openkruise/agents-api/e2b/api"
	"github.com/openkruise/agents-api/runtime"
)

// Protocol defines the URL routing protocol.
// ProtocolNative uses subdomain-based routing; ProtocolPrivate uses path-based gateway routing.
type Protocol string

const (
	// ProtocolNative uses subdomain-based routing (original protocol).
	ProtocolNative Protocol = "native"
	// ProtocolPrivate uses path-based routing through a gateway.
	ProtocolPrivate Protocol = "private"
)

const (
	defaultDomain              = "your.domain.com"
	defaultScheme              = "https"
	defaultRequestTimeout      = 60 * time.Second
	defaultSandboxTimeout      = 300 // seconds
	defaultRuntimePort         = 49983
	defaultCodeInterpreterPort = 49999
)

// ConnectionConfig stores the configuration for connecting to E2B services.
type ConnectionConfig struct {
	// APIKey is the E2B API key for authentication.
	APIKey string
	// AccessToken is the OAuth2 access token (alternative to APIKey).
	AccessToken string
	// Domain is the base domain for E2B services (default: "your.domain.com").
	Domain string
	// Scheme is the URL scheme, "https" (default) or "http".
	Scheme string
	// Protocol determines the URL routing mode: ProtocolNative or ProtocolPrivate.
	Protocol Protocol
	// APIURL overrides the full API base URL. Highest priority, bypasses Protocol/Domain.
	APIURL string
	// SandboxBaseURL overrides the sandbox envd base URL pattern. Highest priority, bypasses Protocol/Domain.
	SandboxBaseURL string
	// Debug enables debug mode, skipping certain API calls.
	Debug bool
	// RequestTimeout is the timeout for HTTP requests.
	RequestTimeout time.Duration
	// requestTimeoutSet records that RequestTimeout was set explicitly
	// (NewConnectionConfig default excluded) through WithRequestTimeout, so
	// per-call overrides can be detected by fact rather than by value.
	requestTimeoutSet bool
	// RuntimePort is the port for the runtime service inside the sandbox.
	RuntimePort int
	// CodeInterpreterPort is the port for the code-interpreter service inside
	// the sandbox. Default: 49999. Unlike the runtime URL, the code
	// interpreter URL embeds this port (see GetCodeInterpreterURL).
	CodeInterpreterPort int
	// Headers contains additional headers to send with sandbox requests.
	Headers map[string]string
	// HTTPClient is a custom HTTP client to use for API requests.
	// If nil, a default client with RequestTimeout will be created.
	HTTPClient *http.Client
	// VolumeAPIURL overrides the volume content API base URL (official:
	// E2B_VOLUME_API_URL / opts.apiUrl). When empty, the content API is
	// addressed at the domain returned by Volume create/connect if present,
	// otherwise at the API URL (GetAPIURL).
	VolumeAPIURL string
	// VolumeStorageClass names the StorageClass used by VolumeApi.Create
	// (Agents header x-e2b-kruise-volume-storage-class). Empty resolves the
	// StorageClass annotated as the Agents default.
	VolumeStorageClass string
	// VolumeAccessMode is the PVC access mode used by VolumeApi.Create
	// (Agents header x-e2b-kruise-volume-access-mode): ReadWriteOnce,
	// ReadOnlyMany, ReadWriteMany or ReadWriteOncePod. Empty takes the
	// StorageClass default.
	VolumeAccessMode string
	// VolumeSize is the PVC size used by VolumeApi.Create, as a Kubernetes
	// quantity such as "10Gi" (Agents header x-e2b-kruise-volume-size).
	// Empty takes the StorageClass default.
	VolumeSize string
	// VolumeWaitSuccessSeconds bounds how long VolumeApi.Create waits for the
	// PVC to bind (Agents header x-e2b-kruise-volume-wait-success-seconds).
	// Zero uses the server default.
	VolumeWaitSuccessSeconds int

	// apiClient is a lazily-initialized shared API client.
	apiClient     *api.APIClient
	apiClientOnce sync.Once
}

// NewConnectionConfig creates a new ConnectionConfig with defaults and environment variable fallback.
func NewConnectionConfig(opts ...ConnectionConfigOption) *ConnectionConfig {
	config := &ConnectionConfig{
		Domain:              defaultDomain,
		Scheme:              defaultScheme,
		Protocol:            ProtocolNative,
		RequestTimeout:      defaultRequestTimeout,
		RuntimePort:         defaultRuntimePort,
		CodeInterpreterPort: defaultCodeInterpreterPort,
		Headers:             make(map[string]string),
	}

	// Apply environment variable defaults
	if apiKey := os.Getenv("X_API_KEY"); apiKey != "" {
		config.APIKey = apiKey
	}
	if accessToken := os.Getenv("X_ACCESS_TOKEN"); accessToken != "" {
		config.AccessToken = accessToken
	}
	if scheme := os.Getenv("SCHEME"); scheme != "" {
		config.Scheme = scheme
	}
	if protocol := os.Getenv("PROTOCOL"); protocol != "" {
		config.Protocol = Protocol(protocol)
	}
	if volumeAPIURL := os.Getenv("E2B_VOLUME_API_URL"); volumeAPIURL != "" {
		config.VolumeAPIURL = volumeAPIURL
	}

	// Apply options
	for _, opt := range opts {
		opt(config)
	}

	return config
}

// ConnectionConfigOption is a functional option for ConnectionConfig.
type ConnectionConfigOption func(*ConnectionConfig)

// WithAPIKey sets the API key.
func WithAPIKey(apiKey string) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.APIKey = apiKey
	}
}

// WithAccessToken sets the access token.
func WithAccessToken(accessToken string) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.AccessToken = accessToken
	}
}

// WithDomain sets the domain.
func WithDomain(domain string) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.Domain = domain
	}
}

// WithDebug enables debug mode.
func WithDebug(debug bool) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.Debug = debug
	}
}

// WithRequestTimeout sets the request timeout.
func WithRequestTimeout(timeout time.Duration) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.RequestTimeout = timeout
		c.requestTimeoutSet = true
	}
}

// WithScheme sets the URL scheme ("https" or "http").
func WithScheme(scheme string) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.Scheme = scheme
	}
}

// WithProtocol sets the URL routing protocol (ProtocolNative or ProtocolPrivate).
func WithProtocol(protocol Protocol) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.Protocol = protocol
	}
}

// WithAPIURL overrides the full API base URL. Highest priority, bypasses Protocol/Domain.
func WithAPIURL(apiURL string) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.APIURL = apiURL
	}
}

// WithSandboxBaseURL overrides the sandbox envd base URL. Highest priority, bypasses Protocol/Domain.
func WithSandboxBaseURL(sandboxBaseURL string) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.SandboxBaseURL = sandboxBaseURL
	}
}

// WithCodeInterpreterPort sets a custom code interpreter port (default 49999).
func WithCodeInterpreterPort(port int) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.CodeInterpreterPort = port
	}
}

// WithHTTPClient sets a custom HTTP client for API requests.
func WithHTTPClient(httpClient *http.Client) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.HTTPClient = httpClient
	}
}

// WithVolumeAPIURL overrides the volume content API base URL.
func WithVolumeAPIURL(url string) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.VolumeAPIURL = url
	}
}

// WithVolumeStorageClass sets the StorageClass for VolumeApi.Create (Agents
// extension x-e2b-kruise-volume-storage-class). Empty resolves the default.
func WithVolumeStorageClass(storageClass string) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.VolumeStorageClass = storageClass
	}
}

// WithVolumeAccessMode sets the PVC access mode for VolumeApi.Create (Agents
// extension x-e2b-kruise-volume-access-mode): ReadWriteOnce, ReadOnlyMany,
// ReadWriteMany or ReadWriteOncePod. Empty takes the StorageClass default.
func WithVolumeAccessMode(accessMode string) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.VolumeAccessMode = accessMode
	}
}

// WithVolumeSize sets the PVC size for VolumeApi.Create as a Kubernetes
// quantity such as "10Gi" (Agents extension x-e2b-kruise-volume-size).
func WithVolumeSize(size string) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.VolumeSize = size
	}
}

// WithVolumeWaitSuccessSeconds bounds how long VolumeApi.Create waits for the
// PVC to bind (Agents extension x-e2b-kruise-volume-wait-success-seconds).
func WithVolumeWaitSuccessSeconds(seconds int) ConnectionConfigOption {
	return func(c *ConnectionConfig) {
		c.VolumeWaitSuccessSeconds = seconds
	}
}

// GetAPIURL returns the base API URL.
func (c *ConnectionConfig) GetAPIURL() string {
	if c.APIURL != "" {
		return c.APIURL
	}
	scheme := c.getScheme()
	if c.Protocol == ProtocolPrivate {
		return fmt.Sprintf("%s://%s/kruise/api", scheme, c.Domain)
	}
	return fmt.Sprintf("%s://api.%s", scheme, c.Domain)
}

// GetSandboxURL returns the envd API URL for a given sandbox.
func (c *ConnectionConfig) GetSandboxURL(sandboxID string) string {
	if c.SandboxBaseURL != "" {
		return fmt.Sprintf("%s/%s", c.SandboxBaseURL, sandboxID)
	}
	scheme := c.getScheme()
	port := c.runtimePort()
	if c.Protocol == ProtocolPrivate {
		return fmt.Sprintf("%s://%s/kruise/%s/%d", scheme, c.Domain, sandboxID, port)
	}
	return fmt.Sprintf("%s://%d-%s.%s", scheme, port, sandboxID, c.Domain)
}

// GetCodeInterpreterURL returns the code-interpreter URL for a given sandbox.
// Unlike the runtime URL, the code-interpreter port is embedded in the URL
// (the two services listen on different ports):
//
//	NATIVE : <scheme>://<codeInterpreterPort>-<sandboxID>.<domain>
//	PRIVATE: <scheme>://<domain>/kruise/<sandboxID>/<codeInterpreterPort>
//
// When SandboxBaseURL is set, it takes priority and the same gateway URL as
// GetSandboxURL is returned (port routing via the "e2b-sandbox-port" header).
func (c *ConnectionConfig) GetCodeInterpreterURL(sandboxID string) string {
	if c.SandboxBaseURL != "" {
		return fmt.Sprintf("%s/%s", c.SandboxBaseURL, sandboxID)
	}
	scheme := c.getScheme()
	port := c.codeInterpreterPort()
	if c.Protocol == ProtocolPrivate {
		return fmt.Sprintf("%s://%s/kruise/%s/%d", scheme, c.Domain, sandboxID, port)
	}
	return fmt.Sprintf("%s://%d-%s.%s", scheme, port, sandboxID, c.Domain)
}

// runtimePort returns the configured runtime port, falling back to the
// default when unset or invalid.
func (c *ConnectionConfig) runtimePort() int {
	if c.RuntimePort > 0 {
		return c.RuntimePort
	}
	return defaultRuntimePort
}

// codeInterpreterPort returns the configured code-interpreter port, falling
// back to the default when unset or invalid.
func (c *ConnectionConfig) codeInterpreterPort() int {
	if c.CodeInterpreterPort > 0 {
		return c.CodeInterpreterPort
	}
	return defaultCodeInterpreterPort
}

// getScheme returns the URL scheme, defaulting to "https".
func (c *ConnectionConfig) getScheme() string {
	if c.Scheme != "" {
		return c.Scheme
	}
	return defaultScheme
}

// toEnvdConfig converts this ConnectionConfig into a runtime.Config for the envd client.
func (c *ConnectionConfig) toEnvdConfig(sandboxID string) *runtime.Config {
	cfg := &runtime.Config{
		Domain:           c.Domain,
		Scheme:           c.Scheme,
		RuntimePort:      c.RuntimePort,
		APIKey:           c.APIKey,
		RequestTimeout:   c.RequestTimeout,
		RuntimeToken:     c.AccessToken,
		CustomHTTPClient: c.HTTPClient,
	}

	// Pre-compute the full sandbox URL using the Protocol-aware logic so
	// the envd client can use it directly without knowing about Protocol.
	cfg.SandboxBaseURL = c.GetSandboxURL(sandboxID)

	// The code-interpreter service runs on its own port (49999): its URL
	// embeds that port instead of the runtime port. Propagate both the URL
	// and the port (sent as the "e2b-sandbox-port" header on requests).
	cfg.CodeInterpreterBaseURL = c.GetCodeInterpreterURL(sandboxID)
	cfg.CodeInterpreterPort = c.codeInterpreterPort()

	if len(c.Headers) > 0 {
		cfg.Headers = make(map[string]string, len(c.Headers))
		for k, v := range c.Headers {
			cfg.Headers[k] = v
		}
	}
	return cfg
}

// NewAPIClient returns a shared OpenAPI client configured for this connection.
// The client is lazily initialized on first call and reused across subsequent calls,
// sharing a single HTTP Transport and connection pool.
func (c *ConnectionConfig) NewAPIClient() *api.APIClient {
	c.apiClientOnce.Do(func() {
		cfg := api.NewConfiguration()
		cfg.Servers = api.ServerConfigurations{
			{URL: c.GetAPIURL()},
		}
		if c.HTTPClient != nil {
			cfg.HTTPClient = c.HTTPClient
		} else {
			cfg.HTTPClient = &http.Client{
				Timeout: c.RequestTimeout,
			}
		}
		if c.APIKey != "" {
			cfg.DefaultHeader["X-API-Key"] = c.APIKey
		}
		c.apiClient = api.NewAPIClient(cfg)
	})
	return c.apiClient
}

// withOptions returns a copy of c with the given options applied, for
// per-call connection overrides. The copy is made field by field on purpose:
// a shallow copy would carry apiClientOnce (a sync.Once, which go vet flags
// as a lock copy) and share the OpenAPI client, so overrides could leak into
// the base config. When a field is added to ConnectionConfig, add it here as
// well. Headers is cloned for the same reason: an option mutating the map must
// not affect the base config.
func (c *ConnectionConfig) withOptions(opts ...ConnectionConfigOption) *ConnectionConfig {
	if len(opts) == 0 {
		return c
	}
	var headers map[string]string
	if c.Headers != nil {
		headers = make(map[string]string, len(c.Headers))
		for k, v := range c.Headers {
			headers[k] = v
		}
	}
	derived := &ConnectionConfig{
		APIKey:                   c.APIKey,
		AccessToken:              c.AccessToken,
		Domain:                   c.Domain,
		Scheme:                   c.Scheme,
		Protocol:                 c.Protocol,
		APIURL:                   c.APIURL,
		SandboxBaseURL:           c.SandboxBaseURL,
		Debug:                    c.Debug,
		RequestTimeout:           c.RequestTimeout,
		requestTimeoutSet:        c.requestTimeoutSet,
		RuntimePort:              c.RuntimePort,
		CodeInterpreterPort:      c.CodeInterpreterPort,
		Headers:                  headers,
		HTTPClient:               c.HTTPClient,
		VolumeAPIURL:             c.VolumeAPIURL,
		VolumeStorageClass:       c.VolumeStorageClass,
		VolumeAccessMode:         c.VolumeAccessMode,
		VolumeSize:               c.VolumeSize,
		VolumeWaitSuccessSeconds: c.VolumeWaitSuccessSeconds,
	}
	for _, opt := range opts {
		opt(derived)
	}
	return derived
}
