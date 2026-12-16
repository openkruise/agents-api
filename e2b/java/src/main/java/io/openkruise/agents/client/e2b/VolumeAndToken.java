package io.openkruise.agents.client.e2b;

/**
 * Describes a volume together with its auth token (official: VolumeAndToken).
 */
public class VolumeAndToken extends VolumeInfo {

    private final String token;
    private final String domain;

    public VolumeAndToken(String volumeID, String name, String token, String domain) {
        super(volumeID, name);
        this.token = token;
        this.domain = domain;
    }

    /**
     * Returns the token that authenticates requests to the volume content API
     * in the official SDK. Reserved: the Agents server returns it empty.
     */
    public String getToken() {
        return token;
    }

    /**
     * Returns the destination of the volume content requests in the official
     * SDK. Reserved: empty on the Agents server.
     */
    public String getDomain() {
        return domain;
    }

    @Override
    public String toString() {
        return "VolumeAndToken{volumeID='" + getVolumeID() + "', name='" + getName()
            + "', domain='" + domain + "'}";
    }
}
