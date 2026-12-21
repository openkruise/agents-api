package io.openkruise.agents.client.e2b;

import com.google.gson.Gson;
import com.google.gson.JsonElement;
import com.google.gson.JsonObject;
import com.google.gson.JsonParser;
import com.google.gson.JsonPrimitive;
import com.google.gson.JsonSyntaxException;
import com.google.gson.reflect.TypeToken;
import io.openkruise.agents.client.e2b.api.invoker.ApiException;
import okhttp3.HttpUrl;
import okhttp3.MediaType;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.RequestBody;
import okhttp3.Response;
import okhttp3.ResponseBody;

import java.io.IOException;
import java.lang.reflect.Type;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Map;
import java.util.concurrent.TimeUnit;

/**
 * Manages the volume lifecycle on the E2B control plane (Go: VolumeApi):
 * create, connect, get info, list and destroy. The volume content operations
 * of the official SDK are not part of this client, see {@link Volume}.
 *
 * <p>The control plane is called directly rather than through the generated
 * {@code VolumesApi}, so that the Agents storage headers can be passed per call
 * and the responses decode leniently.
 */
public class VolumeApi {

    static final String WAIT_SUCCESS_SECONDS_HEADER = "x-e2b-kruise-volume-wait-success-seconds";

    /**
     * The time the Agents server waits for a PVC to bind when the wait header is
     * omitted, empty or not positive (consts.DefaultWaitBoundPVCTimeout there).
     */
    static final int DEFAULT_WAIT_SECONDS = 60;

    private static final long DEFAULT_WAIT_NANOS = TimeUnit.SECONDS.toNanos(DEFAULT_WAIT_SECONDS);

    /**
     * The largest timeout OkHttp accepts, in milliseconds. A longer one is
     * capped here rather than dropped: a positive budget stays finite.
     */
    static final long MAX_CALL_TIMEOUT_MS = Integer.MAX_VALUE;

    private static final String DATA_MISSING = "response data is missing";
    private static final Type VOLUME_LIST_TYPE = new TypeToken<List<VolumeData>>() { }.getType();
    private static final MediaType JSON = MediaType.parse("application/json");

    private final ConnectionConfig config;
    private final Gson gson = new Gson();
    private volatile OkHttpClient baseClient;

    /**
     * @param config the connection configuration; the API URL, API key, headers,
     *               request timeout and HTTP client of the volume requests
     */
    public VolumeApi(ConnectionConfig config) {
        if (config == null) {
            throw new IllegalArgumentException("config cannot be null");
        }
        this.config = config;
    }

    /**
     * Creates a new volume (official: Volume.create) without storage headers:
     * the server fills the storage options from its defaults.
     */
    public Volume create(String name) throws ApiException {
        return create(name, null);
    }

    /**
     * Creates a new volume (official: Volume.create). The Agents storage
     * options are passed as the raw {@code x-e2b-kruise-volume-*} headers, the
     * counterpart of the {@code headers} connection option of the official SDK:
     * {@code x-e2b-kruise-volume-size}, {@code -storage-class},
     * {@code -access-mode} and {@code -wait-success-seconds}. A header left out
     * is filled only from the StorageClass annotations
     * {@code e2b.agents.kruise.io/default-volume-size} and
     * {@code e2b.agents.kruise.io/default-volume-access-mode}; the access mode
     * is required, so omitting it without the annotation fails with 400.
     *
     * <p>The per-call headers replace the configured ones of the same name,
     * compared case-insensitively. The server may wait for the PVC to bind, by
     * default 60s; the client timeout of this call covers that wait on top of a
     * positive request timeout, since a client that gives up earlier never
     * learns the volume ID and the caller cannot clean the volume up.
     *
     * @param name the volume name
     * @param headers the per-call headers, may be null
     */
    public Volume create(String name, Map<String, String> headers) throws ApiException {
        Map<String, String> merged = mergedHeaders(headers);
        VolumeData data = required(this.<VolumeData>request(clientFor(createTimeoutMs(merged)), "POST", url("volumes"),
            Collections.singletonMap("name", name), merged, VolumeData.class, null));
        return toVolume(data, config);
    }

    /**
     * Connects to an existing volume by its ID (official: Volume.connect): the
     * same lookup as {@link #getInfo}, which returns a handle instead of the
     * description.
     *
     * @throws VolumeNotFoundException when the volume does not exist
     */
    public Volume connect(String volumeID) throws ApiException {
        return toVolume(getVolumeData(volumeID), config);
    }

    /**
     * Returns the description and auth token of a volume (official:
     * Volume.getInfo).
     *
     * @throws VolumeNotFoundException when the volume does not exist
     */
    public VolumeAndToken getInfo(String volumeID) throws ApiException {
        VolumeData data = getVolumeData(volumeID);
        return new VolumeAndToken(orEmpty(data.volumeID), orEmpty(data.name), orEmpty(data.token), orEmpty(data.domain));
    }

    /**
     * Lists all volumes (official: Volume.list). A null or empty response body
     * yields an empty list.
     */
    public List<VolumeInfo> list() throws ApiException {
        Result<List<VolumeData>> result = this.<List<VolumeData>>request(clientFor(requestTimeoutMs()), "GET", url("volumes"),
            null, mergedHeaders(null), VOLUME_LIST_TYPE, null);
        List<VolumeInfo> volumes = new ArrayList<>();
        if (result.missing || result.value == null) {
            return volumes;
        }
        for (VolumeData data : result.value) {
            volumes.add(new VolumeInfo(orEmpty(data.volumeID), orEmpty(data.name)));
        }
        return volumes;
    }

    /**
     * Deletes a volume (official: Volume.destroy).
     *
     * @return false when the volume does not exist, true otherwise
     */
    public boolean destroy(String volumeID) throws ApiException {
        try {
            request(clientFor(requestTimeoutMs()), "DELETE", url("volumes", volumeID), null,
                mergedHeaders(null), null, volumeID);
        } catch (VolumeNotFoundException e) {
            return false;
        }
        return true;
    }

    private VolumeData getVolumeData(String volumeID) throws ApiException {
        VolumeData data = required(this.<VolumeData>request(clientFor(requestTimeoutMs()), "GET",
            url("volumes", volumeID), null, mergedHeaders(null), VolumeData.class, volumeID));
        return data;
    }

    /** The data a 2xx response has to carry: an empty or null body of create
     *  and the lookups is an error, where list yields an empty list. */
    private static <T> T required(Result<T> result) throws ApiException {
        if (result.missing || result.value == null) {
            throw new ApiException(DATA_MISSING);
        }
        return result.value;
    }

    private static Volume toVolume(VolumeData data, ConnectionConfig config) {
        return new Volume(orEmpty(data.volumeID), orEmpty(data.name), orEmpty(data.token), orEmpty(data.domain), config);
    }

    /** A string the response left out, as the Go client yields it: empty, not null. */
    private static String orEmpty(String value) {
        return value == null ? "" : value;
    }

    // ------------------------------------------------------------------
    // HTTP
    // ------------------------------------------------------------------

    /** The outcome of a 2xx request: the decoded value, or the absence of data. */
    private static final class Result<T> {
        final T value;
        final boolean missing;

        Result(T value, boolean missing) {
            this.value = value;
            this.missing = missing;
        }
    }

    /**
     * Sends a request to the volume control plane (/volumes) and decodes the
     * JSON body when {@code type} is not null. A non-2xx response is turned
     * into the exception mapping; a 404 yields a {@link VolumeNotFoundException}
     * for the given {@code notFoundVolumeID} instead. An empty 2xx body is
     * reported as missing data for the caller to interpret.
     *
     * <p>The configured and per-call headers are applied first and the
     * authentication header last, so that no caller-supplied header can
     * override the credentials.
     */
    private <T> Result<T> request(OkHttpClient client, String method, HttpUrl url,
        Map<String, String> body, Map<String, String> headers, Type type, String notFoundVolumeID)
        throws ApiException {
        Request.Builder builder = new Request.Builder().url(url);
        applyHeaders(builder, headers);
        if (config.getApiKey() != null && !config.getApiKey().isEmpty()) {
            builder.header("X-API-Key", config.getApiKey());
        }
        if (body != null) {
            builder.method(method, RequestBody.create(JSON, gson.toJson(body)));
        } else {
            builder.method(method, null);
        }
        try (Response response = client.newCall(builder.build()).execute()) {
            int status = response.code();
            Map<String, List<String>> responseHeaders = response.headers().toMultimap();
            if (status == 404 && notFoundVolumeID != null) {
                throw new VolumeNotFoundException(notFoundVolumeID, bodyOrEmpty(response), responseHeaders);
            }
            if (status < 200 || status >= 300) {
                throw httpError(response, status, responseHeaders);
            }
            if (type == null) {
                return new Result<>(null, false);
            }
            String content;
            try {
                content = bodyOf(response);
            } catch (IOException e) {
                throw new ApiException("failed to read volume response: " + e.getMessage(), e, status, responseHeaders, "");
            }
            if (content.trim().isEmpty()) {
                return new Result<>(null, true);
            }
            try {
                T value = gson.fromJson(content, type);
                return new Result<>(value, value == null);
            } catch (JsonSyntaxException e) {
                throw new ApiException("failed to decode volume response: " + e.getMessage(), e, status,
                    responseHeaders, content);
            }
        } catch (IOException e) {
            throw new ApiException(e);
        }
    }

    /**
     * Converts a non-2xx response into the error mapping of the official Python
     * SDK (handle_api_exception, e2b 2.68.0; Go: volumeHTTPError): 401, 429 and
     * 503 map to the dedicated exceptions with a fixed text prefixed by the
     * status, everything else to VolumeException as
     * "<status>: <message|body>".
     */
    private static ApiException httpError(Response response, int status, Map<String, List<String>> headers) {
        String body = bodyOrEmpty(response);
        JsonElement message = messageOf(body);
        String content = message == null ? body : render(message);
        switch (status) {
            case 401:
                return new VolumeAuthenticationException(
                    withMessage("401: Unauthorized, please check your credentials.", message, content),
                    status, body, headers);
            case 429:
                return new VolumeRateLimitException(
                    withMessage("429: Rate limit exceeded, please try again later.", message, content),
                    status, body, headers);
            case 503:
                return new VolumeServiceBusyException(
                    withMessage("503: Service temporarily unavailable, please retry.", message, content),
                    status, body, headers);
            default:
                return new VolumeException(status + ": " + content, status, body, headers);
        }
    }

    /** The fixed text, followed by " - " and the message when the message is truthy. */
    private static String withMessage(String text, JsonElement message, String content) {
        return message != null && truthy(message) ? text + " - " + content : text;
    }

    /**
     * Returns the "message" member of a JSON object body, or null when it is
     * absent or null or the body is not a JSON object, which makes the SDK use
     * the raw body. The body is used as text: e2b 2.68.0 keeps it as bytes and
     * renders a Python bytes literal there instead, such as b'not json', which
     * is not replicated.
     */
    private static JsonElement messageOf(String body) {
        try {
            JsonObject object = JsonParser.parseString(body).getAsJsonObject();
            JsonElement message = object.get("message");
            return message == null || message.isJsonNull() ? null : message;
        } catch (RuntimeException e) {
            // Not a JSON object: the body is used as it is.
        }
        return null;
    }

    /**
     * The message the way a Python f-string renders it. Python prints its own
     * repr of objects and arrays; they are rendered as JSON here, with the
     * keys of an object in the order of the body (the Go client sorts them).
     */
    private static String render(JsonElement message) {
        if (message.isJsonPrimitive()) {
            JsonPrimitive primitive = message.getAsJsonPrimitive();
            if (primitive.isBoolean()) {
                return primitive.getAsBoolean() ? "True" : "False";
            }
            return primitive.getAsString();
        }
        return message.toString();
    }

    /** Whether Python's "if message" holds for the message. */
    private static boolean truthy(JsonElement message) {
        if (message.isJsonPrimitive()) {
            JsonPrimitive primitive = message.getAsJsonPrimitive();
            if (primitive.isBoolean()) {
                return primitive.getAsBoolean();
            }
            if (primitive.isNumber()) {
                try {
                    return Double.parseDouble(primitive.getAsString()) != 0;
                } catch (NumberFormatException e) {
                    return true;
                }
            }
            return !primitive.getAsString().isEmpty();
        }
        return message.isJsonArray() ? message.getAsJsonArray().size() > 0
            : message.getAsJsonObject().size() > 0;
    }

    private static String bodyOf(Response response) throws IOException {
        ResponseBody body = response.body();
        return body == null ? "" : body.string();
    }

    /**
     * The body of an error response, or an empty one when it cannot be read:
     * the status and the headers have arrived already and decide the mapping,
     * and a 429 or 503 carries Retry-After in them.
     */
    private static String bodyOrEmpty(Response response) {
        try {
            return bodyOf(response);
        } catch (IOException e) {
            return "";
        }
    }

    // ------------------------------------------------------------------
    // Headers
    // ------------------------------------------------------------------

    /**
     * Merges the configured headers with the per-call ones. Names are compared
     * case-insensitively, so a per-call header replaces a configured one of the
     * same name in any spelling. Headers are applied in sorted name order, so a
     * name given in two spellings in one map resolves the same way on every
     * call: the spelling that sorts last wins, as on the Go client.
     */
    private Map<String, String> mergedHeaders(Map<String, String> callHeaders) {
        Map<String, String> merged = new java.util.LinkedHashMap<>();
        putSorted(merged, config.getHeaders());
        putSorted(merged, callHeaders);
        return merged;
    }

    private static void putSorted(Map<String, String> merged, Map<String, String> headers) {
        if (headers == null) {
            return;
        }
        List<String> names = new ArrayList<>(headers.keySet());
        Collections.sort(names);
        for (String name : names) {
            String value = headers.get(name);
            if (value != null) {
                merged.put(name.toLowerCase(java.util.Locale.ROOT), value);
            }
        }
    }

    private static void applyHeaders(Request.Builder builder, Map<String, String> headers) {
        List<String> names = new ArrayList<>(headers.keySet());
        Collections.sort(names);
        for (String name : names) {
            builder.header(name, headers.get(name));
        }
    }

    // ------------------------------------------------------------------
    // Timeouts
    // ------------------------------------------------------------------

    long requestTimeoutMs() {
        // 0 keeps the client without a timeout; a negative value is treated the
        // same way, as OkHttp has no "fail at once" timeout.
        return Math.max(config.getRequestTimeoutMs(), 0);
    }

    /**
     * The timeout of a create call: the request timeout plus the time the
     * server waits for the PVC to bind, following the server's own resolution.
     * A positive x-e2b-kruise-volume-wait-success-seconds (spaces and tabs
     * stripped, as OkHttp and the Go client do on the wire) is waited for as
     * given; an omitted, empty or not positive one means the server default of
     * 60s; a value the server rejects with 400 is not waited for at all.
     */
    long createTimeoutMs(Map<String, String> merged) {
        long timeoutMs = requestTimeoutMs();
        if (timeoutMs <= 0) {
            return timeoutMs;
        }
        long budget = timeoutMs + TimeUnit.NANOSECONDS.toMillis(waitNanos(merged));
        // A sum beyond the long range is beyond the cap as well.
        return bounded(budget < 0 ? Long.MAX_VALUE : budget);
    }

    /** Keeps a timeout within what OkHttp accepts: 0 stays 0, a longer one is capped. */
    static long bounded(long timeoutMs) {
        return timeoutMs <= 0 ? 0 : Math.min(timeoutMs, MAX_CALL_TIMEOUT_MS);
    }

    /**
     * The wait the server applies to create, in nanoseconds, derived the way
     * the server derives it: the header parsed as a 64-bit integer and turned
     * into a duration as seconds times a second, which wraps beyond the int64
     * range on the server as well. A non-positive result, like an omitted or
     * empty header, is the server default of 60s; a value the server rejects
     * with 400 is not waited for. The volume examples derive the same wait in
     * pvcWaitMillis for a custom client: the two derivations stay in sync.
     */
    static long waitNanos(Map<String, String> merged) {
        String value = merged.get(WAIT_SUCCESS_SECONDS_HEADER);
        if (value == null) {
            return DEFAULT_WAIT_NANOS;
        }
        String trimmed = trim(value);
        if (trimmed.isEmpty()) {
            return DEFAULT_WAIT_NANOS;
        }
        long seconds;
        try {
            seconds = Long.parseLong(trimmed);
        } catch (NumberFormatException e) {
            return 0;
        }
        long nanos = seconds * 1_000_000_000L;
        return nanos > 0 ? nanos : DEFAULT_WAIT_NANOS;
    }

    /** Removes leading and trailing spaces and tabs, the trimming HTTP applies to header values. */
    private static String trim(String value) {
        int start = 0;
        int end = value.length();
        while (start < end && (value.charAt(start) == ' ' || value.charAt(start) == '\t')) {
            start++;
        }
        while (end > start && (value.charAt(end - 1) == ' ' || value.charAt(end - 1) == '\t')) {
            end--;
        }
        return value.substring(start, end);
    }

    /**
     * Returns the client for one request: the custom HTTP client of the
     * configuration as it is, or a shared client whose call timeout is set per
     * request, 0 meaning none. A budget beyond what OkHttp accepts is capped
     * rather than failing before the request is sent. The shared client does not
     * follow redirects: OkHttp would forward X-API-Key to another origin. The
     * redirect policy of a custom client is the caller's.
     */
    OkHttpClient clientFor(long callTimeoutMs) {
        OkHttpClient custom = config.getHttpClient();
        if (custom != null) {
            return custom;
        }
        return baseClient().newBuilder().callTimeout(bounded(callTimeoutMs), TimeUnit.MILLISECONDS).build();
    }

    private OkHttpClient baseClient() {
        OkHttpClient result = baseClient;
        if (result == null) {
            synchronized (this) {
                if (baseClient == null) {
                    // The request timeout bounds a call as a whole (callTimeout), so
                    // the connect and write timeouts follow it and reads are not
                    // limited on their own: a create call waits for the server's
                    // PVC wait. 0 leaves every one of them unset. Redirects are
                    // not followed, so the API key is not sent to another origin.
                    long timeoutMs = bounded(requestTimeoutMs());
                    baseClient = new OkHttpClient.Builder()
                        .followRedirects(false)
                        .connectTimeout(timeoutMs, TimeUnit.MILLISECONDS)
                        .writeTimeout(timeoutMs, TimeUnit.MILLISECONDS)
                        .readTimeout(0, TimeUnit.MILLISECONDS)
                        .build();
                }
                result = baseClient;
            }
        }
        return result;
    }

    private HttpUrl url(String... segments) {
        HttpUrl base = HttpUrl.parse(config.getAPIURL());
        if (base == null) {
            throw new IllegalArgumentException("invalid API URL: " + config.getAPIURL());
        }
        HttpUrl.Builder builder = base.newBuilder();
        for (String segment : segments) {
            builder.addPathSegment(segment);
        }
        return builder.build();
    }

    /** The wire form of a volume, decoded leniently: unknown fields are ignored. */
    private static final class VolumeData {
        String volumeID;
        String name;
        String token;
        String domain;
    }
}
