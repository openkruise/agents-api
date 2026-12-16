package io.openkruise.agents.client.e2b;

import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import io.openkruise.agents.client.e2b.api.invoker.ApiException;
import okhttp3.OkHttpClient;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.List;
import java.util.LinkedHashMap;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.TimeUnit;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNotNull;
import static org.junit.Assert.assertTrue;
import static org.junit.Assert.fail;

/**
 * Behavior tests for the volume control plane against an in-process HTTP
 * server, the Java counterpart of e2b/volume_test.go: the requests and their
 * headers, the response decoding, the error mapping and the create timeout
 * that covers the server-side PVC wait.
 */
public class VolumeApiTest {

    private HttpServer server;
    private volatile Handler handler;

    private interface Handler {
        Reply handle(Recorded request) throws Exception;
    }

    private static final class Reply {
        int status = 200;
        String body = "";
        long delayMs;

        static Reply json(int status, String body) {
            Reply reply = new Reply();
            reply.status = status;
            reply.body = body;
            return reply;
        }

        static Reply delayed(long delayMs, String body) {
            Reply reply = json(201, body);
            reply.delayMs = delayMs;
            return reply;
        }

        /** A response whose body is cut short: more bytes are declared than sent. */
        static Reply truncated(int status, String body) {
            Reply reply = json(status, body);
            reply.truncated = true;
            return reply;
        }

        boolean truncated;
        String retryAfter;
        String location;
    }

    private static final class Recorded {
        String method;
        String path;
        final Map<String, String> headers = new HashMap<>();
        final Map<String, Integer> counts = new HashMap<>();
        String body;
    }

    private static String read(InputStream in) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buffer = new byte[1024];
        int n;
        while ((n = in.read(buffer)) != -1) {
            out.write(buffer, 0, n);
        }
        return new String(out.toByteArray(), StandardCharsets.UTF_8);
    }

    /** ApiException.getMessage() prefixes the message and appends the response details. */
    private static String plainMessage(ApiException e) {
        return e.getMessage().split("\\R", 2)[0].substring("Message: ".length());
    }

    @Before
    public void startServer() throws IOException {
        handler = request -> new Reply();
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", exchange -> {
            try {
                Recorded recorded = new Recorded();
                recorded.method = exchange.getRequestMethod();
                recorded.path = exchange.getRequestURI().getRawPath();
                for (Map.Entry<String, List<String>> entry : exchange.getRequestHeaders().entrySet()) {
                    String name = entry.getKey().toLowerCase(Locale.ROOT);
                    List<String> values = entry.getValue();
                    recorded.headers.put(name, values.get(values.size() - 1));
                    recorded.counts.merge(name, values.size(), Integer::sum);
                }
                recorded.body = read(exchange.getRequestBody());
                Reply reply = handler.handle(recorded);
                if (reply.delayMs > 0) {
                    Thread.sleep(reply.delayMs);
                }
                byte[] bytes = reply.body.getBytes(StandardCharsets.UTF_8);
                exchange.getResponseHeaders().set("Content-Type", "application/json");
                if (reply.retryAfter != null) {
                    exchange.getResponseHeaders().set("Retry-After", reply.retryAfter);
                }
                if (reply.location != null) {
                    exchange.getResponseHeaders().set("Location", reply.location);
                }
                exchange.sendResponseHeaders(reply.status,
                    reply.truncated ? bytes.length + 50 : (bytes.length == 0 ? -1 : bytes.length));
                if (bytes.length > 0) {
                    exchange.getResponseBody().write(bytes, 0, reply.truncated ? bytes.length / 2 : bytes.length);
                }
            } catch (Exception e) {
                // Left to the test: the client sees a closed connection.
            } finally {
                exchange.close();
            }
        });
        server.start();
    }

    @After
    public void stopServer() {
        server.stop(0);
    }

    private String baseURL() {
        return "http://127.0.0.1:" + server.getAddress().getPort();
    }

    private ConnectionConfig config(long requestTimeoutMs) {
        return new ConnectionConfig.Builder()
            .apiKey("key")
            .apiURL(baseURL())
            .requestTimeoutMs(requestTimeoutMs)
            .build();
    }

    private static Map<String, String> headers(String... pairs) {
        Map<String, String> headers = new HashMap<>();
        for (int i = 0; i < pairs.length; i += 2) {
            headers.put(pairs[i], pairs[i + 1]);
        }
        return headers;
    }

    private static final Recorded[] LAST = new Recorded[1];

    private Handler recording(Reply reply) {
        return request -> {
            LAST[0] = request;
            return reply;
        };
    }

    // ------------------------------------------------------------------
    // Lifecycle
    // ------------------------------------------------------------------

    @Test
    public void testLifecycle() throws Exception {
        VolumeApi api = new VolumeApi(config(5000));
        final Recorded[] requests = new Recorded[5];
        handler = request -> {
            switch (request.method + " " + request.path) {
                case "POST /volumes":
                    requests[0] = request;
                    return Reply.json(201,
                        "{\"volumeID\":\"vol-1\",\"name\":\"v\",\"token\":\"\",\"domain\":\"\",\"extra\":1}");
                case "GET /volumes/vol-1":
                    requests[1] = request;
                    return Reply.json(200, "{\"volumeID\":\"vol-1\",\"name\":\"v\",\"token\":\"\",\"domain\":\"\"}");
                case "GET /volumes":
                    requests[2] = request;
                    return Reply.json(200,
                        "[{\"volumeID\":\"a\",\"name\":\"x\"},{\"volumeID\":\"b\",\"name\":\"y\"}]");
                case "DELETE /volumes/vol-1":
                    requests[3] = request;
                    Reply noContent = new Reply();
                    noContent.status = 204;
                    return noContent;
                default:
                    return Reply.json(500, "");
            }
        };

        Volume created = api.create("v");
        assertEquals("vol-1", created.getVolumeID());
        assertEquals("v", created.getName());
        assertEquals("", created.getToken());
        assertNotNull(requests[0]);
        assertEquals("{\"name\":\"v\"}", requests[0].body);
        assertEquals("key", requests[0].headers.get("x-api-key"));
        assertEquals("application/json; charset=utf-8", requests[0].headers.get("content-type"));

        Volume connected = api.connect("vol-1");
        assertEquals("vol-1", connected.getVolumeID());
        assertEquals("v", connected.getName());

        VolumeAndToken info = api.getInfo("vol-1");
        assertEquals("vol-1", info.getVolumeID());
        assertEquals("", info.getToken());

        List<VolumeInfo> volumes = api.list();
        assertEquals(2, volumes.size());
        assertEquals("b", volumes.get(1).getVolumeID());
        assertEquals("y", volumes.get(1).getName());
        assertNotNull(requests[2]);

        assertTrue(api.destroy("vol-1"));
        assertNotNull(requests[3]);
    }

    @Test
    public void testVolumeIDEscapedInPath() throws Exception {
        handler = recording(Reply.json(200, "{\"volumeID\":\"a/b c\",\"name\":\"n\"}"));
        Volume volume = new VolumeApi(config(5000)).connect("a/b c");
        assertEquals("a/b c", volume.getVolumeID());
        assertEquals("/volumes/a%2Fb%20c", LAST[0].path);
    }

    @Test
    public void testStringsTheResponseLeavesOutAreEmptyNotNull() throws Exception {
        // The Agents server omits domain and token. The Go client decodes them
        // into empty strings; the Java one yields the same, never null.
        VolumeApi api = new VolumeApi(config(5000));
        String omitted = "{\"volumeID\":\"vol-1\",\"name\":\"v\"}";
        handler = recording(Reply.json(201, omitted));
        Volume created = api.create("v");
        assertEquals("", created.getDomain());
        assertEquals("", created.getToken());
        handler = recording(Reply.json(200, omitted));
        assertEquals("", api.connect("vol-1").getDomain());
        handler = recording(Reply.json(200, omitted));
        VolumeAndToken info = api.getInfo("vol-1");
        assertEquals("", info.getDomain());
        assertEquals("", info.getToken());
        // An explicit null and a field left out decode the same way.
        handler = recording(Reply.json(200, "{\"volumeID\":\"vol-1\",\"domain\":null,\"token\":null}"));
        info = api.getInfo("vol-1");
        assertEquals("", info.getDomain());
        assertEquals("", info.getToken());
        assertEquals("", info.getName());
        handler = recording(Reply.json(200, "[{\"volumeID\":\"a\"}]"));
        assertEquals("", api.list().get(0).getName());
    }

    @Test
    public void testNullConfigRejected() {
        try {
            new VolumeApi(null);
            fail("expected IllegalArgumentException");
        } catch (IllegalArgumentException expected) {
            // the configuration is required
        }
    }

    // ------------------------------------------------------------------
    // Headers
    // ------------------------------------------------------------------

    @Test
    public void testPerCallHeadersReplaceConfiguredOnesWhateverTheCase() throws Exception {
        ConnectionConfig config = new ConnectionConfig.Builder()
            .apiKey("key")
            .apiURL(baseURL())
            .addHeader("X-E2b-Kruise-Volume-Size", "10Gi")
            .addHeader("x-configured", "kept")
            .build();
        handler = recording(Reply.json(201, "{\"volumeID\":\"vol-1\",\"name\":\"v\"}"));

        new VolumeApi(config).create("v", headers(
            "x-e2b-kruise-volume-size", "1Gi",
            "X-E2b-Kruise-Volume-Storage-Class", "nas",
            "X-Api-Key", "evil"));

        assertEquals("1Gi", LAST[0].headers.get("x-e2b-kruise-volume-size"));
        assertEquals(Integer.valueOf(1), LAST[0].counts.get("x-e2b-kruise-volume-size"));
        assertEquals("nas", LAST[0].headers.get("x-e2b-kruise-volume-storage-class"));
        assertEquals("kept", LAST[0].headers.get("x-configured"));
        // The authentication header is set last: a caller cannot override it.
        assertEquals("key", LAST[0].headers.get("x-api-key"));
    }

    @Test
    public void testConfiguredHeadersSentWithoutPerCallOnes() throws Exception {
        ConnectionConfig config = new ConnectionConfig.Builder()
            .apiKey("key")
            .apiURL(baseURL())
            .addHeader("x-e2b-kruise-volume-size", "10Gi")
            .build();
        handler = recording(Reply.json(201, "{\"volumeID\":\"vol-1\",\"name\":\"v\"}"));

        new VolumeApi(config).create("v");

        assertEquals("10Gi", LAST[0].headers.get("x-e2b-kruise-volume-size"));
    }

    @Test
    public void testOneNameInTwoSpellingsResolvesTheSameWayOnEveryCall() throws Exception {
        handler = recording(Reply.json(201, "{\"volumeID\":\"vol-1\",\"name\":\"v\"}"));
        VolumeApi api = new VolumeApi(config(5000));
        for (int i = 0; i < 20; i++) {
            api.create("v", headers("X-Custom", "upper", "x-custom", "lower"));
            // The spelling that sorts last wins, as on the Go client.
            assertEquals("lower", LAST[0].headers.get("x-custom"));
            assertEquals(Integer.valueOf(1), LAST[0].counts.get("x-custom"));
        }
    }

    @Test
    public void testPerCallHeadersAreNotSentByLaterCalls() throws Exception {
        // The GET /volumes of this test is captured here: a request left behind
        // by another test would not show what this call sent.
        final Recorded[] listed = new Recorded[1];
        handler = request -> {
            if ("GET /volumes".equals(request.method + " " + request.path)) {
                listed[0] = request;
                return Reply.json(200, "[]");
            }
            return Reply.json(201, "{\"volumeID\":\"vol-1\",\"name\":\"v\"}");
        };
        VolumeApi api = new VolumeApi(config(5000));
        api.create("v", headers("x-per-call", "once"));
        api.list();
        assertNotNull(listed[0]);
        assertEquals(null, listed[0].headers.get("x-per-call"));
    }

    @Test
    public void testRedirectsAreNotFollowed() throws Exception {
        // OkHttp would carry X-API-Key along to the Location's origin. The
        // redirect is not followed: its status is the error, one request only.
        final int[] calls = {0};
        handler = request -> {
            calls[0]++;
            Reply reply = Reply.json(302, "");
            reply.location = baseURL() + "/elsewhere";
            return reply;
        };
        try {
            new VolumeApi(config(5000)).list();
            fail("expected VolumeException");
        } catch (VolumeException e) {
            assertEquals(302, e.getStatusCode());
        }
        assertEquals(1, calls[0]);
    }

    // ------------------------------------------------------------------
    // Decoding
    // ------------------------------------------------------------------

    @Test
    public void testListEmptyBodiesYieldEmptyList() throws Exception {
        VolumeApi api = new VolumeApi(config(5000));
        for (Reply reply : new Reply[] {Reply.json(200, ""), Reply.json(202, ""), Reply.json(200, "   "),
            Reply.json(200, "null"), Reply.json(200, "[]")}) {
            handler = recording(reply);
            assertEquals(Collections.emptyList(), api.list());
        }
    }

    @Test
    public void testMissingOrUndecodableDataIsAnError() throws Exception {
        VolumeApi api = new VolumeApi(config(5000));
        handler = recording(Reply.json(200, ""));
        try {
            api.getInfo("vol-1");
            fail("expected ApiException");
        } catch (ApiException e) {
            assertEquals("response data is missing", plainMessage(e));
        }
        // create needs the data as well: an empty or null 2xx body is an
        // error, not a null pointer.
        for (Reply reply : new Reply[] {Reply.json(201, ""), Reply.json(201, "null"), Reply.json(200, "   ")}) {
            handler = recording(reply);
            try {
                api.create("v");
                fail("expected ApiException");
            } catch (ApiException e) {
                assertEquals("response data is missing", plainMessage(e));
            }
        }
        handler = recording(Reply.json(200, "null"));
        try {
            api.getInfo("vol-1");
            fail("expected ApiException");
        } catch (ApiException e) {
            assertEquals("response data is missing", plainMessage(e));
        }
        handler = recording(Reply.json(200, "{\"volumeID\":"));
        try {
            api.create("v");
            fail("expected ApiException");
        } catch (ApiException e) {
            assertTrue(plainMessage(e).startsWith("failed to decode volume response"));
            assertEquals(200, e.getCode());
        }
    }

    @Test
    public void testUnreadableErrorBodyKeepsStatusAndHeaders() throws Exception {
        VolumeApi api = new VolumeApi(config(5000));
        // The status line and the headers arrive, the body is cut short: the
        // mapping still follows the status and keeps the headers (Retry-After).
        Reply limited = Reply.truncated(429, "{\"message\":\"slow down\"}");
        limited.retryAfter = "1";
        handler = recording(limited);
        try {
            api.list();
            fail("expected VolumeRateLimitException");
        } catch (VolumeRateLimitException e) {
            assertEquals(429, e.getStatusCode());
            assertNotNull(e.getResponseHeaders().get("retry-after"));
        }
        handler = recording(Reply.truncated(503, "{\"message\":\"busy\"}"));
        try {
            api.list();
            fail("expected VolumeServiceBusyException");
        } catch (VolumeServiceBusyException e) {
            assertEquals(503, e.getStatusCode());
        }
        handler = recording(Reply.truncated(404, "{\"message\":\"gone\"}"));
        try {
            api.getInfo("vol-1");
            fail("expected VolumeNotFoundException");
        } catch (VolumeNotFoundException e) {
            assertEquals("vol-1", e.getVolumeID());
        }
        assertFalse(api.destroy("vol-1"));
    }

    // ------------------------------------------------------------------
    // Errors
    // ------------------------------------------------------------------

    /** The mapping of the official Python SDK (handle_api_exception, e2b 2.68.0). */
    @Test
    public void testErrorMapping() throws Exception {
        VolumeApi api = new VolumeApi(config(5000));
        handler = recording(Reply.json(401, "{\"message\":\"bad key\"}"));
        try {
            api.list();
            fail("expected VolumeAuthenticationException");
        } catch (VolumeAuthenticationException e) {
            assertEquals("401: Unauthorized, please check your credentials. - bad key", plainMessage(e));
            assertEquals(401, e.getStatusCode());
        }
        // An absent, null or falsy message leaves the fixed text alone.
        for (String body : new String[] {"", "{\"message\":null}", "{\"message\":\"\"}"}) {
            handler = recording(Reply.json(401, body));
            try {
                api.list();
                fail("expected VolumeAuthenticationException");
            } catch (VolumeAuthenticationException e) {
                assertEquals("401: Unauthorized, please check your credentials.", plainMessage(e));
            }
        }
        handler = recording(Reply.json(429, "{\"message\":\"slow down\"}"));
        try {
            api.list();
            fail("expected VolumeRateLimitException");
        } catch (VolumeRateLimitException e) {
            assertEquals("429: Rate limit exceeded, please try again later. - slow down", plainMessage(e));
        }
        handler = recording(Reply.json(429, ""));
        try {
            api.list();
            fail("expected VolumeRateLimitException");
        } catch (VolumeRateLimitException e) {
            assertEquals("429: Rate limit exceeded, please try again later.", plainMessage(e));
        }
        // Without a message the raw body is used, with no status text fallback.
        Map<String, String> plain = new LinkedHashMap<>();
        plain.put("{\"message\":\"boom\"}", "400: boom");
        plain.put("", "400: ");
        plain.put("{\"message\":null}", "400: {\"message\":null}");
        plain.put("plain text", "400: plain text");
        // A present message is rendered whatever its value.
        plain.put("{\"message\":\"\"}", "400: ");
        plain.put("{\"message\":42}", "400: 42");
        plain.put("{\"message\":true}", "400: True");
        plain.put("{\"message\":{\"a\":1}}", "400: {\"a\":1}");
        // Unlike the Go client, Gson keeps the key order.
        plain.put("{\"message\":{\"b\":\"<\",\"a\":1}}", "400: {\"b\":\"<\",\"a\":1}");
        plain.put("{\"message\":[1,2]}", "400: [1,2]");
        for (Map.Entry<String, String> entry : plain.entrySet()) {
            handler = recording(Reply.json(400, entry.getKey()));
            try {
                api.list();
                fail("expected VolumeException for " + entry.getKey());
            } catch (VolumeException e) {
                assertEquals(entry.getKey(), entry.getValue(), plainMessage(e));
                assertEquals(400, e.getStatusCode());
                assertEquals(entry.getKey(), e.getResponseBody());
            }
        }
        // 503 maps to a dedicated type, with a fixed text like 401 and 429.
        handler = recording(Reply.json(503, "{\"message\":\"busy\"}"));
        try {
            api.list();
            fail("expected VolumeServiceBusyException");
        } catch (VolumeServiceBusyException e) {
            assertEquals("503: Service temporarily unavailable, please retry. - busy", plainMessage(e));
            assertEquals(503, e.getStatusCode());
        }
        handler = recording(Reply.json(503, ""));
        try {
            api.list();
            fail("expected VolumeServiceBusyException");
        } catch (VolumeServiceBusyException e) {
            assertEquals("503: Service temporarily unavailable, please retry.", plainMessage(e));
        }
        handler = recording(Reply.json(503, "{\"message\":null}"));
        try {
            api.list();
            fail("expected VolumeServiceBusyException");
        } catch (VolumeServiceBusyException e) {
            assertEquals("503: Service temporarily unavailable, please retry.", plainMessage(e));
        }
    }

    @Test
    public void testNotFound() throws Exception {
        VolumeApi api = new VolumeApi(config(5000));
        handler = recording(Reply.json(404, "{\"message\":\"no such volume\"}"));
        try {
            api.getInfo("vol-1");
            fail("expected VolumeNotFoundException");
        } catch (VolumeNotFoundException e) {
            assertEquals("Volume vol-1 not found", plainMessage(e));
            assertEquals("vol-1", e.getVolumeID());
            assertEquals(404, e.getStatusCode());
        }
        try {
            api.connect("vol-1");
            fail("expected VolumeNotFoundException");
        } catch (VolumeNotFoundException e) {
            assertEquals("vol-1", e.getVolumeID());
        }
        // Official: destroy resolves to false for a missing volume.
        assertFalse(api.destroy("vol-1"));
        // Only the routes addressed by a volume ID report a 404 as not found.
        try {
            api.create("v");
            fail("expected VolumeException");
        } catch (VolumeException e) {
            assertFalse("create must not report a 404 as not found",
                e instanceof VolumeNotFoundException);
            assertEquals(404, e.getStatusCode());
            assertEquals("404: no such volume", plainMessage(e));
        }
        try {
            api.list();
            fail("expected VolumeException");
        } catch (VolumeException e) {
            assertFalse("list must not report a 404 as not found",
                e instanceof VolumeNotFoundException);
            assertEquals(404, e.getStatusCode());
            assertEquals("404: no such volume", plainMessage(e));
        }
    }

    @Test
    public void testTransportFailureIsAnApiException() throws Exception {
        VolumeApi api = new VolumeApi(config(1000));
        server.stop(0);
        try {
            api.list();
            fail("expected ApiException");
        } catch (ApiException e) {
            assertNotNull(e.getCause());
        }
    }

    // ------------------------------------------------------------------
    // Timeouts
    // ------------------------------------------------------------------

    @Test
    public void testCreateTimeoutCoversWait() throws Exception {
        // The server answers after 300ms, longer than the request timeout of
        // 100ms, like a PVC wait would.
        handler = request -> Reply.delayed(300, "{\"volumeID\":\"vol-1\",\"name\":\"v\"}");
        VolumeApi api = new VolumeApi(config(100));

        // Omitted, empty or not positive: the server waits its default 60s, so
        // the client does not give up.
        assertNotNull(api.create("v").getVolumeID());
        for (String value : new String[] {"", " ", "\t", "0", "-5"}) {
            assertNotNull(api.create("v", headers("x-e2b-kruise-volume-wait-success-seconds", value)).getVolumeID());
        }
        // A positive value, with or without the spaces trimmed on the wire.
        for (String value : new String[] {"1", " 1 "}) {
            assertNotNull(api.create("v", headers("x-e2b-kruise-volume-wait-success-seconds", value)).getVolumeID());
        }
        // A value the server rejects with 400 is not waited for.
        try {
            api.create("v", headers("x-e2b-kruise-volume-wait-success-seconds", "soon"));
            fail("expected ApiException");
        } catch (ApiException e) {
            assertNotNull(e.getCause());
        }
    }

    @Test
    public void testOtherRequestsKeepTheRequestTimeout() throws Exception {
        handler = request -> Reply.delayed(300, "[]");
        try {
            new VolumeApi(config(100)).list();
            fail("expected ApiException");
        } catch (ApiException e) {
            assertNotNull(e.getCause());
        }
    }

    @Test
    public void testCreateTimeoutBudget() {
        Map<String, String> none = Collections.emptyMap();
        String header = VolumeApi.WAIT_SUCCESS_SECONDS_HEADER;
        // A positive request timeout is extended by the wait the server applies.
        VolumeApi api = new VolumeApi(config(5000));
        assertEquals(65_000L, api.createTimeoutMs(none));
        assertEquals(65_000L, api.createTimeoutMs(headers(header, "")));
        assertEquals(65_000L, api.createTimeoutMs(headers(header, "0")));
        assertEquals(65_000L, api.createTimeoutMs(headers(header, "-5")));
        assertEquals(35_000L, api.createTimeoutMs(headers(header, "30")));
        assertEquals(35_000L, api.createTimeoutMs(headers(header, " 30 ")));
        assertEquals(5_000L, api.createTimeoutMs(headers(header, "soon")));
        // The wait is derived the server's way: a 64-bit integer of seconds
        // times a second, which wraps beyond the int64 range of nanoseconds.
        // 2147483648 is beyond int and still waited for: the budget exceeds
        // what OkHttp accepts and is capped, not dropped.
        assertEquals(VolumeApi.MAX_CALL_TIMEOUT_MS, api.createTimeoutMs(headers(header, "2147483648")));
        // -2147483649 is not positive: the server default applies.
        assertEquals(65_000L, api.createTimeoutMs(headers(header, "-2147483649")));
        // 9223372037 seconds wrap to a negative duration on the server as well.
        assertEquals(65_000L, api.createTimeoutMs(headers(header, "9223372037")));
        assertEquals(TimeUnit.SECONDS.toNanos(2147483648L), VolumeApi.waitNanos(headers(header, "2147483648")));
        assertEquals(TimeUnit.SECONDS.toNanos(60), VolumeApi.waitNanos(headers(header, "9223372037")));
        // Beyond the 64-bit integer range the server answers 400: no wait.
        assertEquals(0L, VolumeApi.waitNanos(headers(header, "99999999999999999999")));
        // 0 keeps the client without a timeout instead of gaining the server default.
        assertEquals(0L, new VolumeApi(config(0)).createTimeoutMs(none));
        assertEquals(0L, new VolumeApi(config(0)).createTimeoutMs(headers(header, "30")));
        assertEquals(0L, new VolumeApi(config(-1000)).createTimeoutMs(none));
        // A budget beyond what OkHttp accepts is capped, not dropped: a
        // positive budget stays finite, as on the Go client.
        long max = VolumeApi.MAX_CALL_TIMEOUT_MS;
        assertEquals(max, new VolumeApi(config(max - 60_000)).createTimeoutMs(none));
        assertEquals(max, new VolumeApi(config(max)).createTimeoutMs(none));
        assertEquals(max, new VolumeApi(config(Long.MAX_VALUE)).createTimeoutMs(none));
    }

    @Test
    public void testRequestTimeoutBeyondOkHttpLimitStaysFinite() throws Exception {
        // A request timeout OkHttp would reject is capped on every timeout it
        // is applied to, so the request is sent with a finite budget.
        VolumeApi api = new VolumeApi(config(VolumeApi.MAX_CALL_TIMEOUT_MS + 1));
        long max = VolumeApi.MAX_CALL_TIMEOUT_MS;
        OkHttpClient client = api.clientFor(api.createTimeoutMs(Collections.emptyMap()));
        assertEquals(max, client.callTimeoutMillis());
        assertEquals(max, client.connectTimeoutMillis());
        assertEquals(max, client.writeTimeoutMillis());
        assertEquals(max, api.clientFor(Long.MAX_VALUE).callTimeoutMillis());
        handler = recording(Reply.json(200, "[]"));
        assertEquals(Collections.emptyList(), api.list());
    }

    @Test
    public void testClientTimeouts() {
        // A positive request timeout: the call budget (the create one covers
        // the PVC wait on top), and the connect and write timeouts following
        // the request timeout; reads are not limited on their own.
        VolumeApi api = new VolumeApi(config(5000));
        assertEquals(65_000, api.clientFor(api.createTimeoutMs(Collections.emptyMap())).callTimeoutMillis());
        assertEquals(5000, api.clientFor(api.requestTimeoutMs()).callTimeoutMillis());
        assertEquals(5000, api.clientFor(5000).connectTimeoutMillis());
        assertEquals(5000, api.clientFor(5000).writeTimeoutMillis());
        assertEquals(0, api.clientFor(5000).readTimeoutMillis());
        // Redirects are not followed: the API key stays with the configured origin.
        assertFalse(api.clientFor(5000).followRedirects());
        // 0 leaves every timeout unset, the default write timeout included.
        VolumeApi unlimited = new VolumeApi(config(0));
        assertEquals(0, unlimited.clientFor(0).callTimeoutMillis());
        assertEquals(0, unlimited.clientFor(0).connectTimeoutMillis());
        assertEquals(0, unlimited.clientFor(0).writeTimeoutMillis());
        assertEquals(0, unlimited.clientFor(0).readTimeoutMillis());
        // A custom client is used as it is.
        OkHttpClient custom = new OkHttpClient();
        VolumeApi withCustom = new VolumeApi(new ConnectionConfig.Builder().apiURL(baseURL()).httpClient(custom).build());
        assertTrue(custom == withCustom.clientFor(60_000));
        assertEquals(10_000, withCustom.clientFor(60_000).writeTimeoutMillis());
        // The redirect policy of a custom client is left to the caller as well.
        assertTrue(withCustom.clientFor(60_000).followRedirects());
    }
}
