package io.openkruise.agents.client.e2b;

import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/**
 * In-process stand-in for the management API: it records every request and
 * answers it with what the test's script decides.
 */
final class ManagementMockServer implements AutoCloseable {

    /** One request as the mock server received it. */
    static final class RecordedRequest {
        final String method;
        /** The path as it was sent, still percent-encoded. */
        final String rawPath;
        final String query;
        final Map<String, List<String>> headers;
        final String body;

        RecordedRequest(String method, String rawPath, String query, Map<String, List<String>> headers,
                        String body) {
            this.method = method;
            this.rawPath = rawPath;
            this.query = query;
            this.headers = headers;
            this.body = body;
        }

        /** Returns the last value of the header, or null when it was not sent. */
        String header(String name) {
            List<String> values = headers.get(name);
            return values == null || values.isEmpty() ? null : values.get(values.size() - 1);
        }
    }

    /** One canned response. */
    static final class Reply {
        final int status;
        final String body;
        final Map<String, String> headers = new HashMap<String, String>();

        private Reply(int status, String body) {
            this.status = status;
            this.body = body;
        }

        /** Answers with a JSON document. */
        static Reply json(int status, String body) {
            return new Reply(status, body);
        }

        /** Answers with the status only. */
        static Reply empty(int status) {
            return new Reply(status, "");
        }

        /** Answers with a body that is not JSON. */
        static Reply text(int status, String body) {
            Reply reply = new Reply(status, body);
            reply.headers.put("Content-Type", "text/plain");
            return reply;
        }

        Reply header(String name, String value) {
            headers.put(name, value);
            return this;
        }
    }

    /** Decides the response to a request. */
    interface Script {
        Reply handle(RecordedRequest request);
    }

    private final HttpServer server;
    private final List<RecordedRequest> requests = Collections.synchronizedList(
        new ArrayList<RecordedRequest>());

    private ManagementMockServer(Script script) throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", exchange -> {
            RecordedRequest request = new RecordedRequest(exchange.getRequestMethod(),
                exchange.getRequestURI().getRawPath(), exchange.getRequestURI().getRawQuery(),
                exchange.getRequestHeaders(), readAll(exchange.getRequestBody()));
            requests.add(request);
            respond(exchange, script.handle(request));
        });
        server.start();
    }

    static ManagementMockServer start(Script script) throws IOException {
        return new ManagementMockServer(script);
    }

    private static String readAll(InputStream in) throws IOException {
        ByteArrayOutputStream bytes = new ByteArrayOutputStream();
        byte[] buffer = new byte[8192];
        int read;
        while ((read = in.read(buffer)) != -1) {
            bytes.write(buffer, 0, read);
        }
        return new String(bytes.toByteArray(), StandardCharsets.UTF_8);
    }

    private static void respond(HttpExchange exchange, Reply reply) throws IOException {
        byte[] body = reply.body.getBytes(StandardCharsets.UTF_8);
        for (Map.Entry<String, String> header : reply.headers.entrySet()) {
            exchange.getResponseHeaders().set(header.getKey(), header.getValue());
        }
        if (body.length > 0 && !exchange.getResponseHeaders().containsKey("Content-Type")) {
            exchange.getResponseHeaders().set("Content-Type", "application/json");
        }
        // A negative length means there is no response body.
        exchange.sendResponseHeaders(reply.status, body.length == 0 ? -1 : body.length);
        if (body.length > 0) {
            OutputStream out = exchange.getResponseBody();
            out.write(body);
            out.close();
        }
        exchange.close();
    }

    /** The URL of the management API, to pass as the connection's apiURL. */
    String baseUrl() {
        return "http://127.0.0.1:" + server.getAddress().getPort();
    }

    /** The most recently recorded request. */
    RecordedRequest last() {
        synchronized (requests) {
            return requests.get(requests.size() - 1);
        }
    }

    /** All recorded requests, in the order they arrived. */
    List<RecordedRequest> requests() {
        synchronized (requests) {
            return Collections.unmodifiableList(new ArrayList<RecordedRequest>(requests));
        }
    }

    /** How many requests were recorded. */
    int requestCount() {
        synchronized (requests) {
            return requests.size();
        }
    }

    @Override
    public void close() {
        server.stop(0);
    }
}
