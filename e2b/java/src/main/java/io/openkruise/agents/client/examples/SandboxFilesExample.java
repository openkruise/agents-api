package io.openkruise.agents.client.examples;

import java.io.BufferedReader;
import java.io.ByteArrayOutputStream;
import java.io.FileInputStream;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.security.cert.Certificate;
import java.security.cert.CertificateFactory;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;
import java.util.concurrent.BlockingQueue;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;
import javax.net.ssl.SSLContext;
import javax.net.ssl.TrustManager;
import javax.net.ssl.TrustManagerFactory;
import javax.net.ssl.X509TrustManager;

import io.openkruise.agents.client.e2b.ConnectionConfig;
import io.openkruise.agents.client.e2b.Sandbox;
import io.openkruise.agents.client.e2b.SandboxApi;
import io.openkruise.agents.client.runtime.exceptions.SandboxException;
import io.openkruise.agents.client.runtime.filesystem.Filesystem;
import io.openkruise.agents.client.runtime.filesystem.Filesystem.EntryInfo;
import io.openkruise.agents.client.runtime.filesystem.Filesystem.WriteInfo;
import io.openkruise.agents.client.runtime.filesystem.WatchHandle;

import okhttp3.OkHttpClient;

/**
 * E2B mode Files complete usage example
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
public class SandboxFilesExample {
    private static final String DEFAULT_TEMPLATE = "code-interpreter";

    private static String envOr(String key, String fallback) {
        String v = System.getenv(key);
        return (v == null || v.isEmpty()) ? fallback : v;
    }

    public static void main(String[] args) {
        System.out.println("========== E2B Sandbox Files Java SDK Example ==========");

        // ========== 1. Connection configuration ==========
        // Defaults to the private path-gateway routing ({domain}/kruise/...);
        // buildConfig lists the environment variables that override it.
        ConnectionConfig config = buildConfig();

        SandboxApi api = new SandboxApi(config);
        String sandboxId = null;

        try {
            Sandbox sandbox = api.create(envOr("E2B_TEMPLATE", DEFAULT_TEMPLATE));
            sandboxId = sandbox.getSandboxID();
            System.out.println("Sandbox created successfully, sandboxId: " + sandboxId);

            System.out.printf("Created successfully, sandboxId: %s%n", sandbox.getSandboxID());
            System.out.printf("Sandbox URL: %s%n", sandbox.getSandboxURL());

            // ========== 4. File operations demo ==========
            System.out.println("\n--- File Operations Demo ---");
            demonstrateFileOperations(sandbox.files);

            // The number of this section is that of the same step in the Go
            // e2b-example; the section above keeps its own numbering.
            // ========== 10. Directory Watch Demo ==========
            System.out.println("\n--- Directory Watch Demo ---");
            demonstrateWatchDir(sandbox.files);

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

    // ======================== File operations demo ========================

    private static void demonstrateFileOperations(Filesystem files) {
        String testDir = "/tmp/test_" + System.nanoTime();
        String subDir = testDir + "/subdir";
        String renamedDir = testDir + "/renamed_subdir";

        // [1] Create directory
        System.out.printf("%n[1] Create directory: %s%n", testDir);
        try {
            boolean created = files.makeDir(testDir);
            System.out.printf("    Directory created: %s%n", created);
        } catch (Exception e) {
            System.err.println("    Creation failed: " + e.getMessage());
            return;
        }

        // [2] Check if exists
        System.out.printf("%n[2] Check if directory exists: %s%n", testDir);
        try {
            boolean exists = files.exists(testDir);
            System.out.printf("    Exists: %s%n", exists);
        } catch (Exception e) {
            System.err.println("    Check failed: " + e.getMessage());
        }

        // [3] Get directory info
        System.out.printf("%n[3] Get directory info: %s%n", testDir);
        try {
            EntryInfo info = files.getInfo(testDir);
            System.out.printf("    Name: %s, Type: %s, Size: %d%n", info.getName(), info.getType(), info.getSize());
        } catch (Exception e) {
            System.err.println("    Failed to get info: " + e.getMessage());
        }

        // [4] Create subdirectory and list parent directory
        System.out.printf("%n[4] Create subdirectory: %s%n", subDir);
        try {
            files.makeDir(subDir);
            listEntries(files, testDir);
        } catch (Exception e) {
            System.err.println("    Operation failed: " + e.getMessage());
        }

        // [5] Rename subdirectory
        System.out.printf("%n[5] Rename %s -> %s%n", subDir, renamedDir);
        try {
            EntryInfo renamed = files.rename(subDir, renamedDir);
            System.out.printf("    Renamed to: %s (%s)%n", renamed.getPath(), renamed.getType());
            listEntries(files, testDir);
        } catch (Exception e) {
            System.err.println("    Rename failed: " + e.getMessage());
        }

        // [6] Write text file
        String testFile = testDir + "/hello.txt";
        System.out.printf("%n[6] Write file: %s%n", testFile);
        try {
            WriteInfo writeInfo = files.writeText(testFile, "Hello from Java SDK! Hello World!\n");
            System.out.printf("    Write succeeded, path: %s, type: %s%n", writeInfo.getPath(), writeInfo.getType());
        } catch (Exception e) {
            System.err.println("    Write failed: " + e.getMessage());
        }

        // [7] Read text file
        System.out.printf("%n[7] Read file: %s%n", testFile);
        try {
            String content = files.readText(testFile);
            System.out.printf("    File content:%n%s", content);
        } catch (Exception e) {
            System.err.println("    Read failed: " + e.getMessage());
        }

        // [8] Write binary file
        String binFile = testDir + "/data.bin";
        System.out.printf("%n[8] Write binary file: %s%n", binFile);
        try {
            byte[] binaryData = new byte[]{0x00, 0x01, 0x02, 0x03, (byte) 0xFF};
            WriteInfo writeInfo = files.write(binFile, binaryData);
            System.out.printf("    Write succeeded, path: %s%n", writeInfo.getPath());
        } catch (Exception e) {
            System.err.println("    Write failed: " + e.getMessage());
        }

        // [9] Read binary file and verify
        System.out.printf("%n[9] Read binary file: %s%n", binFile);
        try {
            byte[] readBack = files.read(binFile);
            System.out.printf("    Read %d bytes, first byte: 0x%02X, last byte: 0x%02X%n",
                readBack.length, readBack[0], readBack[readBack.length - 1]);
        } catch (Exception e) {
            System.err.println("    Read failed: " + e.getMessage());
        }

        // [10] Write large text file for streaming read test
        String largeFile = testDir + "/large.log";
        System.out.printf("%n[10] Write large text file: %s%n", largeFile);
        int expectedLines = 100;
        try {
            StringBuilder sb = new StringBuilder();
            for (int i = 1; i <= expectedLines; i++) {
                sb.append(String.format("Line %04d: This is a test line for streaming read verification.%n", i));
            }
            WriteInfo writeInfo = files.writeText(largeFile, sb.toString());
            System.out.printf("    Write succeeded, path: %s, lines: %d, size: %d bytes%n",
                writeInfo.getPath(), expectedLines, sb.length());
        } catch (Exception e) {
            System.err.println("    Write failed: " + e.getMessage());
        }

        // [11] Read large file via stream, line by line (readTextStream)
        System.out.printf("%n[11] Read large file via stream: %s%n", largeFile);
        try (BufferedReader reader = files.readTextStream(largeFile)) {
            StringBuilder sb = new StringBuilder();
            String line;
            int lineNum = 0;
            while ((line = reader.readLine()) != null) {
                lineNum++;
                if (sb.length() > 0) {
                    sb.append("\n");
                }
                sb.append(line);
            }
            System.out.printf("    Total lines: %d%n", lineNum);
            System.out.printf("    File content:%n%s%n", sb);
        } catch (Exception e) {
            System.err.println("    Text stream read failed: " + e.getMessage());
        }

        // [12] Read large file via stream, chunk by chunk (readStream)
        System.out.printf("%n[12] Read large file via stream: %s%n", largeFile);
        try (InputStream stream = files.readStream(largeFile)) {
            ByteArrayOutputStream baos = new ByteArrayOutputStream();
            byte[] buffer = new byte[4096];
            int chunks = 0;
            int n;
            while ((n = stream.read(buffer)) != -1) {
                baos.write(buffer, 0, n);
                chunks++;
            }
            String content = new String(baos.toByteArray(), StandardCharsets.UTF_8);
            System.out.printf("    Streamed %d bytes in %d chunks (buffer=4096)%n", baos.size(), chunks);
            System.out.printf("    File content:%n%s%n", content);
        } catch (Exception e) {
            System.err.println("    Stream read failed: " + e.getMessage());
        }

        // [13] Overwrite existing file
        System.out.printf("%n[13] Overwrite: %s%n", testFile);
        try {
            files.writeText(testFile, "Overwritten content\n");
            String newContent = files.readText(testFile);
            System.out.printf("    Content after overwrite: %s", newContent);
        } catch (Exception e) {
            System.err.println("    Overwrite failed: " + e.getMessage());
        }

        // [14] List directory (verify files created)
        System.out.printf("%n[14] List directory contents: %s%n", testDir);
        listEntries(files, testDir);

        // [15] Delete directory
        System.out.printf("%n[15] Delete directory: %s%n", testDir);
        try {
            files.remove(testDir);
            System.out.println("    Directory deleted");
        } catch (Exception e) {
            System.err.println("    Delete failed: " + e.getMessage());
        }

        // [16] Verify deletion
        System.out.printf("%n[16] Verify deletion: %s%n", testDir);
        try {
            boolean exists = files.exists(testDir);
            System.out.printf("    Exists after deletion: %s%n", exists);
        } catch (Exception e) {
            System.err.println("    Verification failed: " + e.getMessage());
        }
    }

    // ======================== Directory watch demo ========================

    /**
     * Exercises files.watchDir: the changes of a directory are delivered to a
     * callback until the watch ends.
     */
    private static void demonstrateWatchDir(Filesystem files) {
        String dir = "/tmp/watch_" + System.nanoTime();
        try {
            files.makeDir(dir);
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
            return;
        }

        // [1] Watch the directory and its subdirectories.
        System.out.printf("%n[1] Watching %s recursively (Filesystem.watchDir)...%n", dir);
        // The events are collected so that they can be printed once each.
        BlockingQueue<WatchHandle.FilesystemEvent> events = new LinkedBlockingQueue<>();
        CountDownLatch exited = new CountDownLatch(1);
        AtomicReference<SandboxException> exitError = new AtomicReference<>();
        WatchHandle watch;
        try {
            watch = files.watchDir(dir, new Filesystem.WatchOptions()
                .recursive(true)
                // The limit on the watch. Leaving it unset applies the default of
                // 60s, like the official E2B SDK; 0 leaves it unbounded.
                .timeoutMs(30 * 1000L)
                .onEvent(events::add)
                // onExit is called once when the watch has ended.
                .onExit(error -> {
                    exitError.set(error);
                    exited.countDown();
                }));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
            return;
        }
        System.out.println("    Watch started");

        // [2] Change files: the events reach the callback as the changes happen.
        System.out.println("\n[2] Changing files in the watched directory...");
        try {
            files.writeText(dir + "/a.txt", "a");
            System.out.println("    create a.txt");
            files.makeDir(dir + "/sub");
            System.out.println("    create sub");
            files.writeText(dir + "/sub/b.txt", "b");
            System.out.println("    create sub/b.txt");
            files.writeText(dir + "/a.txt", "changed");
            System.out.println("    write a.txt");
            files.rename(dir + "/a.txt", dir + "/renamed.txt");
            System.out.println("    rename a.txt to renamed.txt");
            files.remove(dir + "/renamed.txt");
            System.out.println("    remove renamed.txt");
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
        }
        // Collect the events until none has arrived for 2s.
        Set<String> seen = collectEvents(events);
        System.out.printf("    %d different events received%n", seen.size());

        // [3] Stop the watch: onExit is then called once, without an error.
        System.out.println("\n[3] Stopping the watch (WatchHandle.stop)...");
        watch.stop();
        awaitWatchExit(exited, exitError);

        // [4] Remove the directory.
        System.out.println("\n[4] Removing the watched directory...");
        try {
            files.remove(dir);
            System.out.println("    Directory removed");
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
        }

        String dir2 = "/tmp/watch-flat_" + System.nanoTime();
        try {
            files.makeDir(dir2);
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
            return;
        }

        // [5] Without recursive, only the entries of the directory itself are
        // reported, not those of its subdirectories.
        System.out.printf("%n[5] Watching %s without recursion (expect no event for sub/nested.txt)...%n", dir2);
        BlockingQueue<WatchHandle.FilesystemEvent> events2 = new LinkedBlockingQueue<>();
        CountDownLatch exited2 = new CountDownLatch(1);
        AtomicReference<SandboxException> exitError2 = new AtomicReference<>();
        WatchHandle flat;
        try {
            flat = files.watchDir(dir2, new Filesystem.WatchOptions()
                .timeoutMs(30 * 1000L)
                .onEvent(events2::add)
                .onExit(error -> {
                    exitError2.set(error);
                    exited2.countDown();
                }));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
            return;
        }
        try {
            files.makeDir(dir2 + "/sub");
            files.writeText(dir2 + "/top.txt", "x");
            files.writeText(dir2 + "/sub/nested.txt", "x");
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
        }
        Set<String> seen2 = collectEvents(events2);
        int nested = 0;
        for (String event : seen2) {
            if (event.contains("nested.txt")) {
                nested++;
            }
        }
        System.out.printf("    %d different events received, %d of them for sub/nested.txt (expect 0)%n",
            seen2.size(), nested);
        flat.stop();
        awaitWatchExit(exited2, exitError2);

        // [6] A watch with a time limit ends by itself when the limit passes:
        // onExit is called with the timeout error, without stop being called.
        System.out.println("\n[6] Watching with a 3s limit and without calling stop (expect the watch to end on its limit)...");
        CountDownLatch exited3 = new CountDownLatch(1);
        AtomicReference<SandboxException> exitError3 = new AtomicReference<>();
        try {
            files.watchDir(dir2, new Filesystem.WatchOptions()
                .timeoutMs(3000)
                .onExit(error -> {
                    exitError3.set(error);
                    exited3.countDown();
                }));
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
            return;
        }
        try {
            files.writeText(dir2 + "/during.txt", "x");
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
        }
        long started = System.currentTimeMillis();
        try {
            if (!exited3.await(15, TimeUnit.SECONDS)) {
                System.out.println("    FAIL: the watch did not end within 15s");
            } else {
                long seconds = (System.currentTimeMillis() - started) / 1000;
                SandboxException error = exitError3.get();
                if (error != null && String.valueOf(error.getMessage()).contains("WatchOptions.timeoutMs")) {
                    System.out.printf("    The watch ended after %ds on its limit: %s%n", seconds, error.getMessage());
                } else {
                    System.out.printf("    FAIL: the watch ended after %ds with: %s%n", seconds, error);
                }
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        }

        // [7] requestTimeoutMs bounds only the wait for the watch to start.
        System.out.println("\n[7] Watching with requestTimeoutMs=1 (expect an error naming WatchOptions.requestTimeoutMs)...");
        try {
            WatchHandle startedWithinLimit = files.watchDir(dir2, new Filesystem.WatchOptions().requestTimeoutMs(1));
            // The step only probes the start: stop the watch that did start.
            startedWithinLimit.stop();
            System.out.println("    The watch started within 1ms, so the limit was not hit");
        } catch (Exception e) {
            if (String.valueOf(e.getMessage()).contains("WatchOptions.requestTimeoutMs")) {
                System.out.println("    The wait for the start was cut as expected: " + e.getMessage());
            } else {
                System.err.println("    Error: " + e.getMessage());
            }
        }

        try {
            files.remove(dir2);
        } catch (Exception e) {
            System.err.println("    Error: " + e.getMessage());
        }
    }

    /** Returns the different events received on the queue, printing each one
     * once, after none has arrived for 2s. */
    private static Set<String> collectEvents(BlockingQueue<WatchHandle.FilesystemEvent> events) {
        Set<String> seen = new LinkedHashSet<>();
        try {
            long idleDeadline = System.currentTimeMillis() + 2000;
            while (true) {
                WatchHandle.FilesystemEvent event =
                    events.poll(idleDeadline - System.currentTimeMillis(), TimeUnit.MILLISECONDS);
                if (event == null) {
                    break;
                }
                idleDeadline = System.currentTimeMillis() + 2000;
                if (seen.add(event.getType() + " " + event.getName())) {
                    System.out.printf("    event: %s %s%n", event.getType(), event.getName());
                }
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        }
        return seen;
    }

    /** Waits up to 15s for a stopped watch to report through onExit how it
     * ended, and prints the outcome. */
    private static void awaitWatchExit(CountDownLatch exited, AtomicReference<SandboxException> exitError) {
        try {
            if (!exited.await(15, TimeUnit.SECONDS)) {
                System.out.println("    The watch did not end within 15s");
            } else if (exitError.get() != null) {
                System.out.println("    The watch ended with an error: " + exitError.get().getMessage());
            } else {
                System.out.println("    The watch ended cleanly");
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        }
    }

    private static void listEntries(Filesystem files, String path) {
        try {
            List<EntryInfo> entries = files.listDir(path);
            System.out.printf("    Entries in %s: %d%n", path, entries.size());
            for (EntryInfo e : entries) {
                System.out.printf("      - %s %s (size: %d)%n", e.getType(), e.getName(), e.getSize());
            }
        } catch (Exception e) {
            System.err.println("    Failed to list directory: " + e.getMessage());
        }
    }
}
