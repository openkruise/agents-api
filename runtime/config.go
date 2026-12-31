// Package runtime provides a client that talks directly to the runtime service
// inside a sandbox for in-sandbox operations (filesystem and process).
package runtime

import (
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultDomain              = "domain.app"
	defaultScheme              = "http"
	defaultRequestTimeout      = 60 * time.Second
	defaultRuntimePort         = 49983
	defaultCodeInterpreterPort = 49999
	defaultAuthHeader          = "Basic cm9vdDo="

	// defaultStreamTimeout is the default lifetime of the streams the
	// official E2B SDK bounds by default: an input stream (StreamInput), a
	// PTY (Pty.Create, Pty.Connect) and a directory watch (WatchDir).
	defaultStreamTimeout = 60 * time.Second

	// keepalivePingSeconds is the keepalive interval in seconds, the value
	// sent in keepalivePingHeader.
	keepalivePingSeconds = 50

	// keepalivePingInterval is how long such a stream may stay idle before
	// the client asks the runtime to keep it alive. For input streams the
	// client sends the keepalive itself; the other streams send
	// keepalivePingHeader so the runtime sends the keepalives.
	keepalivePingInterval = keepalivePingSeconds * time.Second

	// keepalivePingHeader tells the runtime how often, in seconds, to send
	// a keepalive on a streaming RPC, keeping the stream alive through
	// proxies that would otherwise drop an idle connection.
	keepalivePingHeader = "Keepalive-Ping-Interval"
)

// keepalivePingHeaderValue is the value sent in keepalivePingHeader.
var keepalivePingHeaderValue = strconv.Itoa(keepalivePingSeconds)

// Config stores everything needed to address and authenticate against the runtime service.
type Config struct {
	// Domain is the base domain the runtime service is served from. Default: "domain.app".
	Domain string
	// Scheme is the URL scheme: "http" (default) or "https".
	Scheme string
	// RuntimePort is the port the runtime service listens on inside the sandbox.
	RuntimePort int
	// CodeInterpreterPort is the port the code-interpreter service listens on
	// inside the sandbox. Default: 49999. Requests are routed to this port
	// through the "e2b-sandbox-port" header (see CodeInterpreterHeaders).
	CodeInterpreterPort int
	// RuntimeToken is the token used to authenticate with the runtime.
	RuntimeToken string

	// SandboxBaseURL, when non-empty, fully overrides Scheme/Domain based URL
	// composition and is used as the base URL as-is; the sandbox ID is sent
	// in the "e2b-sandbox-id" header (see SandboxHeaders), not in the path.
	SandboxBaseURL string

	// CodeInterpreterBaseURL, when non-empty, fully overrides the code
	// interpreter base URL. Useful when the code-interpreter service is
	// addressed by a different URL than the runtime service (e.g. E2B
	// NATIVE/PRIVATE protocols embed the port in the URL). When empty,
	// CodeInterpreterURL falls back to SandboxURL and the port is routed
	// through the "e2b-sandbox-port" header.
	CodeInterpreterBaseURL string

	// AuthHeader is the value sent in the "Authorization" header to the runtime service.
	// Defaults to "Basic cm9vdDo=" (root with empty password) which matches
	// the stock runtime deployment.
	AuthHeader string
	// APIKey, when non-empty, is sent as "X-API-Key" header. Only useful when
	// the ingress in front of the runtime service also validates this header.
	APIKey string
	// Headers contains additional headers to send with every runtime request.
	Headers map[string]string

	// RequestTimeout is the client-level request timeout: it bounds single
	// requests (List, Kill, SendStdin) and, for Start/ConnectToProcess, the
	// wait for the command to start. Zero disables the single-request
	// timeout; the wait for the command to start then still falls back to
	// the 60s package default. See WithRequestTimeout for the full
	// semantics.
	RequestTimeout time.Duration

	// CustomHTTPClient is a custom HTTP client to use for runtime requests.
	// If nil, a default client with RequestTimeout will be created.
	CustomHTTPClient *http.Client

	// httpClient is a lazily-initialized shared HTTP client.
	// All sandbox clients created from this Config share the same Transport/connection pool.
	httpClient *http.Client
	httpOnce   sync.Once

	// streamingClient is a lazily-initialized HTTP client with no overall timeout,
	// used for streaming responses (e.g. ReadStream). It reuses the same
	// Transport/connection pool as httpClient so connections are pooled together.
	streamingClient *http.Client
	streamingOnce   sync.Once
}

// Option configures a Config.
type Option func(*Config)

// NewConfig builds a Config with defaults, environment-variable fallback and
// then user-supplied options applied in that order.
//
// Environment variables consumed:
//
//	SCHEME     -> Scheme
func NewConfig(opts ...Option) *Config {
	cfg := &Config{
		Domain:              defaultDomain,
		Scheme:              defaultScheme,
		RuntimePort:         defaultRuntimePort,
		CodeInterpreterPort: defaultCodeInterpreterPort,
		AuthHeader:          defaultAuthHeader,
		Headers:             make(map[string]string),
		RequestTimeout:      defaultRequestTimeout,
	}

	if v := os.Getenv("SCHEME"); v != "" {
		cfg.Scheme = v
	}

	for _, opt := range opts {
		opt(cfg)
	}
	return cfg
}

// WithDomain sets the runtime service domain.
func WithDomain(domain string) Option {
	return func(c *Config) { c.Domain = domain }
}

// WithScheme sets the URL scheme ("https" or "http").
func WithScheme(scheme string) Option {
	return func(c *Config) { c.Scheme = scheme }
}

// WithRuntimePort sets a custom runtime port.
func WithRuntimePort(port int) Option {
	return func(c *Config) { c.RuntimePort = port }
}

// WithCodeInterpreterPort sets a custom code-interpreter port (default 49999).
func WithCodeInterpreterPort(port int) Option {
	return func(c *Config) { c.CodeInterpreterPort = port }
}

// WithRuntimeToken sets a runtimeToken.
func WithRuntimeToken(runtimeToken string) Option {
	return func(c *Config) { c.RuntimeToken = runtimeToken }
}

// WithSandboxBaseURL fully overrides URL composition.
func WithSandboxBaseURL(url string) Option {
	return func(c *Config) { c.SandboxBaseURL = url }
}

// WithCodeInterpreterBaseURL fully overrides the code interpreter base URL.
// When unset, the code interpreter shares the runtime base URL and the port
// is routed via the "e2b-sandbox-port" header.
func WithCodeInterpreterBaseURL(url string) Option {
	return func(c *Config) { c.CodeInterpreterBaseURL = url }
}

// WithAuthHeader overrides the default runtime Authorization header.
func WithAuthHeader(header string) Option {
	return func(c *Config) { c.AuthHeader = header }
}

// WithAPIKey sets the optional X-API-Key header value.
func WithAPIKey(apiKey string) Option {
	return func(c *Config) { c.APIKey = apiKey }
}

// WithHeader adds (or overrides) a single custom header.
func WithHeader(key, value string) Option {
	return func(c *Config) {
		if c.Headers == nil {
			c.Headers = make(map[string]string)
		}
		c.Headers[key] = value
	}
}

// WithHeaders merges a map of custom headers.
func WithHeaders(headers map[string]string) Option {
	return func(c *Config) {
		if c.Headers == nil {
			c.Headers = make(map[string]string)
		}
		for k, v := range headers {
			c.Headers[k] = v
		}
	}
}

// WithRequestTimeout sets the client-level request timeout. It bounds
// single requests (List, Kill, SendStdin) — zero disables that timeout
// (unbounded) — and, for Start/ConnectToProcess, the wait for the command
// to start, where zero or negative falls back to the 60s package default:
// Go has no value that disables that wait (see RunOpts.RequestTimeout to
// override it per call).
func WithRequestTimeout(d time.Duration) Option {
	return func(c *Config) { c.RequestTimeout = d }
}

// WithHTTPClient sets a custom HTTP client for runtime requests.
// This allows users to configure TLS certificates, proxies, etc.
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *Config) { c.CustomHTTPClient = httpClient }
}

// WithConfig replaces the working Config with a pre-built one.
func WithConfig(cfg *Config) Option {
	return func(c *Config) {
		if cfg == nil {
			return
		}
		// Copy only exported fields; leave internal sync.Once and lazily-initialized
		// client fields zero-valued so each Config gets its own independent lifecycle.
		c.Domain = cfg.Domain
		c.Scheme = cfg.Scheme
		c.RuntimePort = cfg.RuntimePort
		c.CodeInterpreterPort = cfg.CodeInterpreterPort
		c.RuntimeToken = cfg.RuntimeToken
		c.SandboxBaseURL = cfg.SandboxBaseURL
		c.CodeInterpreterBaseURL = cfg.CodeInterpreterBaseURL
		c.AuthHeader = cfg.AuthHeader
		c.APIKey = cfg.APIKey
		c.RequestTimeout = cfg.RequestTimeout
		c.CustomHTTPClient = cfg.CustomHTTPClient
		// Defensive copy of the headers map so callers cannot mutate ours.
		if cfg.Headers != nil {
			c.Headers = make(map[string]string, len(cfg.Headers))
			for k, v := range cfg.Headers {
				c.Headers[k] = v
			}
		} else {
			c.Headers = nil
		}
	}
}

// SandboxURL returns the runtime base URL for a given sandbox ID.
// If SandboxBaseURL is set, it is returned as-is; otherwise composed from Scheme and Domain.
func (c *Config) SandboxURL(sandboxID string) string {
	if c.SandboxBaseURL != "" {
		return c.SandboxBaseURL
	}
	return fmt.Sprintf("%s://%s", c.scheme(), c.Domain)
}

// SandboxHeaders builds the headers map sent with every runtime request for sandboxID.
func (c *Config) SandboxHeaders(sandboxID string) map[string]string {
	headers := make(map[string]string, 4+len(c.Headers))

	auth := c.AuthHeader
	if auth == "" {
		auth = defaultAuthHeader
	}
	headers["Authorization"] = auth

	if c.APIKey != "" {
		headers["X-API-Key"] = c.APIKey
	}

	if c.RuntimeToken != "" {
		headers["X-Access-Token"] = c.RuntimeToken
	}
	headers["e2b-sandbox-id"] = sandboxID
	headers["e2b-sandbox-port"] = fmt.Sprintf("%d", c.runtimePort())

	// Header names are case-insensitive but map keys are not: a custom
	// "E2b-Sandbox-Port" would sit next to the "e2b-sandbox-port" written above
	// and the gateway could route on either. A custom name is lower-cased and
	// replaces every header above that differs in case only, so a custom
	// "authorization" overrides the default Authorization as well; the port
	// CodeInterpreterHeaders writes after this call is then the single value
	// on code-interpreter requests. The custom names are applied in sorted
	// order, so two spellings of one name in Headers (possible when the map
	// is assigned directly) resolve the same way as on the volume control
	// plane: the spelling that sorts last wins.
	keys := make([]string, 0, len(c.Headers))
	for k := range c.Headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		name := strings.ToLower(k)
		for existing := range headers {
			if strings.ToLower(existing) == name {
				delete(headers, existing)
			}
		}
		headers[name] = c.Headers[k]
	}
	return headers
}

// CodeInterpreterURL returns the base URL of the code-interpreter service for
// a given sandbox ID. When CodeInterpreterBaseURL is set (e.g. by the E2B
// client whose NATIVE/PRIVATE protocols embed the port in the URL), it is
// returned as-is. Otherwise the code-interpreter service shares the runtime
// base URL and the port is routed through the "e2b-sandbox-port" header (see
// CodeInterpreterHeaders).
func (c *Config) CodeInterpreterURL(sandboxID string) string {
	if c.CodeInterpreterBaseURL != "" {
		return c.CodeInterpreterBaseURL
	}
	return c.SandboxURL(sandboxID)
}

// CodeInterpreterHeaders builds the headers sent with every code-interpreter
// request: the runtime sandbox headers with "e2b-sandbox-port" overridden to
// CodeInterpreterPort (49999 by default).
func (c *Config) CodeInterpreterHeaders(sandboxID string) map[string]string {
	headers := c.SandboxHeaders(sandboxID)
	headers["e2b-sandbox-port"] = fmt.Sprintf("%d", c.codeInterpreterPort())
	return headers
}

// runtimePort returns the configured runtime port, falling back to the
// default when unset or invalid.
func (c *Config) runtimePort() int {
	if c.RuntimePort > 0 {
		return c.RuntimePort
	}
	return defaultRuntimePort
}

// codeInterpreterPort returns the configured code-interpreter port, falling
// back to the default when unset or invalid.
func (c *Config) codeInterpreterPort() int {
	if c.CodeInterpreterPort > 0 {
		return c.CodeInterpreterPort
	}
	return defaultCodeInterpreterPort
}

// HTTPClient returns the lazily-initialized shared http.Client.
// If a custom HTTPClient was provided via WithHTTPClient, it will be used.
// Otherwise, a default client with RequestTimeout will be created.
func (c *Config) HTTPClient() *http.Client {
	c.httpOnce.Do(func() {
		if c.CustomHTTPClient != nil {
			c.httpClient = c.CustomHTTPClient
		} else {
			c.httpClient = &http.Client{Timeout: c.RequestTimeout}
		}
	})
	return c.httpClient
}

// StreamingHTTPClient returns a lazily-initialized http.Client with no overall
// timeout, suitable for streaming responses where the caller controls
// cancellation/deadline via ctx.
//
// If a custom HTTPClient was provided via WithHTTPClient, it is shallow-copied
// with Timeout set to 0, preserving the same Transport and connection pool.
// Otherwise, a new client sharing the default Transport is created.
func (c *Config) StreamingHTTPClient() *http.Client {
	c.streamingOnce.Do(func() {
		base := c.HTTPClient() // ensure httpClient is initialized first
		if c.CustomHTTPClient != nil {
			// Shallow copy the custom client and disable the overall timeout.
			copied := *c.CustomHTTPClient
			copied.Timeout = 0
			c.streamingClient = &copied
		} else {
			// Reuse the same Transport (nil → http.DefaultTransport) with no timeout.
			c.streamingClient = &http.Client{
				Transport: base.Transport,
				Timeout:   0,
			}
		}
	})
	return c.streamingClient
}

func (c *Config) scheme() string {
	if c.Scheme != "" {
		return c.Scheme
	}
	return defaultScheme
}
