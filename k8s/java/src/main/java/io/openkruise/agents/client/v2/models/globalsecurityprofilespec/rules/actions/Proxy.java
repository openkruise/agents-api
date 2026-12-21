package io.openkruise.agents.client.v2.models.globalsecurityprofilespec.rules.actions;

@com.fasterxml.jackson.annotation.JsonInclude(com.fasterxml.jackson.annotation.JsonInclude.Include.NON_NULL)
@com.fasterxml.jackson.annotation.JsonPropertyOrder({"url"})
@com.fasterxml.jackson.databind.annotation.JsonDeserialize(using = com.fasterxml.jackson.databind.JsonDeserializer.None.class)
public class Proxy implements io.fabric8.kubernetes.api.model.KubernetesResource {

    /**
     * URL is an absolute HTTP or HTTPS forward-proxy URL with an explicit
     * port (1-65535). Hosts may be DNS names, IPv4, or bracketed IPv6.
     * Admission checks only the string length and HTTP(S) scheme prefix.
     * Consumers must validate the complete URL before using it.
     * Userinfo, business paths, queries, and fragments are forbidden; a root
     * slash is accepted. HTTPS proxies require certificate verification.
     * The scheme, never the port, determines whether the proxy requires TLS
     * (require_tls in consumers); http://proxy:443 is plaintext to the proxy,
     * while https://proxy:80 requires TLS to the proxy.
     */
    @com.fasterxml.jackson.annotation.JsonProperty("url")
    @io.fabric8.generator.annotation.Required()
    @io.fabric8.generator.annotation.Pattern("^(?i:https?)://")
    @com.fasterxml.jackson.annotation.JsonPropertyDescription("URL is an absolute HTTP or HTTPS forward-proxy URL with an explicit\nport (1-65535). Hosts may be DNS names, IPv4, or bracketed IPv6.\nAdmission checks only the string length and HTTP(S) scheme prefix.\nConsumers must validate the complete URL before using it.\nUserinfo, business paths, queries, and fragments are forbidden; a root\nslash is accepted. HTTPS proxies require certificate verification.\nThe scheme, never the port, determines whether the proxy requires TLS\n(require_tls in consumers); http://proxy:443 is plaintext to the proxy,\nwhile https://proxy:80 requires TLS to the proxy.")
    @com.fasterxml.jackson.annotation.JsonSetter(nulls = com.fasterxml.jackson.annotation.Nulls.SKIP)
    private String url;

    public String getUrl() {
        return url;
    }

    public void setUrl(String url) {
        this.url = url;
    }
}

