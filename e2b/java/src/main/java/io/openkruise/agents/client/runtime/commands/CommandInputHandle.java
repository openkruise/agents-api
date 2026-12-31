package io.openkruise.agents.client.runtime.commands;

import com.google.gson.JsonElement;
import com.google.gson.JsonParser;
import com.google.protobuf.ByteString;
import io.openkruise.agents.client.runtime.EnvdMethods;
import io.openkruise.agents.client.runtime.RuntimeConfig;
import io.openkruise.agents.client.runtime.envd.process.ProcessInput;
import io.openkruise.agents.client.runtime.envd.process.ProcessSelector;
import io.openkruise.agents.client.runtime.envd.process.StreamInputRequest;
import io.openkruise.agents.client.runtime.envd.process.StreamInputResponse;
import io.openkruise.agents.client.runtime.exceptions.SandboxException;
import io.openkruise.agents.client.runtime.utils.ConnectStreamReader;
import okhttp3.Call;
import okhttp3.MediaType;
import okhttp3.Request;
import okhttp3.RequestBody;
import okhttp3.Response;
import okio.BufferedSink;

import java.io.IOException;
import java.util.Objects;
import java.util.concurrent.BlockingQueue;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.ScheduledFuture;
import java.util.concurrent.TimeUnit;

/**
 * An ordered, long-lived input stream to a command's stdin or to a PTY, opened
 * with {@link Commands#streamInput(int, Commands.StreamInputOpts)} or
 * {@link Pty#streamInput(int, Commands.StreamInputOpts)}. Input sent through it
 * is delivered in send order, unlike {@link Commands#sendInput(int, String)}
 * and {@link Pty#sendInput(int, byte[])} whose every call is a separate
 * request. The stream is fed on a background thread and kept alive with
 * keepalives while it is idle.
 * <p>
 * Sending input only queues it: a failure of the stream surfaces from the next
 * send or from close. {@link #close()} ends the stream and waits for the
 * runtime to acknowledge it; it does not signal EOF to the process.
 */
public class CommandInputHandle implements AutoCloseable {
    private static final String CLOSED_MESSAGE = "Cannot send input after the input handle is closed;"
        + " open a new one with Commands.streamInput or Pty.streamInput";
    private static final MediaType CONNECT_PROTO = MediaType.get("application/connect+proto");

    /** The marker ending the stream, and the marker of its overall timeout. */
    private static final Object CLOSE_MARKER = new Object();
    private static final Object TIMEOUT_MARKER = new Object();

    private final Commands commands;
    private final long pid;
    /** Selects the PTY input channel instead of stdin. */
    private final boolean pty;
    /** The overall timeout in milliseconds, null when the stream is unbounded. */
    private final Long timeoutMs;
    /** How long the stream may stay idle before a keepalive is sent. */
    private final long keepaliveIntervalMs;

    /** Input queued for transmission, and the markers ending or failing it.
     * Items are byte[] copies of the sent input. */
    private final BlockingQueue<Object> queue = new LinkedBlockingQueue<>();
    /** Released when the stream ended. */
    private final CountDownLatch done = new CountDownLatch(1);
    /** Guards the closing/finished check of send() against the end of the
     * stream, so input is never queued into a stream that already ended. */
    private final Object stateLock = new Object();

    private final Call call;
    private volatile boolean timedOut;
    private boolean closing;
    private volatile boolean finished;
    /** Why the stream failed; null once it ended cleanly. */
    private volatile SandboxException failure;

    CommandInputHandle(Commands commands, long pid, boolean pty, Commands.StreamInputOpts options) {
        this.commands = commands;
        this.pid = pid;
        this.pty = pty;
        if (options.getTimeoutMs() == null) {
            this.timeoutMs = RuntimeConfig.DEFAULT_STREAM_TIMEOUT_MS;
        } else if (options.getTimeoutMs() == 0) {
            this.timeoutMs = null;
        } else {
            this.timeoutMs = options.getTimeoutMs();
        }
        this.keepaliveIntervalMs = RuntimeConfig.KEEPALIVE_PING_INTERVAL_MS;

        Request request = commands.buildClientStreamingRequest(EnvdMethods.PROCESS_STREAM_INPUT,
            new StreamBody(), Commands.keepaliveHeaders());
        this.call = commands.streamingClient.newCall(request);

        Thread pump = new Thread(this::run, (pty ? "pty-input-" : "command-input-") + pid);
        pump.setDaemon(true);
        pump.start();
    }

    /** Reads the stream's response once the request body was written, and
     * records how the stream ended. */
    private void run() {
        ScheduledFuture<?> timeout = null;
        if (timeoutMs != null) {
            timeout = Commands.watchdogScheduler().schedule(() -> {
                timedOut = true;
                call.cancel();
                queue.offer(TIMEOUT_MARKER);
            }, timeoutMs, TimeUnit.MILLISECONDS);
        }
        Response response = null;
        try {
            response = call.execute();
            if (!response.isSuccessful()) {
                // A rejection that never reaches the handler — a proxy in
                // between, a content type the server refuses — is answered
                // like a unary error: the HTTP status plus, when the sender
                // follows the Connect protocol, a JSON body
                // {"code":"...","message":"..."} naming the cause. An
                // error raised by the handler itself is a 200 whose
                // end-of-stream trailer carries it (read below).
                String serverMessage = connectErrorMessage(response);
                fail(new SandboxException("StreamInput HTTP request failed: "
                    + response.code() + " " + response.message()
                    + (serverMessage != null ? ": " + serverMessage : "")));
                return;
            }
            // Over the Connect protocol the response of a client-streaming
            // call is enveloped like any other streaming RPC — connect-go
            // only distinguishes unary from streaming on both sides — so it
            // is not the plain message a unary call would get: the runtime's
            // acknowledgement is a message frame followed by an end-of-stream
            // frame, which carries the handler's error as
            // {"error":{"code","message"}} when the input was refused. (The
            // Go side reads these same bytes through connect-go's
            // CloseAndReceive.) The message is empty today; the response is
            // drained so the connection stays reusable, and a clean end or
            // a trailer error is recorded as such.
            ConnectStreamReader<StreamInputResponse> reader =
                new ConnectStreamReader<>(response.body().byteStream(), StreamInputResponse.parser());
            try {
                while (reader.hasNext()) {
                    reader.next();
                }
            } finally {
                reader.close();
            }
            IOException lastError = reader.getLastError();
            String trailerError = reader.getTrailerError();
            if (lastError != null) {
                fail(lastError);
            } else if (trailerError != null) {
                fail(new SandboxException("Input stream failed: " + trailerError));
            }
        } catch (Exception e) {
            fail(e);
        } finally {
            if (response != null) {
                response.close();
            }
            if (timeout != null) {
                timeout.cancel(false);
            }
            synchronized (stateLock) {
                finished = true;
            }
            done.countDown();
        }
    }

    /** The sender's message from the body of a non-2xx answer when that body
     * is the Connect protocol's unary error JSON, {"code":"...","message":"..."}
     * (at the top level, unlike the {"error":{...}} of an enveloped trailer)
     * — or null when the response carries none (another content type,
     * another shape, an unreadable body); the HTTP status is reported either
     * way. Shared with Commands for the unary calls' non-2xx answers. */
    static String connectErrorMessage(Response response) {
        MediaType contentType = response.body().contentType();
        if (contentType == null || !"json".equalsIgnoreCase(contentType.subtype())) {
            return null;
        }
        try {
            JsonElement message = JsonParser.parseString(response.body().string())
                .getAsJsonObject().get("message");
            if (message != null && !message.isJsonNull()) {
                return message.getAsString();
            }
        } catch (IOException | RuntimeException ignored) {
            // Not the expected shape — the status line is the message then.
        }
        return null;
    }

    /** Records the failure of the stream: the overall timeout when it cut
     * the stream, else the stream error itself. Called once per failure. */
    private void fail(Exception e) {
        if (timedOut) {
            failure = new SandboxException("Timed out after " + timeoutMs
                + "ms (StreamInputOpts.timeoutMs; the input stream was closed,"
                + " the process may still be running in the sandbox)", e);
        } else {
            String message = e.getMessage();
            failure = new SandboxException("Input stream failed: "
                + (message != null ? message : e.getClass().getSimpleName()), e);
        }
    }

    /** Queues input for transmission, in call order. It returns without
     * waiting for the input to reach the sandbox. The input is copied.
     *
     * @throws SandboxException     if the stream failed: every send after the
     *                             failure reports it
     * @throws IllegalStateException if the handle is closed or its stream
     *                             already ended
     * @throws NullPointerException if data is null
     */
    public void send(byte[] data) {
        Objects.requireNonNull(data, "data cannot be null");
        byte[] copy = data.clone();
        synchronized (stateLock) {
            if (failure != null) {
                throw failure;
            }
            if (closing || finished) {
                throw new IllegalStateException(CLOSED_MESSAGE);
            }
            queue.offer(copy);
        }
    }

    /** Queues UTF-8 input for transmission; see {@link #send(byte[])}. */
    public void send(String data) {
        Objects.requireNonNull(data, "data cannot be null");
        send(data.getBytes(java.nio.charset.StandardCharsets.UTF_8));
    }

    /**
     * Ends the input stream and waits for the runtime to acknowledge it. It
     * may be called more than once: the later calls wait for the same end and
     * return the same outcome.
     * <p>
     * Ending the stream does not signal EOF to the process. To do that, close
     * the process's stdin with {@link Commands#closeStdin(int)}, or send Ctrl+D
     * to a PTY.
     *
     * @throws SandboxException if the stream failed, or the waiting thread
     *                         was interrupted (its interrupted flag is set
     *                         again in that case)
     */
    @Override
    public void close() {
        synchronized (stateLock) {
            if (!closing) {
                closing = true;
                queue.offer(CLOSE_MARKER);
            }
        }
        try {
            done.await();
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new SandboxException("Interrupted while waiting for the input stream to close", e);
        }
        SandboxException streamFailure = failure;
        if (streamFailure != null) {
            throw streamFailure;
        }
    }

    private StreamInputRequest startFrame() {
        return StreamInputRequest.newBuilder()
            .setStart(StreamInputRequest.StartEvent.newBuilder()
                .setProcess(ProcessSelector.newBuilder().setPid((int) pid).build()))
            .build();
    }

    private StreamInputRequest keepaliveFrame() {
        return StreamInputRequest.newBuilder()
            .setKeepalive(StreamInputRequest.KeepAlive.getDefaultInstance())
            .build();
    }

    private StreamInputRequest dataFrame(byte[] data) {
        ProcessInput.Builder input = ProcessInput.newBuilder();
        if (pty) {
            input.setPty(ByteString.copyFrom(data));
        } else {
            input.setStdin(ByteString.copyFrom(data));
        }
        return StreamInputRequest.newBuilder()
            .setData(StreamInputRequest.DataEvent.newBuilder().setInput(input))
            .build();
    }

    /** The request body: the enveloped Connect Protocol frames of the
     * stream, written while the stream is fed. The request is complete once
     * close() ended the stream, which is when the server answers. */
    private final class StreamBody extends RequestBody {
        @Override
        public MediaType contentType() {
            return CONNECT_PROTO;
        }

        /** Unknown length: the body is streamed in chunks until the stream
         * ends. */
        @Override
        public long contentLength() {
            return -1;
        }

        /** Never replayed: a retry would write the start frame and the queued
         * input to a new connection while what the failed attempt already
         * sent is lost, so the runtime would receive a partial or duplicated
         * stream. A failed stream is reported instead. */
        @Override
        public boolean isOneShot() {
            return true;
        }

        @Override
        public void writeTo(BufferedSink sink) throws IOException {
            writeFrame(sink, startFrame());
            while (true) {
                Object item;
                try {
                    item = queue.poll(keepaliveIntervalMs, TimeUnit.MILLISECONDS);
                } catch (InterruptedException e) {
                    Thread.currentThread().interrupt();
                    throw new IOException("Interrupted while waiting for input", e);
                }
                if (item == null) {
                    // Idle: keep the stream alive.
                    writeFrame(sink, keepaliveFrame());
                    continue;
                }
                if (item == CLOSE_MARKER) {
                    return;
                }
                if (item == TIMEOUT_MARKER) {
                    throw new IOException("Input stream timed out");
                }
                writeFrame(sink, dataFrame((byte[]) item));
            }
        }
    }

    /** Writes one Connect Protocol frame — 1 byte flags + 4 bytes big-endian
     * length + payload — and flushes it, so the runtime receives it right
     * away. */
    private static void writeFrame(BufferedSink sink, StreamInputRequest frame) throws IOException {
        byte[] payload = frame.toByteArray();
        sink.writeByte(0);
        sink.writeInt(payload.length);
        sink.write(payload);
        sink.flush();
    }
}
