package io.openkruise.agents.client.e2b;

import java.util.List;
import java.util.Map;

/** A volume request rejected with HTTP 429 (Go: RateLimitError). */
public class VolumeRateLimitException extends VolumeException {

    public VolumeRateLimitException(String message, int statusCode, String responseBody,
        Map<String, List<String>> responseHeaders) {
        super(message, statusCode, responseBody, responseHeaders);
    }
}
