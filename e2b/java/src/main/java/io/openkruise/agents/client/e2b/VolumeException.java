package io.openkruise.agents.client.e2b;

import io.openkruise.agents.client.e2b.api.invoker.ApiException;

import java.util.List;
import java.util.Map;

/**
 * A failed volume control-plane request (Go: VolumeError). The message is
 * "<status>: <message>", where the message is the one from the response body
 * when it carries one. The volume exceptions of the 401, 429 and 503 statuses
 * and the not-found case have their own subclasses.
 */
public class VolumeException extends ApiException {

    public VolumeException(String message, int statusCode, String responseBody,
        Map<String, List<String>> responseHeaders) {
        super(message, null, statusCode, responseHeaders, responseBody);
    }

    /** Returns the HTTP status of the response that produced this exception. */
    public int getStatusCode() {
        return getCode();
    }
}
