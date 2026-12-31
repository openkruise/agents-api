package io.openkruise.agents.client.runtime.filesystem;

import com.google.protobuf.Message;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import io.openkruise.agents.client.runtime.RuntimeConfig;
import io.openkruise.agents.client.runtime.envd.filesystem.EventType;
import io.openkruise.agents.client.runtime.envd.filesystem.FilesystemEvent;
import io.openkruise.agents.client.runtime.envd.filesystem.WatchDirResponse;
import io.openkruise.agents.client.runtime.exceptions.SandboxException;
import io.openkruise.agents.client.runtime.utils.MessageStream;
import org.junit.Test;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNotNull;
import static org.junit.Assert.assertNull;
import static org.junit.Assert.assertTrue;
import static org.junit.Assert.fail;

/**
 * Behavior tests for the filesystem paths whose contract follows the official
 * E2B SDK, using a local in-process HTTP server that speaks the same wire
 * format as envd (JSON unary responses, envelope-framed server-streaming
 * watch responses — a mirror of runtime/watch_test.go on the Go side):
 * <ul>
 *   <li>rename and getInfo answer an empty EntryInfo when the runtime
 *       returned no entry information, as the official E2B Python SDK 2.68.0
 *       does</li>
 *   <li>move stays as an alias of rename</li>
 *   <li>watchDir returns once the watch started, dispatches the events from
 *       a background thread, and reports how it ended to onExit exactly
 *       once</li>
 *   <li>the watch's time limit and the wait for it to start are two
 *       different limits, each named in its own failure</li>
 * </ul>
 */
public class FilesystemTest {

    // ------------------------------------------------------------------
    // Wire-format helpers (same framing as CommandsTest).
    // ------------------------------------------------------------------

    private static byte[] envelopeFrame(int flags, byte[] payload) {
        byte[] out = new byte[5 + payload.length];
        out[0] = (byte) flags;
        out[1] = (byte) ((payload.length >> 24) & 0xFF);
        out[2] = (byte) ((payload.length >> 16) & 0xFF);
        out[3] = (byte) ((payload.length >> 8) & 0xFF);
        out[4] = (byte) (payload.length & 0xFF);
        System.arraycopy(payload, 0, out, 5, payload.length);
        return out;
    }

    private static byte[] dataFrame(Message message) {
        return envelopeFrame(0x00, message.toByteArray());
    }

    private static byte[] endOfStreamFrame() {
        return envelopeFrame(0x02, "{}".getBytes(StandardCharsets.UTF_8));
    }

    private static byte[] errorTrailerFrame(String json) {
        return envelopeFrame(0x02, json.getBytes(StandardCharsets.UTF_8));
    }

    private static WatchDirResponse watchStart() {
        return WatchDirResponse.newBuilder()
            .setStart(WatchDirResponse.StartEvent.newBuilder())
            .build();
    }

    private static WatchDirResponse watchEvent(String name, EventType type) {
        return WatchDirResponse.newBuilder()
            .setFilesystem(FilesystemEvent.newBuilder().setName(name).setType(type))
            .build();
    }

    private static WatchDirResponse watchKeepalive() {
        return WatchDirResponse.newBuilder()
            .setKeepalive(WatchDirResponse.KeepAlive.newBuilder())
            .build();
    }

    private static final String ENTRY_JSON =
        "{\"entry\":{\"name\":\"notes.txt\",\"type\":\"FILE_TYPE_FILE\","
            + "\"path\":\"/home/user/notes.txt\",\"size\":12}}";

    // ------------------------------------------------------------------
    // In-process mock envd (same lessons as CommandsTest's MockEnvd:
    // blocked handlers are released by close() before server.stop()).
    // ------------------------------------------------------------------

    private interface Script {
        void handle(MockEnvd envd, HttpExchange exchange, String path) throws Exception;
    }

    private static final class MockEnvd implements AutoCloseable {
        final HttpServer server;
        final List<String> requestPaths = Collections.synchronizedList(new ArrayList<String>());
        final List<String> requestBodies = Collections.synchronizedList(new ArrayList<String>());
        private final CountDownLatch releaseBlockedHandlers = new CountDownLatch(1);

        private MockEnvd(Script script) throws IOException {
            server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
            server.createContext("/", exchange -> {
                String path = exchange.getRequestURI().getPath();
                requestPaths.add(path);
                requestBodies.add(readAll(exchange.getRequestBody()));
                try {
                    script.handle(this, exchange, path);
                } catch (Exception e) {
                    throw new IOException("The mock envd script failed", e);
                }
            });
            server.setExecutor(Executors.newCachedThreadPool());
            server.start();
        }

        static MockEnvd start(Script script) throws IOException {
            return new MockEnvd(script);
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

        String baseUrl() {
            return "http://127.0.0.1:" + server.getAddress().getPort();
        }

        String lastPath() {
            synchronized (requestPaths) {
                return requestPaths.get(requestPaths.size() - 1);
            }
        }

        String lastBody() {
            synchronized (requestBodies) {
                return requestBodies.get(requestBodies.size() - 1);
            }
        }

        /** Answers a unary (HTTP/JSON) call with the given JSON document. */
        void respondJson(HttpExchange exchange, String json) throws IOException {
            byte[] body = json.getBytes(StandardCharsets.UTF_8);
            exchange.getResponseHeaders().set("Content-Type", "application/json");
            exchange.sendResponseHeaders(200, body.length);
            OutputStream out = exchange.getResponseBody();
            out.write(body);
            out.close();
        }

        /** Answers the streaming call with the given frames and finishes. */
        void respond(HttpExchange exchange, byte[]... frames) throws IOException {
            startStreaming(exchange, frames);
            exchange.getResponseBody().close();
        }

        /** Sends the response headers and the frames, flushed to the
         * client, and leaves the stream open. */
        void startStreaming(HttpExchange exchange, byte[]... frames) throws IOException {
            exchange.getResponseHeaders().set("Content-Type", "application/connect+proto");
            exchange.sendResponseHeaders(200, 0);
            writeFrames(exchange, frames);
        }

        /** Writes frames to an already started streaming response and
         * flushes them, so the client receives them right away. */
        void writeFrames(HttpExchange exchange, byte[]... frames) throws IOException {
            OutputStream out = exchange.getResponseBody();
            for (byte[] frame : frames) {
                out.write(frame);
            }
            out.flush();
        }

        /** Sends the frames, then blocks until close() releases this handler
         * (a watch that stays open). */
        void respondThenBlock(HttpExchange exchange, byte[]... frames) throws IOException {
            startStreaming(exchange, frames);
            hold(exchange);
        }

        /** Blocks until close() releases this handler, then closes the
         * response body. */
        void hold(HttpExchange exchange) throws IOException {
            try {
                releaseBlockedHandlers.await();
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            }
            try {
                exchange.getResponseBody().close();
            } catch (IOException ignored) {
                // The client canceled the call already; nothing to close.
            }
        }

        /** Never answers the request (a server that accepts the connection
         * but never responds) — released by close(). */
        void blockWithoutResponse(HttpExchange exchange) {
            try {
                releaseBlockedHandlers.await();
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            }
            try {
                exchange.sendResponseHeaders(500, -1);
            } catch (IOException ignored) {
                // The client likely canceled the call already; nothing to answer.
            }
            exchange.close();
        }

        @Override
        public void close() {
            // Release blocked handlers first: server.stop() waits for them.
            releaseBlockedHandlers.countDown();
            server.stop(0);
        }
    }

    private static Filesystem filesystemFor(MockEnvd envd) {
        RuntimeConfig config = new RuntimeConfig.Builder()
            .runtimeUrl(envd.baseUrl())
            .requestTimeoutMs(60_000L)
            .build();
        return new Filesystem("sbx-test", config,
            config.getOrCreateHttpClient(), config.getOrCreateStreamingHttpClient());
    }

    // ------------------------------------------------------------------
    // rename / move / getInfo
    // ------------------------------------------------------------------

    @Test(timeout = 15000)
    public void renameReturnsTheEntryInfo() throws Exception {
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> server.respondJson(exchange, ENTRY_JSON))) {
            Filesystem fs = filesystemFor(envd);
            Filesystem.EntryInfo info = fs.rename("/home/user/todo.txt", "/home/user/notes.txt");
            assertEquals("notes.txt", info.getName());
            assertEquals("/home/user/notes.txt", info.getPath());
            assertEquals(Filesystem.FileType.FILE, info.getType());
            assertEquals(12, info.getSize());
            assertEquals("/filesystem.Filesystem/Move", envd.lastPath());
            assertTrue("the request must name both paths, got: " + envd.lastBody(),
                envd.lastBody().contains("/home/user/todo.txt") && envd.lastBody().contains("/home/user/notes.txt"));
        }
    }

    @Test(timeout = 15000)
    public void renameWithoutEntryInfoReturnsAnEmptyEntry() throws Exception {
        // As in the official E2B Python SDK 2.68.0: a response without
        // information about the renamed entry yields an empty EntryInfo
        // rather than an error.
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> server.respondJson(exchange, "{}"))) {
            Filesystem fs = filesystemFor(envd);
            Filesystem.EntryInfo info = fs.rename("/home/user/todo.txt", "/home/user/notes.txt");
            assertEquals("", info.getName());
            assertEquals("", info.getPath());
            assertNull("an entry without a type has a null type", info.getType());
            assertTrue("move() must still report success", fs.move("/home/user/todo.txt", "/home/user/notes.txt"));
        }
    }

    @Test(timeout = 15000)
    public void moveAliasStillReportsSuccess() throws Exception {
        // move() is the deprecated alias of rename(): it only reports
        // whether the request succeeded.
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> server.respondJson(exchange, ENTRY_JSON))) {
            Filesystem fs = filesystemFor(envd);
            assertTrue(fs.move("/home/user/todo.txt", "/home/user/notes.txt"));
            assertEquals("/filesystem.Filesystem/Move", envd.lastPath());
        }
    }

    @Test(timeout = 15000)
    public void getInfoWithoutEntryInfoReturnsAnEmptyEntry() throws Exception {
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> server.respondJson(exchange, ENTRY_JSON))) {
            Filesystem fs = filesystemFor(envd);
            Filesystem.EntryInfo info = fs.getInfo("/home/user/notes.txt");
            assertEquals("notes.txt", info.getName());
            assertEquals("/filesystem.Filesystem/Stat", envd.lastPath());
        }
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> server.respondJson(exchange, "{}"))) {
            Filesystem fs = filesystemFor(envd);
            // As in the official E2B Python SDK 2.68.0: a response without file
            // information yields an empty EntryInfo rather than an error.
            Filesystem.EntryInfo info = fs.getInfo("/home/user/missing.txt");
            assertEquals("", info.getName());
            assertEquals("", info.getPath());
            assertNull("an entry without a type has a null type", info.getType());
        }
    }

    @Test(timeout = 15000)
    public void existsStillAnswersFalseOnNotFound() throws Exception {
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> {
            exchange.sendResponseHeaders(404, -1);
            exchange.close();
        })) {
            assertFalse(filesystemFor(envd).exists("/home/user/missing.txt"));
        }
    }

    // ------------------------------------------------------------------
    // watchDir
    // ------------------------------------------------------------------

    @Test(timeout = 15000)
    public void watchDirDispatchesEventsAndEndsCleanlyOnStop() throws Exception {
        // Events reach onEvent from the watch's own thread while watchDir
        // already returned; start and keepalive frames are not events. stop()
        // ends the watch and onExit reports a clean end (null).
        final CountDownLatch twoEvents = new CountDownLatch(2);
        final List<String> names = Collections.synchronizedList(new ArrayList<String>());
        final List<WatchHandle.FilesystemEventType> types =
            Collections.synchronizedList(new ArrayList<WatchHandle.FilesystemEventType>());
        final CountDownLatch exited = new CountDownLatch(1);
        final AtomicReference<SandboxException> exit = new AtomicReference<>();
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> server.respondThenBlock(exchange,
            dataFrame(watchStart()),
            dataFrame(watchKeepalive()),
            dataFrame(watchEvent("a.txt", EventType.EVENT_TYPE_CREATE)),
            dataFrame(watchEvent("b.txt", EventType.EVENT_TYPE_WRITE))))) {
            Filesystem fs = filesystemFor(envd);
            WatchHandle handle = fs.watchDir("/home/user", new Filesystem.WatchOptions()
                .onEvent(e -> { names.add(e.getName()); types.add(e.getType()); twoEvents.countDown(); })
                .onExit(e -> { exit.set(e); exited.countDown(); }));
            assertTrue("events must arrive without any polling call", twoEvents.await(5, TimeUnit.SECONDS));
            assertEquals(Arrays.asList("a.txt", "b.txt"), names);
            assertEquals(Arrays.asList(WatchHandle.FilesystemEventType.CREATE, WatchHandle.FilesystemEventType.WRITE),
                types);
            assertFalse("a watch that is still open has not exited", handle.isStopped());
            assertEquals("onExit must wait for the end of the watch", 1L, exited.getCount());

            handle.stop();
            assertTrue("onExit must report the end of the watch", exited.await(5, TimeUnit.SECONDS));
            assertNull("a stopped watch ends cleanly, got: " + exit.get(), exit.get());
            assertTrue(handle.isStopped());
        }
    }

    @Test(timeout = 15000)
    public void watchDirEndsCleanlyWhenTheServerEndsTheStream() throws Exception {
        final CountDownLatch exited = new CountDownLatch(1);
        final AtomicReference<SandboxException> exit = new AtomicReference<>();
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> server.respond(exchange,
            dataFrame(watchStart()),
            dataFrame(watchEvent("a.txt", EventType.EVENT_TYPE_REMOVE)),
            endOfStreamFrame()))) {
            Filesystem fs = filesystemFor(envd);
            fs.watchDir("/home/user", new Filesystem.WatchOptions()
                .onExit(e -> { exit.set(e); exited.countDown(); }));
            assertTrue("onExit must report the end of the stream", exited.await(5, TimeUnit.SECONDS));
            assertNull("a clean end of the stream is a clean end of the watch, got: " + exit.get(), exit.get());
        }
    }

    @Test(timeout = 15000)
    public void watchDirTimeoutIsReportedToOnExit() throws Exception {
        // The watch's time limit (WatchOptions.timeoutMs) ends an open watch
        // and onExit names the option.
        final CountDownLatch exited = new CountDownLatch(1);
        final AtomicReference<SandboxException> exit = new AtomicReference<>();
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> server.respondThenBlock(exchange,
            dataFrame(watchStart())))) {
            Filesystem fs = filesystemFor(envd);
            fs.watchDir("/home/user", new Filesystem.WatchOptions()
                .timeoutMs(200)
                .onExit(e -> { exit.set(e); exited.countDown(); }));
            assertTrue("the time limit must end the watch", exited.await(5, TimeUnit.SECONDS));
            assertNotNull("expected the timeout to be reported, got a clean end", exit.get());
            assertTrue("expected the watch time limit named, got: " + exit.get().getMessage(),
                exit.get().getMessage().contains("WatchOptions.timeoutMs"));
        }
    }

    @Test(timeout = 15000)
    public void watchDirZeroTimeoutMeansNoLimit() throws Exception {
        // Zero disables the time limit: an event that arrives later than
        // any limit a test could arm is still delivered.
        final CountDownLatch oneEvent = new CountDownLatch(1);
        final CountDownLatch exited = new CountDownLatch(1);
        final AtomicReference<SandboxException> exit = new AtomicReference<>();
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> {
            // One-sided timing: the event always arrives after the limit a
            // wrong implementation would have armed (200ms).
            server.startStreaming(exchange, dataFrame(watchStart()));
            Thread.sleep(400);
            server.writeFrames(exchange, dataFrame(watchEvent("late.txt", EventType.EVENT_TYPE_CREATE)));
            server.hold(exchange);
        })) {
            Filesystem fs = filesystemFor(envd);
            WatchHandle handle = fs.watchDir("/home/user", new Filesystem.WatchOptions()
                .timeoutMs(0)
                .onEvent(e -> oneEvent.countDown())
                .onExit(e -> { exit.set(e); exited.countDown(); }));
            assertTrue("the late event must be delivered with no time limit", oneEvent.await(5, TimeUnit.SECONDS));
            handle.stop();
            assertTrue(exited.await(5, TimeUnit.SECONDS));
            assertNull("a stopped watch ends cleanly, got: " + exit.get(), exit.get());
        }
    }

    @Test(timeout = 15000)
    public void stopRacingTheReaderEndsTheWatchCleanly() {
        // stop() while the read thread is outside the stream read (here:
        // dispatching an onEvent callback): the reader then re-enters a
        // closed source and gets okio's "closed" IllegalStateException — not
        // an IOException hasNext() would catch. That is the clean end
        // stop() asks for, so onExit still reports null. Staged with a
        // stream of the test's choosing, since the real reader's closed
        // flags are plain fields and the order is not reproducible over a
        // socket.
        final AtomicBoolean throwOnClosed = new AtomicBoolean();
        MessageStream<WatchDirResponse> stream = new MessageStream<WatchDirResponse>() {
            private final java.util.Iterator<WatchDirResponse> frames =
                java.util.Collections.singletonList(watchEvent("a.txt", EventType.EVENT_TYPE_CREATE)).iterator();

            @Override
            public boolean hasNext() {
                if (throwOnClosed.get()) {
                    throw new IllegalStateException("closed");
                }
                return frames.hasNext();
            }

            @Override
            public WatchDirResponse next() {
                return frames.next();
            }

            @Override
            public void close() {
                throwOnClosed.set(true);
            }
        };
        Filesystem fs = new Filesystem("sbx-test", new RuntimeConfig.Builder().runtimeUrl("http://127.0.0.1:1").build(),
            new okhttp3.OkHttpClient(), new okhttp3.OkHttpClient());
        final WatchHandle handle = new WatchHandle(stream, null);
        final AtomicInteger onExitCalls = new AtomicInteger();
        final AtomicReference<SandboxException> exit = new AtomicReference<>();
        fs.readWatchStream(handle, stream, null, "/home/user", new Filesystem.WatchOptions()
            .onEvent(e -> handle.stop()) // stops while the reader is dispatching
            .onExit(e -> { exit.set(e); onExitCalls.incrementAndGet(); }), 0L);

        assertTrue(handle.isStopped());
        assertNull("a stopped watch ends cleanly whatever the reader hits afterwards, got: " + exit.get(),
            exit.get());
        assertEquals("onExit must have reported exactly once", 1, onExitCalls.get());
    }

    @Test(timeout = 15000)
    public void watchDirRequestTimeoutBoundsTheWaitForTheStart() throws Exception {
        // A server that never confirms the watch: the wait for the start
        // event is bounded by WatchOptions.requestTimeoutMs, which the
        // failure names.
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> server.blockWithoutResponse(exchange))) {
            Filesystem fs = filesystemFor(envd);
            try {
                fs.watchDir("/home/user", new Filesystem.WatchOptions().requestTimeoutMs(150));
                fail("expected a request-timeout SandboxException");
            } catch (SandboxException e) {
                assertTrue("expected the start-wait timeout, got: " + e.getMessage(),
                    e.getMessage().contains("waiting for the watch to start"));
                assertTrue("expected the per-call option named, got: " + e.getMessage(),
                    e.getMessage().contains("WatchOptions.requestTimeoutMs"));
            }
        }
    }

    @Test(timeout = 15000)
    public void watchDirOverallTimeoutBeforeTheStartEventIsNamedToo() throws Exception {
        // The time limit may be shorter than the wait for the start event:
        // when it cuts that wait, it — not a generic failure — is reported.
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> server.blockWithoutResponse(exchange))) {
            Filesystem fs = filesystemFor(envd);
            try {
                fs.watchDir("/home/user", new Filesystem.WatchOptions()
                    .requestTimeoutMs(0).timeoutMs(150));
                fail("expected a time-limit SandboxException");
            } catch (SandboxException e) {
                assertTrue("expected the time limit named, got: " + e.getMessage(),
                    e.getMessage().contains("WatchOptions.timeoutMs"));
            }
        }
    }

    @Test(timeout = 15000)
    public void watchDirRequiresTheStartEventFirst() throws Exception {
        // The first frame must be the start event: without it the runtime
        // did not confirm the watch, so watchDir fails instead of returning
        // a handle that is not ready.
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> server.respond(exchange,
            dataFrame(watchEvent("a.txt", EventType.EVENT_TYPE_CREATE)),
            endOfStreamFrame()))) {
            Filesystem fs = filesystemFor(envd);
            try {
                fs.watchDir("/home/user", new Filesystem.WatchOptions());
                fail("expected a SandboxException for a missing start event");
            } catch (SandboxException e) {
                assertTrue("expected the start-event message, got: " + e.getMessage(),
                    e.getMessage().contains("expected start event"));
            }
        }
    }

    @Test(timeout = 15000)
    public void watchDirReportsTheServerErrorToOnExit() throws Exception {
        // A server error travelling in the end-of-stream trailer is
        // reported to onExit, with the server's message.
        final CountDownLatch exited = new CountDownLatch(1);
        final AtomicReference<SandboxException> exit = new AtomicReference<>();
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> server.respond(exchange,
            dataFrame(watchStart()),
            errorTrailerFrame("{\"error\":{\"code\":\"internal\",\"message\":\"envd watch exploded\"}}")))) {
            Filesystem fs = filesystemFor(envd);
            fs.watchDir("/home/user", new Filesystem.WatchOptions()
                .onExit(e -> { exit.set(e); exited.countDown(); }));
            assertTrue("onExit must report the end of the watch", exited.await(5, TimeUnit.SECONDS));
            assertNotNull("expected the server error to be reported", exit.get());
            assertTrue("expected the extracted server message, got: " + exit.get().getMessage(),
                exit.get().getMessage().contains("envd watch exploded")
                    && !exit.get().getMessage().contains("\"error\""));
        }
    }

    @Test(timeout = 15000)
    public void closeAllWatchHandlesEndsEveryWatch() throws Exception {
        final CountDownLatch exited = new CountDownLatch(2);
        try (MockEnvd envd = MockEnvd.start((server, exchange, path) -> server.respondThenBlock(exchange,
            dataFrame(watchStart())))) {
            Filesystem fs = filesystemFor(envd);
            fs.watchDir("/home/user/a", new Filesystem.WatchOptions().onExit(e -> exited.countDown()));
            fs.watchDir("/home/user/b", new Filesystem.WatchOptions().onExit(e -> exited.countDown()));
            fs.closeAllWatchHandles();
            assertTrue("closing the client must end both watches", exited.await(5, TimeUnit.SECONDS));
        }
    }

    @Test
    public void watchOptionsRejectNegativeLimits() {
        try {
            new Filesystem.WatchOptions().timeoutMs(-1);
            fail("expected a negative timeoutMs to be rejected");
        } catch (IllegalArgumentException expected) {
        }
        try {
            new Filesystem.WatchOptions().requestTimeoutMs(-1);
            fail("expected a negative requestTimeoutMs to be rejected");
        } catch (IllegalArgumentException expected) {
        }
        assertNull("unset means the 60s default", new Filesystem.WatchOptions().getTimeoutMs());
    }
}
