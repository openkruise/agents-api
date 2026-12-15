package io.openkruise.agents.client.e2b;

import java.util.List;
import java.util.Map;

/**
 * Thrown when the specified volume does not exist (HTTP 404), the Go
 * VolumeNotFoundError.
 */
public class VolumeNotFoundException extends VolumeException {

    private final String volumeID;

    public VolumeNotFoundException(String volumeID, String responseBody,
        Map<String, List<String>> responseHeaders) {
        super("404: Volume " + volumeID + " not found", 404, responseBody, responseHeaders);
        this.volumeID = volumeID;
    }

    /** Returns the ID of the volume that was not found. */
    public String getVolumeID() {
        return volumeID;
    }
}
