package io.openkruise.agents.client.e2b;

import java.util.List;
import java.util.Map;

/** A volume request rejected with HTTP 401 (Go: AuthenticationError). */
public class VolumeAuthenticationException extends VolumeException {

    public VolumeAuthenticationException(String message, int statusCode, String responseBody,
        Map<String, List<String>> responseHeaders) {
        super(message, statusCode, responseBody, responseHeaders);
    }
}
