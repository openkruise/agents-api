package io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules;

@com.fasterxml.jackson.annotation.JsonInclude(com.fasterxml.jackson.annotation.JsonInclude.Include.NON_NULL)
@com.fasterxml.jackson.annotation.JsonPropertyOrder({"audit","block","bypass","headerManipulation","httpCallout","mcpToolPolicy","proxy","tls","tokenTransformation"})
@com.fasterxml.jackson.databind.annotation.JsonDeserialize(using = com.fasterxml.jackson.databind.JsonDeserializer.None.class)
public class Actions implements io.fabric8.kubernetes.api.model.KubernetesResource {

    /**
     * Audit lists rule-specific audit actions. A non-empty list replaces the
     * profile-level Audit list for this rule. An empty list inherits the
     * profile-level list.
     */
    @com.fasterxml.jackson.annotation.JsonProperty("audit")
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("Audit lists rule-specific audit actions. A non-empty list replaces the\nprofile-level Audit list for this rule. An empty list inherits the\nprofile-level list.")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.Audit> audit;

    public java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.Audit> getAudit() {
        return audit;
    }

    public void setAudit(java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.Audit> audit) {
        this.audit = audit;
    }

    /**
     * Block is a terminal action that returns a configured HTTP response
     * to the client without forwarding upstream.
     */
    @com.fasterxml.jackson.annotation.JsonProperty("block")
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("Block is a terminal action that returns a configured HTTP response\nto the client without forwarding upstream.")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.Block block;

    public io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.Block getBlock() {
        return block;
    }

    public void setBlock(io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.Block block) {
        this.block = block;
    }

    /**
     * Bypass runs last in every HTTP rule. Block or a denying MCPToolPolicy
     * still rejects the request. Bypass preserves earlier mutations, forwards
     * the request and skips remaining HTTP rules and TCPRules across profiles.
     * Independent platform authorization still applies. False is equivalent
     * to omission.
     */
    @com.fasterxml.jackson.annotation.JsonProperty("bypass")
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("Bypass runs last in every HTTP rule. Block or a denying MCPToolPolicy\nstill rejects the request. Bypass preserves earlier mutations, forwards\nthe request and skips remaining HTTP rules and TCPRules across profiles.\nIndependent platform authorization still applies. False is equivalent\nto omission.")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private Boolean bypass;

    public Boolean getBypass() {
        return bypass;
    }

    public void setBypass(Boolean bypass) {
        this.bypass = bypass;
    }

    /**
     * HeaderManipulation sets or removes plaintext request headers.
     * Non-terminal. Values are stored verbatim — use TokenTransformation
     * for credentials.
     */
    @com.fasterxml.jackson.annotation.JsonProperty("headerManipulation")
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("HeaderManipulation sets or removes plaintext request headers.\nNon-terminal. Values are stored verbatim — use TokenTransformation\nfor credentials.")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.HeaderManipulation headerManipulation;

    public io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.HeaderManipulation getHeaderManipulation() {
        return headerManipulation;
    }

    public void setHeaderManipulation(io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.HeaderManipulation headerManipulation) {
        this.headerManipulation = headerManipulation;
    }

    /**
     * HTTPCallout delegates the request, the upstream response, or both to a
     * named HTTP callout provider. Non-terminal unless the provider returns an
     * immediate response or a fail-closed error occurs. For example:
     *
     *     httpCallout:
     *       provider:
     *         name: content-scanner
     *       request:
     *         headers:
     *           enabled: true
     *           filter:
     *             allowList: [content-type, x-request-id]
     *         body:
     *           enabled: true
     *           maxBytes: 1048576
     *       failStrategy: Block
     */
    @com.fasterxml.jackson.annotation.JsonProperty("httpCallout")
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("HTTPCallout delegates the request, the upstream response, or both to a\nnamed HTTP callout provider. Non-terminal unless the provider returns an\nimmediate response or a fail-closed error occurs. For example:\n\n    httpCallout:\n      provider:\n        name: content-scanner\n      request:\n        headers:\n          enabled: true\n          filter:\n            allowList: [content-type, x-request-id]\n        body:\n          enabled: true\n          maxBytes: 1048576\n      failStrategy: Block")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.HttpCallout httpCallout;

    public io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.HttpCallout getHttpCallout() {
        return httpCallout;
    }

    public void setHttpCallout(io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.HttpCallout httpCallout) {
        this.httpCallout = httpCallout;
    }

    /**
     * MCPToolPolicy defines inline MCP tool access control rules.
     * Non-terminal when the policy allows; terminal (like Block) when
     * denied.
     */
    @com.fasterxml.jackson.annotation.JsonProperty("mcpToolPolicy")
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("MCPToolPolicy defines inline MCP tool access control rules.\nNon-terminal when the policy allows; terminal (like Block) when\ndenied.")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.McpToolPolicy mcpToolPolicy;

    public io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.McpToolPolicy getMcpToolPolicy() {
        return mcpToolPolicy;
    }

    public void setMcpToolPolicy(io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.McpToolPolicy mcpToolPolicy) {
        this.mcpToolPolicy = mcpToolPolicy;
    }

    /**
     * Proxy selects an unauthenticated upstream proxy for HTTP/HTTPS
     * requests. HTTPS origins require gateway TLS termination before HTTP
     * inspection. Proxy preserves earlier mutations and skips all remaining
     * HTTP rules and TCPRules across matching profiles. Bypass in the same
     * HTTP rule is redundant. Place required denials before Proxy.
     * Explicit client proxy requests, client CONNECT tunnels and Sandbox
     * inline rules are unsupported.
     * With explicit TLS Passthrough, Proxy instead selects a connection-level
     * HTTP/HTTPS CONNECT tunnel to the origin, carrying client TLS unchanged.
     * HTTP, body, and MCP inspection or modification are unavailable in this mode.
     * In both modes, remaining TCPRules are skipped for both the origin and
     * proxy. Earlier terminal decisions and independent platform restrictions
     * still apply.
     */
    @com.fasterxml.jackson.annotation.JsonProperty("proxy")
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("Proxy selects an unauthenticated upstream proxy for HTTP/HTTPS\nrequests. HTTPS origins require gateway TLS termination before HTTP\ninspection. Proxy preserves earlier mutations and skips all remaining\nHTTP rules and TCPRules across matching profiles. Bypass in the same\nHTTP rule is redundant. Place required denials before Proxy.\nExplicit client proxy requests, client CONNECT tunnels and Sandbox\ninline rules are unsupported.\nWith explicit TLS Passthrough, Proxy instead selects a connection-level\nHTTP/HTTPS CONNECT tunnel to the origin, carrying client TLS unchanged.\nHTTP, body, and MCP inspection or modification are unavailable in this mode.\nIn both modes, remaining TCPRules are skipped for both the origin and\nproxy. Earlier terminal decisions and independent platform restrictions\nstill apply.")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.Proxy proxy;

    public io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.Proxy getProxy() {
        return proxy;
    }

    public void setProxy(io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.Proxy proxy) {
        this.proxy = proxy;
    }

    /**
     * TLS selects a connection action using visible SNI and the original
     * destination port. This rule does not participate in HTTP processing.
     */
    @com.fasterxml.jackson.annotation.JsonProperty("tls")
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("TLS selects a connection action using visible SNI and the original\ndestination port. This rule does not participate in HTTP processing.")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.Tls tls;

    public io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.Tls getTls() {
        return tls;
    }

    public void setTls(io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.Tls tls) {
        this.tls = tls;
    }

    /**
     * TokenTransformation rewrites request credentials.
     * Non-terminal.
     */
    @com.fasterxml.jackson.annotation.JsonProperty("tokenTransformation")
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("TokenTransformation rewrites request credentials.\nNon-terminal.")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.TokenTransformation tokenTransformation;

    public io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.TokenTransformation getTokenTransformation() {
        return tokenTransformation;
    }

    public void setTokenTransformation(io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions.TokenTransformation tokenTransformation) {
        this.tokenTransformation = tokenTransformation;
    }
}

