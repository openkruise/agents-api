package io.openkruise.agents.client.e2b;

import java.util.List;
import java.util.Map;

/** A volume request rejected with HTTP 503 (Go: ServiceBusyError). */
public class VolumeServiceBusyException extends VolumeException {

    public VolumeServiceBusyException(String message, int statusCode, String responseBody,
        Map<String, List<String>> responseHeaders) {
        super(message, statusCode, responseBody, responseHeaders);
    }
}
