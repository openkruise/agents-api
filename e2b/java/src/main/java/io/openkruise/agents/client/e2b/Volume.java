package io.openkruise.agents.client.e2b;

/**
 * A handle to a volume: its ID, name and auth token (official: the Volume
 * instance). Obtain one through {@link VolumeApi#create} or
 * {@link VolumeApi#connect}, or build one locally for an existing volume.
 *
 * <p>The volume content operations of the official SDK (reading, writing and
 * listing files) are not part of this client: the Agents server does not serve
 * the volume content API. Read and write a mounted volume from inside a
 * sandbox instead.
 */
public class Volume {

    private final String volumeID;
    private final String name;
    private final String token;
    private final String domain;
    private final ConnectionConfig config;

    /**
     * Creates a local handle to an existing volume; no API call is made.
     *
     * @param volumeID the volume ID
     * @param name the volume name
     * @param token the volume auth token of the official content API; empty on the Agents server
     * @param domain the destination of the official content API; empty on the Agents server
     * @param config the connection configuration, used by later operations on the volume
     */
    public Volume(String volumeID, String name, String token, String domain, ConnectionConfig config) {
        this.volumeID = volumeID;
        this.name = name;
        this.token = token;
        this.domain = domain;
        this.config = config;
    }

    /** Returns the volume ID, the only identifier the Agents server looks volumes up by. */
    public String getVolumeID() {
        return volumeID;
    }

    /** Returns the volume name given at creation. */
    public String getName() {
        return name;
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

    /** Returns the connection configuration this volume was created or connected with. */
    public ConnectionConfig getConfig() {
        return config;
    }

    @Override
    public String toString() {
        return "Volume{volumeID='" + volumeID + "', name='" + name + "'}";
    }
}
