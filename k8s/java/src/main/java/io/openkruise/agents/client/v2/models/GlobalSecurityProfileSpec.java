package io.openkruise.agents.client.v2.models;

@com.fasterxml.jackson.annotation.JsonInclude(com.fasterxml.jackson.annotation.JsonInclude.Include.NON_NULL)
@com.fasterxml.jackson.annotation.JsonPropertyOrder({"audit","inputs","priority","rules","selector","tcpRules"})
@com.fasterxml.jackson.databind.annotation.JsonDeserialize(using = com.fasterxml.jackson.databind.JsonDeserializer.None.class)
public class GlobalSecurityProfileSpec implements io.fabric8.kubernetes.api.model.KubernetesResource {

    /**
     * Audit defines the audit actions inherited by rules that do not configure
     * their own Audit list. Applies only to HTTP rules, never TLS rules.
     */
    @com.fasterxml.jackson.annotation.JsonProperty("audit")
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("Audit defines the audit actions inherited by rules that do not configure\ntheir own Audit list. Applies only to HTTP rules, never TLS rules.")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.Audit> audit;

    public java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.Audit> getAudit() {
        return audit;
    }

    public void setAudit(java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.Audit> audit) {
        this.audit = audit;
    }

    /**
     * Inputs defines named values available to CEL expressions and Go
     * templates in this profile.
     */
    @com.fasterxml.jackson.annotation.JsonProperty("inputs")
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("Inputs defines named values available to CEL expressions and Go\ntemplates in this profile.")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.Inputs> inputs;

    public java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.Inputs> getInputs() {
        return inputs;
    }

    public void setInputs(java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.Inputs> inputs) {
        this.inputs = inputs;
    }

    /**
     * Priority determines evaluation order when multiple profiles match a Pod.
     * Lower values run first. Ties are resolved by creation time, name, and
     * namespace. Defaults to DefaultSecurityProfilePriority.
     */
    @com.fasterxml.jackson.annotation.JsonProperty("priority")
    @io.fabric8.generator.annotation.Min(0.0)
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("Priority determines evaluation order when multiple profiles match a Pod.\nLower values run first. Ties are resolved by creation time, name, and\nnamespace. Defaults to DefaultSecurityProfilePriority.")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private Integer priority = 1000;

    public Integer getPriority() {
        return priority;
    }

    public void setPriority(Integer priority) {
        this.priority = priority;
    }

    /**
     * Rules is the ordered rule chain. TLS selection uses the first matching
     * rule; HTTP processing accumulates matching HTTP rules until a terminal
     * action. Rules from matching profiles are combined in profile evaluation
     * order. Requests without a terminal decision continue to TCPRules.
     */
    @com.fasterxml.jackson.annotation.JsonProperty("rules")
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("Rules is the ordered rule chain. TLS selection uses the first matching\nrule; HTTP processing accumulates matching HTTP rules until a terminal\naction. Rules from matching profiles are combined in profile evaluation\norder. Requests without a terminal decision continue to TCPRules.")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.Rules> rules;

    public java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.Rules> getRules() {
        return rules;
    }

    public void setRules(java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.Rules> rules) {
        this.rules = rules;
    }

    /**
     * Selector chooses the Pods to which this profile applies. An empty
     * selector matches every Pod in scope.
     */
    @com.fasterxml.jackson.annotation.JsonProperty("selector")
    @io.fabric8.generator.annotation.Required()
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("Selector chooses the Pods to which this profile applies. An empty\nselector matches every Pod in scope.")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private io.openkruise.agents.client.v2.models.globalsecurityprofilespec.Selector selector;

    public io.openkruise.agents.client.v2.models.globalsecurityprofilespec.Selector getSelector() {
        return selector;
    }

    public void setSelector(io.openkruise.agents.client.v2.models.globalsecurityprofilespec.Selector selector) {
        this.selector = selector;
    }

    /**
     * TCPRules authorizes forwarding destinations at the egress gateway.
     * Evaluate profiles in priority order. Within each profile, evaluate
     * applicable application Rules before TCPRules. HTTP Block, Proxy and
     * Bypass and explicit TLS Passthrough and Deny skip remaining TCPRules.
     * Header and token changes alone allow evaluation to continue. The first
     * matching TCP rule ends evaluation across profiles. If no profile makes
     * a decision, the default is allow.
     *
     * HTTP Proxy and TLS Passthrough with Proxy skip remaining TCPRules for
     * both the origin and proxy. Earlier terminal denials still stand.
     * Independent gateway restrictions and sandbox TrafficPolicy still apply.
     *
     * The native gateway rejects inspected TLS with missing or malformed SNI
     * and closes connections on protocol detection timeout. Raw TCP and
     * unmatched TLS with valid SNI use the original destination.
     * HTTP requests forwarded without an upstream proxy, including those
     * after gateway TLS termination, use the resolved forwarding IP and port.
     * For non-HTTP traffic after TLS termination, the gateway resolves the
     * outer SNI and checks the resulting IP and original port against TCPRules.
     * A statically configured endpoint keeps its original address.
     * For example, in an IPv4 deployment:
     *
     *     tcpRules:
     *     - name: allow-database
     *       match:
     *       - cidrs: ["10.20.0.0/16"]
     *         ports: [5432]
     *       action: Allow
     *     - name: deny-other-ipv4
     *       match:
     *       - cidrs: ["0.0.0.0/0"]
     *       action: Deny
     */
    @com.fasterxml.jackson.annotation.JsonProperty("tcpRules")
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("TCPRules authorizes forwarding destinations at the egress gateway.\nEvaluate profiles in priority order. Within each profile, evaluate\napplicable application Rules before TCPRules. HTTP Block, Proxy and\nBypass and explicit TLS Passthrough and Deny skip remaining TCPRules.\nHeader and token changes alone allow evaluation to continue. The first\nmatching TCP rule ends evaluation across profiles. If no profile makes\na decision, the default is allow.\n\nHTTP Proxy and TLS Passthrough with Proxy skip remaining TCPRules for\nboth the origin and proxy. Earlier terminal denials still stand.\nIndependent gateway restrictions and sandbox TrafficPolicy still apply.\n\nThe native gateway rejects inspected TLS with missing or malformed SNI\nand closes connections on protocol detection timeout. Raw TCP and\nunmatched TLS with valid SNI use the original destination.\nHTTP requests forwarded without an upstream proxy, including those\nafter gateway TLS termination, use the resolved forwarding IP and port.\nFor non-HTTP traffic after TLS termination, the gateway resolves the\nouter SNI and checks the resulting IP and original port against TCPRules.\nA statically configured endpoint keeps its original address.\nFor example, in an IPv4 deployment:\n\n    tcpRules:\n    - name: allow-database\n      match:\n      - cidrs: [\"10.20.0.0/16\"]\n        ports: [5432]\n      action: Allow\n    - name: deny-other-ipv4\n      match:\n      - cidrs: [\"0.0.0.0/0\"]\n      action: Deny")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.TcpRules> tcpRules;

    public java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.TcpRules> getTcpRules() {
        return tcpRules;
    }

    public void setTcpRules(java.util.List<io.openkruise.agents.client.v2.models.globalsecurityprofilespec.TcpRules> tcpRules) {
        this.tcpRules = tcpRules;
    }
}

