package io.openkruise.agents.client.examples;

import io.openkruise.agents.client.e2b.ConnectionConfig;
import io.openkruise.agents.client.e2b.Sandbox;
import io.openkruise.agents.client.e2b.SandboxApi;
import io.openkruise.agents.client.e2b.api.models.NewSandbox;
import io.openkruise.agents.client.runtime.commands.CommandExitException;
import io.openkruise.agents.client.runtime.commands.CommandHandle;
import io.openkruise.agents.client.runtime.commands.CommandResult;
import io.openkruise.agents.client.runtime.commands.Commands;
import io.openkruise.agents.client.runtime.commands.Commands.RunOptions;

import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.security.KeyStore;
import java.security.cert.Certificate;
import java.security.cert.CertificateFactory;
import java.util.Properties;
import javax.net.ssl.SSLContext;
import javax.net.ssl.TrustManager;
import javax.net.ssl.TrustManagerFactory;
import javax.net.ssl.X509TrustManager;

import okhttp3.OkHttpClient;

/**
 * Background command lifecycle verification — one class, two phases, two
 * separate JVM processes (the official E2B background-command semantics,
 * the same lifecycle as the Go example {@code examples/background-command}):
 *
 * <pre>
 *   java ... SandboxBackgroundCommandExample start            # JVM 1
 *   java ... SandboxBackgroundCommandExample reconnect        # JVM 2 (any later time)
 *   java ... SandboxBackgroundCommandExample reconnect -kill  # same, but kill the process instead of waiting
 * </pre>
 *
 * <p>The full lifecycle demonstrated, numbered as the [1]..[7] steps
 * printed at runtime — the start phase (JVM 1) covers [1]-[3], the
 * reconnect phase (JVM 2) covers [4]-[7]:
 *
 * <pre>
 *   [1] background start -> [2] immediate return -> [3] disconnect ->
 *   [4] reconnect from a new process -> [5] wait -> [6] read the result
 *   file -> [7] kill
 * </pre>
 *
 * <ul>
 *   <li>Start: {@code runBackground} returns a handle as soon as envd
 *       confirms the start event (the process is running in the sandbox);
 *       it does NOT wait for the command to finish. {@code timeoutMs(0)}
 *       disables the command timeout — the equivalent of the official
 *       timeout=0 (the official SDK defaults to 60s; this SDK keeps
 *       unset/zero unbounded).</li>
 *   <li>Detach: {@code CommandHandle.disconnect()} drops the output
 *       subscription without killing the process; the client JVM may then
 *       exit.</li>
 *   <li>Reconnect: a NEW JVM attaches with {@code SandboxApi.connect(sandboxID)}
 *       + {@code commands.connect(pid)} and {@code waitForCompletion()}s.
 *       Streaming stdout/stderr is delivered only to the connection that
 *       started the command — a reconnect receives no historical output —
 *       so this example redirects the job's output to a file and reads it
 *       back with {@code files.readText} after the command finishes.</li>
 *   <li>Kill: with -kill, the reconnected handle kills the process early
 *       ({@code CommandHandle.kill()}, SIGKILL); {@code waitForCompletion}
 *       then reports exit code -1 (the SDK synthesizes -1 when the wait
 *       exits on the kill claim without an end event, and envd itself also
 *       reports -1 for a SIGKILL).</li>
 *   <li>Cleanup: the process ends on its own (or via kill); the sandbox is
 *       killed explicitly at the end of the reconnect phase.</li>
 * </ul>
 *
 * <p>Command timeout vs sandbox lifetime — two different clocks:
 *
 * <ul>
 *   <li>{@code RunOptions.timeoutMs} (data plane) bounds the command's
 *       output stream only; when it fires the stream fails while the
 *       process keeps running.</li>
 *   <li>The sandbox lifetime (control plane, set at creation via
 *       {@code NewSandbox.timeout}, 600s here) bounds everything: when the
 *       sandbox expires it is destroyed and the background process dies
 *       with it. Run the reconnect phase within that window.</li>
 * </ul>
 *
 * <p>The sandboxID + pid pair must be persisted OUTSIDE the JVM (a
 * properties file here; a DB in real deployments) — without it a new
 * process cannot reconnect. This example writes
 * background-state.properties in the working directory.
 *
 * <p>Environment variables (defaults in parentheses) so a prebuilt jar can
 * be pointed at any environment without recompiling:
 *
 * <ul>
 *   <li>{@code E2B_TEMPLATE}   -> template ({@code code-interpreter})
 *   <li>{@code E2B_PROTOCOL}   -> protocol ({@code PRIVATE}; {@code NATIVE} for subdomain routing)
 *   <li>{@code E2B_SCHEME}     -> scheme (derived: {@code https} when SSL_CERT_FILE is set, else {@code http})
 *   <li>{@code SSL_CERT_FILE}  -> CA bundle trusted for https (PEM)
 *   <li>{@code BG_STATE_FILE}  -> state file path (background-state.properties)
 *   <li>{@code BG_RESULT_FILE} -> result file path inside the sandbox (/tmp/bg-result.txt)
 *   <li>{@code BG_JOB_SECONDS} -> how long the background job sleeps (60)
 *   <li>{@code BG_READ_USER}   -> user for the result-file read (empty: no
 *       username is sent and envd's default user applies; set a specific
 *       user when that default cannot access the file, e.g. root)
 * </ul>
 *
 * <p>{@code E2B_API_KEY} and {@code E2B_DOMAIN} are read by
 * {@link ConnectionConfig.Builder} defaults.
 */
public class SandboxBackgroundCommandExample {
    private static final String DEFAULT_TEMPLATE = "code-interpreter";
    private static final String DEFAULT_STATE_FILE = "background-state.properties";
    private static final String DEFAULT_RESULT_FILE = "/tmp/bg-result.txt";
    private static final int DEFAULT_JOB_SECONDS = 60;

    /** Control-plane sandbox lifetime (seconds). It is deliberately
     *  generous: the reconnect phase must run inside it. */
    private static final int SANDBOX_LIFETIME_SECONDS = 600;

    /** Embedded in the job command so the process stays recognizable in
     *  list() output (Cmd/Args); the List check below matches by pid. */
    private static final String MARKER = "background-command-demo";

    private static String envOr(String key, String fallback) {
        String v = System.getenv(key);
        return (v == null || v.isEmpty()) ? fallback : v;
    }

    public static void main(String[] args) {
        String phase = args.length > 0 ? args[0] : "";
        boolean killEarly = args.length > 1
            && (args[1].equals("-kill") || args[1].equals("kill"));
        if (!("start".equals(phase) || "reconnect".equals(phase))
            || (args.length > 1 && !killEarly)) {
            System.err.println("usage: SandboxBackgroundCommandExample start|reconnect [-kill]");
            System.exit(2);
        }

        ConnectionConfig config = buildConfig();
        SandboxApi api = new SandboxApi(config);

        int exit = "start".equals(phase) ? runStart(api) : runReconnect(api, killEarly);
        System.exit(exit);
    }

    /** Builds the connection config the same way as the other verification
     *  demos: private path-gateway routing by default, scheme derived from
     *  SSL_CERT_FILE presence, custom trust store for self-signed CAs. */
    private static ConnectionConfig buildConfig() {
        String template = envOr("E2B_TEMPLATE", DEFAULT_TEMPLATE);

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
            template, protocol, scheme);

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

    // ======================== Phase 1: start (JVM 1) ========================

    private static int runStart(SandboxApi api) {
        String template = envOr("E2B_TEMPLATE", DEFAULT_TEMPLATE);
        String stateFile = envOr("BG_STATE_FILE", DEFAULT_STATE_FILE);
        String resultFile = envOr("BG_RESULT_FILE", DEFAULT_RESULT_FILE);
        // Tolerated like the Go example: a non-numeric (or non-positive)
        // BG_JOB_SECONDS keeps the default instead of failing startup.
        int jobSeconds = DEFAULT_JOB_SECONDS;
        String jobSecondsRaw = envOr("BG_JOB_SECONDS", "");
        if (!jobSecondsRaw.isEmpty()) {
            try {
                int n = Integer.parseInt(jobSecondsRaw.trim());
                if (n > 0) {
                    jobSeconds = n;
                }
            } catch (NumberFormatException ignored) {
            }
        }

        System.out.println("========== Background command example: phase start ==========");
        Sandbox sandbox;
        try {
            sandbox = api.create(new NewSandbox().templateID(template)
                .timeout(SANDBOX_LIFETIME_SECONDS));
        } catch (Exception e) {
            System.out.println("    FAIL: " + e.getMessage());
            return 1;
        }
        String sandboxId = sandbox.getSandboxID();
        System.out.printf("Sandbox created: %s (lifetime %ds)%n", sandboxId, SANDBOX_LIFETIME_SECONDS);

        // The command channel runs as envd's authenticated user (Basic auth
        // header). Worth printing up front: it contrasts with the files
        // channel in [6], where no user means envd's default user (no
        // username parameter is sent).
        try {
            CommandResult id = sandbox.commands.run("id", new RunOptions());
            System.out.println("Commands execute as: " + id.getStdout().trim());
        } catch (Exception e) {
            System.out.println("id probe failed (informational only): " + e.getMessage());
        }

        // [1] Background start: runBackground IS the official
        // run(background=True) — it returns a handle as soon as envd
        // confirms the start event and does NOT wait for completion.
        // timeoutMs(0) disables the command timeout (the official
        // timeout=0; here unset and zero are both unbounded).
        System.out.println();
        System.out.println("[1] background start (runBackground, the official run(background=True))...");
        String jobCmd = String.format("sleep %d && echo done $(date +%%s) > %s # %s",
            jobSeconds, resultFile, MARKER);
        long startedAt = System.nanoTime();
        CommandHandle handle;
        try {
            handle = sandbox.commands.runBackground(jobCmd, new RunOptions().timeoutMs(0));
        } catch (Exception e) {
            System.out.println("    FAIL: " + e.getMessage());
            killSandbox(api, sandboxId);
            return 1;
        }
        long pid = handle.getPid();
        System.out.printf("    pid=%d (sleeps %ds, result -> %s)%n", pid, jobSeconds, resultFile);

        // [2] Immediate return: the handle came back while the job is still
        // sleeping — proof that runBackground does not wait. Persist the
        // reconnection pair (sandboxID + pid) OUTSIDE this JVM.
        System.out.println();
        System.out.println("[2] immediate return (runBackground does not wait for completion)...");
        System.out.printf("    runBackground returned in %.3f ms%n", (System.nanoTime() - startedAt) / 1e6);
        Properties state = new Properties();
        state.setProperty("sandboxId", sandboxId);
        state.setProperty("pid", String.valueOf(pid));
        state.setProperty("resultFile", resultFile);
        try (FileOutputStream out = new FileOutputStream(stateFile)) {
            state.store(out, "background-command reconnect state (sandboxID + pid)");
            System.out.printf("    State persisted to %s (sandboxID + pid)%n", stateFile);
        } catch (Exception e) {
            System.out.println("    FAIL: " + e.getMessage());
            killSandbox(api, sandboxId);
            return 1;
        }

        // [3] Disconnect: drop the output subscription WITHOUT killing the
        // process; this JVM may exit right after. list() proves the process
        // survived the detach.
        System.out.println();
        System.out.println("[3] disconnect (drop the subscription, keep the process running)...");
        handle.disconnect();
        listAndReport(sandbox.commands, pid);

        System.out.println("Client process exiting; the command keeps running in the sandbox.");
        System.out.printf("Run the reconnect phase within the sandbox lifetime (%ds):%n", SANDBOX_LIFETIME_SECONDS);
        System.out.println("  SandboxBackgroundCommandExample reconnect");
        return 0;
    }

    // ======================== Phase 2: reconnect (JVM 2) ========================

    private static int runReconnect(SandboxApi api, boolean killEarly) {
        String stateFile = envOr("BG_STATE_FILE", DEFAULT_STATE_FILE);
        System.out.println("========== Background command example: phase reconnect ==========");

        // [4] Reconnect from a brand-new JVM: the state file carries the
        // sandboxID + pid pair; SandboxApi.connect rebinds to the sandbox,
        // commands.connect(pid) re-attaches to the process.
        System.out.println();
        System.out.println("[4] reconnect from a new process (SandboxApi.connect + commands.connect(pid))...");
        Properties state = new Properties();
        try (InputStream in = new FileInputStream(stateFile)) {
            state.load(in);
        } catch (Exception e) {
            System.out.println("    FAIL: cannot read " + stateFile + ": " + e.getMessage());
            return 1;
        }
        String sandboxId = state.getProperty("sandboxId");
        long pid = Long.parseLong(state.getProperty("pid"));
        String resultFile = state.getProperty("resultFile");
        System.out.printf("    sandboxID=%s, pid=%d (from %s)%n", sandboxId, pid, stateFile);

        Sandbox sandbox;
        CommandHandle handle;
        try {
            sandbox = api.connect(sandboxId);
            handle = sandbox.commands.connect((int) pid);
        } catch (Exception e) {
            System.out.println("    FAIL: " + e.getMessage());
            killSandbox(api, sandboxId);
            return 1;
        }
        System.out.printf("    attached to pid %d from a brand-new client process%n", pid);

        // [5] Wait for the command to end. Output produced BEFORE this
        // connect is not replayed (streaming goes only to the starting
        // connection), so the result is read from the file in [6], not
        // from result.getStdout(). With -kill the reconnected handle kills
        // the process first — kill is an explicit, connection-independent
        // operation, so the handle that just attached can terminate a
        // process started by a different connection.
        if (killEarly) {
            System.out.println();
            System.out.println("[5] wait (with -kill: kill the process first, then wait)...");
            System.out.println("    killing the process via CommandHandle.kill() (SIGKILL)...");
            try {
                if (handle.kill()) {
                    System.out.println("    kill signal sent");
                } else {
                    System.out.println("    kill returned false — the process had already completed");
                }
            } catch (Exception e) {
                // envd reported the process is gone (HTTP 404) or the kill
                // RPC failed: no signal was sent and the handle's completion
                // claim was rolled back (kill() is retryable). The Go
                // example's Kill() surfaces the same cases as a plain false
                // (its handleKill discards the error), so this demo keeps
                // going instead of crashing: the wait below takes whatever
                // envd still reports, and the generic failure path (or [7])
                // still cleans up the sandbox.
                System.out.println("    kill failed (process gone or RPC error): " + e.getMessage());
            }
        } else {
            System.out.println();
            System.out.println("[5] wait for the command to finish (waitForCompletion)...");
        }

        int exitCode;
        String stdout = "";
        String stderr = "";
        try {
            CommandResult result = handle.waitForCompletion();
            exitCode = result.getExitCode();
            stdout = result.getStdout();
            stderr = result.getStderr();
        } catch (CommandExitException e) {
            // A non-zero exit throws with the full result attached (the
            // official throw-on-non-zero contract). The -kill path lands
            // here when envd's real end event is processed before the
            // stream is released; otherwise the kill fast path returns the
            // synthetic -1 result instead of throwing.
            exitCode = e.getExitCode();
            stdout = e.getStdout();
            stderr = e.getStderr();
        } catch (Exception e) {
            System.out.println("    FAIL: " + e.getMessage());
            closeQuietly(handle);
            killSandbox(api, sandboxId);
            return 1;
        }
        // waitForCompletion() already released the output stream (on
        // completion and on error alike); this close is an idempotent
        // backstop. disconnect() is only for stopping the subscription
        // before the command ends (see [3]).
        closeQuietly(handle);

        if (killEarly) {
            // A killed process reports -1: the SDK synthesizes -1 when the
            // wait exits on the kill claim without an end event, and envd
            // itself also reports -1 for a SIGKILL (the raw Unix status,
            // not the shell-style 137).
            System.out.printf("    exit code %d (a killed process reports -1)%n", exitCode);
            System.out.printf("    stdout: \"%s\", stderr: \"%s\"%n", stdout, stderr);
        } else {
            System.out.printf("    exit code %d%n", exitCode);
            System.out.printf("    stdout seen after reconnect: \"%s\" (empty here: the job's output went to a file at start time)%n",
                stdout);
        }

        // [6] Read the result file: the job redirected its output to a file
        // at start time; read it back now. Skipped with -kill — the
        // process was killed before it could write the file.
        if (killEarly) {
            System.out.println();
            System.out.println("[6] read the result file (skipped: killed before writing it)...");
            System.out.printf("    %s was never written%n", resultFile);
        } else {
            System.out.println();
            System.out.println("[6] read the result file (files.readText)...");
            // The read goes through the files channel: without an explicit
            // user no username is sent and envd's default user runs the
            // read (official E2B semantics); pass BG_READ_USER when that
            // default cannot access the file (ownership or permissions).
            String readUser = envOr("BG_READ_USER", "");
            String content;
            try {
                if (readUser.isEmpty()) {
                    System.out.println("    reading as envd's default user (no username sent; override with BG_READ_USER)");
                    content = sandbox.files.readText(resultFile);
                } else {
                    System.out.printf("    reading as user \"%s\"%n", readUser);
                    content = sandbox.files.readText(resultFile, readUser);
                }
            } catch (Exception e) {
                System.out.println("    FAIL: " + e.getMessage());
                System.out.println("    hint: rerun with BG_READ_USER=<a user that exists in the sandbox image, e.g. root> if the default user cannot read the file");
                killSandbox(api, sandboxId);
                return 1;
            }
            System.out.printf("    %s: %s", resultFile, content);
        }

        // [7] Kill (explicit cleanup): the background process has ended (on
        // its own in [5], or via the -kill path); the sandbox is still
        // alive and must be killed explicitly.
        System.out.println();
        System.out.println("[7] kill (explicit cleanup: destroy the sandbox)...");
        killSandbox(api, sandboxId);
        System.out.println("    Sandbox destroyed. Example completed.");
        return 0;
    }

    // ======================== Helpers ========================

    /** Lists the sandbox processes and reports whether pid is among them —
     *  evidence that the command survived the client's disconnect(). */
    private static void listAndReport(Commands commands, long pid) {
        try {
            for (Commands.ProcessInfo p : commands.list()) {
                if (p.getPid() == pid) {
                    System.out.printf("    process %d still running in the sandbox (list)%n", pid);
                    return;
                }
            }
            System.out.printf("    process %d not found in list() (it may have already finished)%n", pid);
        } catch (Exception e) {
            System.out.println("    list() failed (informational only): " + e.getMessage());
        }
    }

    /** Destroys the sandbox, reporting (not failing) on error: it is a
     *  best-effort cleanup at the end of a phase. */
    private static void killSandbox(SandboxApi api, String sandboxId) {
        try {
            api.kill(sandboxId);
        } catch (Exception e) {
            System.out.println("Failed to kill sandbox (it will expire on its own): " + e.getMessage());
        }
    }

    private static void closeQuietly(CommandHandle handle) {
        try {
            handle.close();
        } catch (Exception ignored) {
            // Best-effort stream release; waitForCompletion already released it.
        }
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
}
