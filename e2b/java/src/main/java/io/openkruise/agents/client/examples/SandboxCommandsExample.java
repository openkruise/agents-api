package io.openkruise.agents.client.examples;

import java.io.FileInputStream;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.security.cert.Certificate;
import java.security.cert.CertificateFactory;
import java.util.Collections;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.FutureTask;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import java.util.function.BooleanSupplier;
import javax.net.ssl.SSLContext;
import javax.net.ssl.TrustManager;
import javax.net.ssl.TrustManagerFactory;
import javax.net.ssl.X509TrustManager;

import io.openkruise.agents.client.e2b.ConnectionConfig;
import io.openkruise.agents.client.e2b.Sandbox;
import io.openkruise.agents.client.e2b.SandboxApi;
import io.openkruise.agents.client.e2b.api.models.NewSandbox;
import io.openkruise.agents.client.runtime.commands.CommandExitException;
import io.openkruise.agents.client.runtime.commands.CommandHandle;
import io.openkruise.agents.client.runtime.commands.CommandInputHandle;
import io.openkruise.agents.client.runtime.commands.CommandResult;
import io.openkruise.agents.client.runtime.commands.Commands;
import io.openkruise.agents.client.runtime.commands.Commands.ProcessInfo;
import io.openkruise.agents.client.runtime.commands.Pty;
import io.openkruise.agents.client.runtime.envd.process.Signal;

import okhttp3.OkHttpClient;

/**
 * E2B mode Commands complete usage example
 *
 * <p>Environment variables (defaults in parentheses) so a prebuilt jar can be
 * pointed at any environment without recompiling:
 *
 * <ul>
 *   <li>{@code E2B_TEMPLATE}  -> template ({@code code-interpreter})
 *   <li>{@code E2B_PROTOCOL}  -> protocol ({@code PRIVATE}; {@code NATIVE} for subdomain routing)
 *   <li>{@code E2B_SCHEME}    -> scheme (derived: {@code https} when SSL_CERT_FILE is set, else {@code http})
 *   <li>{@code SSL_CERT_FILE} -> CA bundle trusted for https (PEM)
 * </ul>
 *
 * <p>{@code E2B_API_KEY} and {@code E2B_DOMAIN} are read by
 * {@link ConnectionConfig.Builder} defaults.
 */
public class SandboxCommandsExample {
    private static final String DEFAULT_TEMPLATE = "code-interpreter";

    /** Control-plane sandbox lifetime (seconds). The example keeps one input
     *  stream idle for more than a minute, so the sandbox gets a generous
     *  lifetime. */
    private static final int SANDBOX_LIFETIME_SECONDS = 600;

    private static String envOr(String key, String fallback) {
        String v = System.getenv(key);
        return (v == null || v.isEmpty()) ? fallback : v;
    }

    public static void main(String[] args) {
        System.out.println("========== E2B Sandbox Commands Java SDK Example ==========");

        // ========== 1. Connection configuration ==========
        // Defaults to the private path-gateway routing ({domain}/kruise/...);
        // buildConfig lists the environment variables that override it.
        //
        //   Native  -> API: https://api.<domain>
        //              Sandbox: https://<port>-<sandboxID>.<domain>
        //   Private -> API: <scheme>://<domain>/kruise/api
        //              Sandbox: <scheme>://<domain>/kruise/<sandboxID>/<port>
        ConnectionConfig config = buildConfig();

        SandboxApi api = new SandboxApi(config);
        String sandboxId = null;

        try {
            Sandbox sandbox = api.create(new NewSandbox()
                .templateID(envOr("E2B_TEMPLATE", DEFAULT_TEMPLATE))
                .timeout(SANDBOX_LIFETIME_SECONDS));
            sandboxId = sandbox.getSandboxID();
            System.out.println("Sandbox created successfully, sandboxId: " + sandboxId);

            System.out.printf("Created successfully, sandboxId: %s%n", sandbox.getSandboxID());
            System.out.printf("Sandbox URL: %s%n", sandbox.getSandboxURL());

            // ========== 4. Command operations demo ==========
            System.out.println("\n--- Command Operations Demo ---");
            demonstrateCommandOperations(sandbox.commands);

            // The numbers of the two sections below are those of the same
            // steps in the Go e2b-example; the sections above keep their own
            // numbering.
            // ========== 8. PTY Session Demo ==========
            System.out.println("\n--- PTY Session Demo ---");
            demonstratePty(sandbox.pty);

            // ========== 9. Command Streaming Demo ==========
            System.out.println("\n--- Command Streaming Demo ---");
            demonstrateCommandStreaming(sandbox.commands);

            System.out.println("\n========== Example Completed ==========");
        } catch (Exception e) {
            System.err.println("Operation error: " + e.getMessage());
            e.printStackTrace();
        } finally {
            // Ensure sandbox resources are released
            if (sandboxId != null) {
                try {
                    api.kill(sandboxId);
                    System.out.println("Sandbox cleaned up: " + sandboxId);
                } catch (Exception ignored) {
                    System.out.println("Sandbox cleanup error: " + sandboxId);
                }
            }
        }
    }

    /** Builds the connection config the same way as the Go e2b-example:
     *  private path-gateway routing by default, scheme derived from
     *  SSL_CERT_FILE presence, custom trust store for self-signed CAs. */
    private static ConnectionConfig buildConfig() {
        // Default to the private path-gateway routing ({domain}/kruise/...);
        // set E2B_PROTOCOL=NATIVE for subdomain-based routing.
        String protocol = envOr("E2B_PROTOCOL", "PRIVATE");

        // Derive scheme from SSL_CERT_FILE presence unless set explicitly.
        String scheme = envOr("E2B_SCHEME", "");
        String certFile = System.getenv("SSL_CERT_FILE");
        if (scheme.isEmpty()) {
            scheme = (certFile != null && !certFile.isEmpty()) ? "https" : "http";
        }

        System.out.printf("Config: template=%s, protocol=%s, scheme=%s%n",
            envOr("E2B_TEMPLATE", DEFAULT_TEMPLATE), protocol, scheme);

        // Reads E2B_API_KEY and E2B_DOMAIN from environment variables.
        ConnectionConfig.Builder builder = new ConnectionConfig.Builder()
            .protocol(ConnectionConfig.Protocol.valueOf(protocol.toUpperCase()))
            .scheme(scheme);

        // Trust the CA bundle from SSL_CERT_FILE (self-signed environments).
        if (certFile != null && !certFile.isEmpty() && "https".equals(scheme)) {
            try {
                builder.httpClient(trustingClient(certFile));
            } catch (Exception e) {
                throw new IllegalStateException("Failed to load SSL_CERT_FILE " + certFile, e);
            }
        }
        return builder.build();
    }

    /** Builds an OkHttpClient that trusts only the PEM CA bundle at the
     *  given path, replacing the platform default trust store
     *  (self-signed environments). */
    private static OkHttpClient trustingClient(String certFile) throws Exception {
        CertificateFactory cf = CertificateFactory.getInstance("X.509");
        KeyStore keyStore = KeyStore.getInstance(KeyStore.getDefaultType());
        keyStore.load(null, null);
        try (InputStream in = new FileInputStream(certFile)) {
            int i = 0;
            for (Certificate cert : cf.generateCertificates(in)) {
                keyStore.setCertificateEntry("ca-" + i++, cert);
            }
        }
        TrustManagerFactory tmf = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm());
        tmf.init(keyStore);
        X509TrustManager trustManager = (X509TrustManager) tmf.getTrustManagers()[0];
        SSLContext sslContext = SSLContext.getInstance("TLS");
        sslContext.init(null, new TrustManager[]{trustManager}, null);
        return new OkHttpClient.Builder()
            .sslSocketFactory(sslContext.getSocketFactory(), trustManager)
            .build();
    }

    // ======================== Command operations demo ========================

    private static void demonstrateCommandOperations(Commands commands) {
        // [1] Execute simple command
        System.out.println("\n[1] Execute 'pwd'...");
        try {
            CommandResult result = commands.run("pwd");
            System.out.printf("    Exit: %d, Stdout: %s", result.getExitCode(), result.getStdout());
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
        }

        // [2] Execute command with environment variables and working directory
        System.out.println("\n[2] Execute command with env vars and cwd...");
        try {
            Map<String, String> envs = new HashMap<>();
            envs.put("TEST_VAR", "hello-from-java-sdk");

            CommandResult result = commands.run("echo $TEST_VAR && pwd",
                new Commands.RunOptions().envs(envs).cwd("/tmp"));
            System.out.printf("    Exit: %d, Stdout: %s", result.getExitCode(), result.getStdout());
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
        }

        // [3] List current processes
        System.out.println("\n[3] List current processes...");
        listProcesses(commands);

        // [4] Start background process
        System.out.println("\n[4] Start background process: sleep 60...");
        CommandHandle handle = null;
        long pid = 0;
        try {
            handle = commands.runBackground("sleep 60", new Commands.RunOptions());
            pid = handle.getPid();
            System.out.printf("    Background process started, PID: %d%n", pid);
            Thread.sleep(1000);
        } catch (Exception e) {
            System.err.println("    Failed to start background process: " + e.getMessage());
            return;
        }

        // [5] Verify process appears in list
        System.out.println("\n[5] List processes again (should include new process)...");
        listProcesses(commands);

        // [6] Send stdin
        System.out.println("\n[6] Send stdin to background process...");
        try {
            commands.sendInput((int) pid, "sample input\n");
            System.out.printf("    Sent input to PID %d%n", pid);
        } catch (Exception e) {
            System.out.printf("    Failed to send stdin (expected for non-interactive process): %s%n", e.getMessage());
        }

        // [7] Kill background process
        System.out.println("\n[7] Kill background process...");
        try {
            boolean killed = commands.kill((int) pid);
            System.out.printf("    Kill PID %d: %s%n", pid, killed);
        } catch (Exception e) {
            System.err.println("    Kill failed: " + e.getMessage());
        }

        // [8] Verify process terminated
        try {
            Thread.sleep(1000);
        } catch (InterruptedException ignored) {}
        System.out.println("\n[8] Verify process terminated...");
        if (isProcessRunning(commands, pid)) {
            System.out.printf("    Warning: Process %d is still running%n", pid);
        } else {
            System.out.printf("    Confirmed: Process %d has terminated%n", pid);
        }

        // 关闭 handle
        if (handle != null) {
            handle.close();
        }
    }

    // ======================== PTY session demo ========================

    /**
     * Accumulates the output of a PTY so that the example can check what the
     * shell printed. A terminal echoes the typed input and emits escape
     * sequences, so the raw output is not printed.
     */
    private static final class PtyOutput {
        private final StringBuilder out = new StringBuilder();

        synchronized void append(byte[] data) {
            out.append(new String(data, StandardCharsets.UTF_8));
        }

        synchronized boolean contains(String text) {
            return out.indexOf(text) >= 0;
        }
    }

    /** Blocks until done returns true, polling every 50ms, and reports whether
     * done became true before the timeout. */
    private static boolean waitFor(long timeoutMs, BooleanSupplier done) {
        long deadline = System.currentTimeMillis() + timeoutMs;
        while (System.currentTimeMillis() < deadline) {
            if (done.getAsBoolean()) {
                return true;
            }
            try {
                Thread.sleep(50);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                break;
            }
        }
        return done.getAsBoolean();
    }

    /**
     * Exercises the PTY API surface (sandbox.pty), which is separate from
     * Commands: a PTY has its own input methods and its own output callback.
     */
    private static void demonstratePty(Pty pty) {
        PtyOutput out = new PtyOutput();

        // [1] Create: an interactive login shell (/bin/bash) in a pseudo-terminal.
        // Its output is delivered to onData, as bytes, as it arrives; it does not
        // go to a command's stdout callback.
        System.out.println("\n[1] Creating a PTY: an interactive /bin/bash, 80x24...");
        CommandHandle handle;
        try {
            handle = pty.create(new Pty.PtyCreateOptions()
                .cols(80)
                .rows(24)
                .onData(out::append)
                // The limit on the PTY's output stream. Leaving it unset applies
                // the default of 60s, like the official E2B SDK.
                .timeoutMs(2 * 60 * 1000L));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
            return;
        }
        int pid = (int) handle.getPid();
        System.out.printf("    PTY started with PID: %d%n", pid);

        // [2] Send input with pty.sendInput: one request carrying one piece of
        // input. The terminal echoes what was typed, so the marker is spelled
        // out by the shell only, not by the typed line.
        System.out.println("\n[2] Sending input (Pty.sendInput)...");
        try {
            pty.sendInput(pid, "echo pty-hello-$((6*7))\n".getBytes(StandardCharsets.UTF_8));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
        }
        if (waitFor(15000, () -> out.contains("pty-hello-42"))) {
            System.out.println("    The shell answered: pty-hello-42");
        } else {
            System.out.println("    The shell did not answer within 15s");
        }

        // [3] Resize the PTY, then ask the terminal for its size.
        System.out.println("\n[3] Resizing the PTY to 120x40 (Pty.resize)...");
        try {
            pty.resize(pid, 120, 40);
            pty.sendInput(pid, "stty size\n".getBytes(StandardCharsets.UTF_8));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
        }
        if (waitFor(15000, () -> out.contains("40 120"))) {
            System.out.println("    stty size reports: 40 120 (rows columns)");
        } else {
            System.out.println("    The shell did not report the new size within 15s");
        }

        // [4] Send input through an input stream: pty.streamInput keeps one
        // ordered stream open, unlike sendInput whose every call is a separate
        // request. The input reaches the shell while the stream is open; it does
        // not wait for close().
        System.out.println("\n[4] Sending input through an input stream (Pty.streamInput)...");
        CommandInputHandle in = null;
        try {
            in = pty.streamInput(pid);
            in.send("echo from-stream-$((1))input\n");
        } catch (Exception e) {
            System.err.println("    Error with the input stream: " + e.getMessage());
        }
        System.out.println("    The stream stays open; waiting up to 15s for the shell to answer...");
        if (waitFor(15000, () -> out.contains("from-stream-1input"))) {
            System.out.println("    The shell answered while the stream was open: from-stream-1input");
        } else {
            System.out.println("    FAIL: the shell did not answer within 15s while the stream was open");
        }
        // close() ends the stream and waits for the runtime to acknowledge
        // it. It does not end the shell session.
        closeInput(in);

        // [5] Disconnect stops receiving the PTY's output; the shell keeps
        // running.
        System.out.println("\n[5] Disconnecting from the PTY (the shell keeps running)...");
        handle.disconnect();

        // [6] Connect to the running PTY by its PID.
        System.out.println("\n[6] Connecting to the running PTY by PID (Pty.connect)...");
        CommandHandle reconnected;
        try {
            reconnected = pty.connect(pid, new Pty.PtyConnectOptions()
                .onData(out::append)
                .timeoutMs(2 * 60 * 1000L));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
            return;
        }
        try {
            pty.sendInput(pid, "echo re$((2))connected\n".getBytes(StandardCharsets.UTF_8));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
        }
        if (waitFor(15000, () -> out.contains("re2connected"))) {
            System.out.println("    The shell answered after the reconnect: re2connected");
        } else {
            System.out.println("    The shell did not answer within 15s");
        }
        reconnected.disconnect();

        // [7] Kill the PTY.
        System.out.println("\n[7] Killing the PTY (Pty.kill)...");
        try {
            System.out.printf("    Kill PID %d: %s%n", pid, pty.kill(pid));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
        }

        // [8] Create a PTY with the remaining creation options: the user, the
        // working directory, environment variables and the wait for the PTY
        // to start.
        System.out.println("\n[8] Creating a PTY with user, cwd, envs and requestTimeoutMs...");
        PtyOutput opts = new PtyOutput();
        CommandHandle withOptions;
        try {
            withOptions = pty.create(new Pty.PtyCreateOptions()
                .cols(80)
                .rows(24)
                .onData(opts::append)
                .timeoutMs(2 * 60 * 1000L)
                // The limit on the wait for the PTY to start; it does not
                // bound the session.
                .requestTimeoutMs(10 * 1000L)
                .user("root")
                .cwd("/tmp")
                .envs(Collections.singletonMap("PTY_DEMO", "pty-env-demo")));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
            return;
        }
        int pid3 = (int) withOptions.getPid();
        System.out.printf("    PTY started with PID: %d%n", pid3);
        // The typed line spells none of the expected answers out.
        try {
            pty.sendInput(pid3, "whoami; pwd; echo $PTY_DEMO\n".getBytes(StandardCharsets.UTF_8));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
        }
        if (waitFor(15000, () -> opts.contains("root") && opts.contains("/tmp")
            && opts.contains("pty-env-demo"))) {
            System.out.printf("    In the PTY output: user is root: %s, cwd is /tmp: %s, $PTY_DEMO is set: %s%n",
                opts.contains("root"), opts.contains("/tmp"), opts.contains("pty-env-demo"));
        } else {
            System.out.println("    The PTY did not answer within 15s");
        }

        // [9] An input stream with a time limit: once the limit passed, send
        // and close report the failure.
        System.out.println("\n[9] Opening an input stream with a 3s time limit (Pty.streamInput, StreamInputOpts.timeoutMs)...");
        try {
            CommandInputHandle limited = pty.streamInput(pid3, new Commands.StreamInputOpts().timeoutMs(3000));
            try {
                limited.send("echo before-the-limit\n");
            } catch (Exception e) {
                System.err.println("    Error: " + e.getMessage());
            }
            System.out.println("    Waiting 5s for the 3s limit of the stream to pass...");
            Thread.sleep(5000);
            try {
                limited.send("echo after-the-limit\n");
                System.out.println("    FAIL: Send after the limit did not fail");
            } catch (Exception e) {
                System.out.println("    Send after the limit failed as expected: " + e.getMessage());
            }
            try {
                limited.close();
                System.out.println("    FAIL: Close after the limit did not fail");
            } catch (Exception e) {
                System.out.println("    Close reports the failure: " + e.getMessage());
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        }

        // [10] kill reports false for a process that does not exist.
        System.out.println("\n[10] Killing the PTY twice (Pty.kill reports false the second time)...");
        for (int attempt = 1; attempt <= 2; attempt++) {
            try {
                System.out.printf("    Kill #%d: %s%n", attempt, pty.kill(pid3));
                Thread.sleep(1000);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                break;
            } catch (Exception e) {
                System.err.println("    Error on kill #" + attempt + ": " + e.getMessage());
                break;
            }
        }
        withOptions.disconnect();
    }

    /** Ends an input stream opened by a step of this example and reports the
     * outcome of close(). A null handle (the stream could not be opened) is
     * skipped. */
    private static void closeInput(CommandInputHandle in) {
        if (in == null) {
            return;
        }
        try {
            in.close();
            System.out.println("    Input stream closed");
        } catch (Exception e) {
            System.err.println("    Error closing the input stream: " + e.getMessage());
        }
    }

    // ======================== Command streaming demo ========================

    /** An stdout callback of a command that prints every chunk and notes
     * whether output containing a marker has arrived. */
    private static final class OutputMarker {
        private final String marker;
        private boolean seen;

        OutputMarker(String marker) {
            this.marker = marker;
        }

        void onStdout(String chunk) {
            System.out.printf("    [stdout] %s", chunk);
            synchronized (this) {
                seen = seen || chunk.contains(marker);
            }
        }

        synchronized boolean found() {
            return seen;
        }
    }

    /** The outcome of {@link #waitBounded}. */
    private static final class BoundedResult {
        CommandResult result;
        Exception error;
        boolean timedOut;
    }

    /** Waits for a command to end for at most timeoutMs. timedOut reports that
     * the command did not end in time; the command is killed then, as nothing
     * else would end it. */
    private static BoundedResult waitBounded(CommandHandle handle, long timeoutMs) {
        FutureTask<CommandResult> waiter = new FutureTask<>(handle::waitForCompletion);
        Thread thread = new Thread(waiter, "example-command-wait");
        thread.setDaemon(true);
        thread.start();
        BoundedResult bounded = new BoundedResult();
        try {
            bounded.result = waiter.get(timeoutMs, TimeUnit.MILLISECONDS);
        } catch (TimeoutException e) {
            handle.kill();
            bounded.timedOut = true;
        } catch (ExecutionException e) {
            bounded.error = e.getCause() instanceof Exception
                ? (Exception) e.getCause() : e;
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            bounded.error = e;
        }
        return bounded;
    }

    /**
     * Exercises the command features around a running command: tags, background
     * output callbacks, input streams, the completed state, signals and
     * closing stdin.
     */
    private static void demonstrateCommandStreaming(Commands commands) {
        // [1] Start a command with a tag and output callbacks. The callbacks are
        // invoked as output arrives; waitForCompletion does not have to be
        // called for them. answered notes the line step 3 writes, so that the
        // step can tell when the command has printed it.
        System.out.println("\n[1] Starting a tagged command with output callbacks...");
        OutputMarker answered = new OutputMarker("got: hello from the input stream");
        CommandHandle handle;
        try {
            handle = commands.runBackground(
                "IFS= read -r line; echo \"got: $line\"; sleep 1; echo finished",
                new Commands.RunOptions()
                    .stdin(true)
                    .tag("stream-input-demo")
                    .onStdout(answered::onStdout)
                    .onStderr(chunk -> System.out.printf("    [stderr] %s", chunk)));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
            return;
        }
        int pid = (int) handle.getPid();
        System.out.printf("    Started with PID: %d, isCompleted: %s%n", pid, handle.isCompleted());

        // [2] List: the command can be found by its tag.
        System.out.println("\n[2] Listing processes (looking for the tag)...");
        long found = findProcessByTag(commands, "stream-input-demo");
        if (found != 0) {
            System.out.printf("    Found the command by its tag, PID: %d%n", found);
        } else {
            System.out.println("    No process with the tag was found");
        }

        // [3] Write to stdin through an input stream: commands.streamInput
        // delivers everything sent through it in order, on one stream. The input
        // reaches the command while the stream is open; it does not wait for
        // close().
        System.out.println("\n[3] Writing to stdin through an input stream (Commands.streamInput)...");
        CommandInputHandle in = null;
        try {
            in = commands.streamInput(pid);
            in.send("hello ");
            in.send("from the input stream\n");
        } catch (Exception e) {
            System.err.println("    Error with the input stream: " + e.getMessage());
        }
        System.out.println("    The stream stays open; waiting up to 15s for the command to print the line...");
        if (waitFor(15000, answered::found)) {
            System.out.println("    The command printed the line while the stream was open");
        } else {
            System.out.println("    FAIL: the command did not print the line within 15s while the stream was open");
        }
        // close() ends the stream and waits for the runtime to acknowledge
        // it. It does not signal EOF to the process.
        closeInput(in);

        // [4] Wait for the command to end.
        System.out.println("\n[4] Waiting for the command to finish (waitForCompletion)...");
        try {
            CommandResult result = handle.waitForCompletion();
            System.out.printf("    Exit: %d, Stdout: %s", result.getExitCode(), result.getStdout());
            System.out.printf("    IsCompleted: %s%n", handle.isCompleted());
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
            return;
        } finally {
            handle.close();
        }

        // [5] 关闭进程的 stdin，使 cat 收到 EOF 后退出。此操作需要 envd
        // 实现 CloseStdin RPC；此步骤出错时，示例会终止 cat 以完成清理。
        System.out.println("\n[5] Signalling EOF to the stdin of `cat` (Commands.closeStdin)...");
        CommandHandle cat;
        try {
            cat = commands.runBackground("cat", new Commands.RunOptions().stdin(true));
        } catch (Exception e) {
            System.err.println("    Error starting `cat`: " + e.getMessage());
            return;
        }
        int catPid = (int) cat.getPid();
        boolean catKilled = false;
        try {
            commands.sendInput(catPid, "line for cat\n");
            commands.closeStdin(catPid);
        } catch (Exception e) {
            System.out.println("    closeStdin is not available here: " + e.getMessage());
            System.out.println("    `cat` keeps waiting for stdin: killing it instead");
            cat.kill();
            catKilled = true;
        }
        if (catKilled) {
            System.out.println("    `cat` was killed");
        } else {
            BoundedResult bounded = waitBounded(cat, 15000);
            if (bounded.timedOut) {
                System.out.println("    FAIL: `cat` did not end within 15s after closeStdin; killed it");
            } else if (bounded.error != null) {
                System.err.println("    Error: " + bounded.error.getMessage());
            } else {
                System.out.printf("    `cat` ended on EOF, exit code %d, stdout: %s",
                    bounded.result.getExitCode(), bounded.result.getStdout());
            }
        }
        cat.close();

        // [6] Send a signal other than SIGKILL to a running process.
        System.out.println("\n[6] Sending SIGTERM to a running process (Commands.sendSignal)...");
        CommandHandle sleeper;
        try {
            sleeper = commands.runBackground("sleep 60", new Commands.RunOptions().tag("signal-demo"));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
            return;
        }
        try {
            System.out.printf("    Signal sent: %s%n",
                commands.sendSignal((int) sleeper.getPid(), Signal.SIGNAL_SIGTERM));
            BoundedResult bounded = waitBounded(sleeper, 15000);
            if (bounded.timedOut) {
                System.out.println("    The process did not end within 15s: killed it");
            } else if (bounded.error instanceof CommandExitException) {
                System.out.printf("    The process ended with exit code %d%n",
                    ((CommandExitException) bounded.error).getExitCode());
            } else if (bounded.error != null) {
                System.err.println("    Error: " + bounded.error.getMessage());
            } else {
                System.out.println("    The process ended");
            }
        } finally {
            sleeper.close();
        }

        // [7] An input stream left idle ends at the default limit of 60s: a
        // send after that reports the timeout. The SDK sends a keepalive
        // every 50s while a stream is idle. This step takes about 65s.
        System.out.println("\n[7] Leaving an input stream idle past the default limit of 60s, then writing on it (about 65s)...");
        CommandHandle reader;
        try {
            reader = commands.runBackground("cat", new Commands.RunOptions().stdin(true).tag("idle-input-demo"));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
            return;
        }
        try {
            // No timeoutMs: the default of 60s
            CommandInputHandle idle = commands.streamInput((int) reader.getPid());
            Thread.sleep(65000);
            try {
                idle.send("sent after the limit\n");
                System.out.println("    FAIL: Send after the limit did not fail");
            } catch (Exception e) {
                System.out.println("    Send after the limit failed as expected: " + e.getMessage());
            }
            try {
                idle.close();
                System.out.println("    FAIL: Close after the limit did not fail");
            } catch (Exception e) {
                System.out.println("    Close reports the failure: " + e.getMessage());
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        } finally {
            try {
                reader.kill();
            } catch (Exception ignored) {
                // Cleanup only: the sandbox is killed at the end of the example.
            }
            reader.close();
        }

        // [8] Connect to a running command with output callbacks. Output
        // produced while nobody is connected is not replayed.
        System.out.println("\n[8] Connecting to a running command with output callbacks (Commands.connect, ConnectOptions)...");
        CommandHandle ticker;
        try {
            ticker = commands.runBackground(
                "for i in 1 2 3; do echo \"tick-$i\"; echo \"tock-$i\" >&2; sleep 1; done",
                new Commands.RunOptions().tag("connect-demo"));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
            return;
        }
        int tickerPid = (int) ticker.getPid();
        ticker.disconnect();
        try {
            ticker.waitForCompletion();
            System.out.println("    FAIL: waitForCompletion on the disconnected handle did not fail");
        } catch (Exception e) {
            System.out.println("    waitForCompletion on the disconnected handle: " + e.getMessage());
        }
        System.out.printf("    isCompleted of the disconnected handle: %s%n", ticker.isCompleted());
        try {
            // Let the first pair pass while nobody is connected.
            Thread.sleep(1500);
            CommandHandle connected = commands.connect(tickerPid, new Commands.ConnectOptions()
                .requestTimeoutMs(10 * 1000L)
                .timeoutMs(30 * 1000L)
                .onStdout(chunk -> System.out.printf("    [stdout] %s", chunk))
                .onStderr(chunk -> System.out.printf("    [stderr] %s", chunk)));
            try {
                BoundedResult bounded = waitBounded(connected, 15000);
                if (bounded.timedOut) {
                    System.out.println("    FAIL: the command did not end within 15s");
                } else if (bounded.error != null) {
                    System.err.println("    Error: " + bounded.error.getMessage());
                } else {
                    System.out.printf("    Wait: exit %d, stdout: %s",
                        bounded.result.getExitCode(), bounded.result.getStdout());
                    System.out.printf("    isCompleted: %s%n", connected.isCompleted());
                    // waitForCompletion may be called again once the command ended.
                    try {
                        CommandResult again = connected.waitForCompletion();
                        if (again.getStdout().equals(bounded.result.getStdout())) {
                            System.out.println("    A second waitForCompletion returns the same result");
                        } else {
                            System.out.println("    FAIL: the second waitForCompletion returned a different stdout");
                        }
                    } catch (Exception e) {
                        System.out.println("    FAIL: the second waitForCompletion failed: " + e.getMessage());
                    }
                }
            } finally {
                connected.close();
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
        }
    }

    /** Returns the PID of the first running process carrying the tag, or 0 when
     * there is none. */
    private static long findProcessByTag(Commands commands, String tag) {
        try {
            for (ProcessInfo p : commands.list()) {
                if (tag.equals(p.getTag())) {
                    return p.getPid();
                }
            }
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
        }
        return 0;
    }

    private static void listProcesses(Commands commands) {
        try {
            List<ProcessInfo> processes = commands.list();
            System.out.printf("    Running processes: %d%n", processes.size());
            for (ProcessInfo p : processes) {
                System.out.printf("      - PID: %d, Cmd: %s, Cwd: %s%n",
                    p.getPid(), p.getCmd(), p.getCwd());
            }
        } catch (Exception e) {
            System.err.println("    Failed to list processes: " + e.getMessage());
        }
    }

    private static boolean isProcessRunning(Commands commands, long pid) {
        try {
            List<ProcessInfo> processes = commands.list();
            for (ProcessInfo p : processes) {
                if (p.getPid() == pid) {
                    return true;
                }
            }
        } catch (Exception ignored) {}
        return false;
    }
}
