package io.openkruise.agents.client.examples;

import io.openkruise.agents.client.e2b.ConnectionConfig;
import io.openkruise.agents.client.e2b.Sandbox;
import io.openkruise.agents.client.e2b.SandboxApi;
import io.openkruise.agents.client.runtime.codeinterpreter.CodeInterpreter;
import io.openkruise.agents.client.runtime.codeinterpreter.Context;
import io.openkruise.agents.client.runtime.codeinterpreter.Execution;
import io.openkruise.agents.client.runtime.codeinterpreter.RunCodeLanguage;
import io.openkruise.agents.client.runtime.codeinterpreter.RunCodeOptions;
import okhttp3.OkHttpClient;

import java.io.FileInputStream;
import java.io.InputStream;
import java.security.KeyStore;
import java.security.cert.Certificate;
import java.security.cert.CertificateFactory;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.TimeUnit;
import javax.net.ssl.SSLContext;
import javax.net.ssl.TrustManager;
import javax.net.ssl.TrustManagerFactory;
import javax.net.ssl.X509TrustManager;

/**
 * E2B Sandbox Code Interpreter Example
 * Demonstrates basic code execution with Python and JavaScript.
 *
 * <p>Environment variables (defaults in parentheses), like the other demos:
 * <ul>
 *   <li>{@code E2B_TEMPLATE}  -> template ({@code code-interpreter})
 *   <li>{@code E2B_PROTOCOL}  -> protocol ({@code PRIVATE}; {@code NATIVE} for subdomain routing)
 *   <li>{@code E2B_SCHEME}    -> scheme (derived: {@code https} when SSL_CERT_FILE is set, else {@code http})
 *   <li>{@code SSL_CERT_FILE} -> CA bundle trusted for https (PEM)
 * </ul>
 * {@code E2B_API_KEY} and {@code E2B_DOMAIN} are read by
 * {@link ConnectionConfig.Builder} defaults.
 */
public class SandboxCodeInterpreterExample {
    private static final String DEFAULT_TEMPLATE = "code-interpreter";

    /** Longer than the SDK defaults: code execution and context operations
     *  can take a while on a cold runtime. */
    private static final long CONNECT_TIMEOUT_SECONDS = 30;
    private static final long READ_TIMEOUT_SECONDS = 120;

    private static String envOr(String key, String fallback) {
        String v = System.getenv(key);
        return (v == null || v.isEmpty()) ? fallback : v;
    }

    public static void main(String[] args) {
        System.out.println("========== E2B Sandbox Code Interpreter Example ==========\n");

        ConnectionConfig config = buildConfig();

        SandboxApi api = new SandboxApi(config);
        String sandboxId = null;

        try {
            Sandbox sandbox = api.create(envOr("E2B_TEMPLATE", DEFAULT_TEMPLATE));
            sandboxId = sandbox.getSandboxID();
            System.out.printf("✓ Sandbox created: %s%n%n", sandboxId);

            CodeInterpreter interpreter = sandbox.codeInterpreter;

            // Python example
            System.out.println("--- Python Execution ---");
            String pythonCode = "print('Hello from Python!')\nresult = 2 + 3\nprint(f'Result: {result}')";
            Execution pythonResult = interpreter.runCode(pythonCode);

            System.out.printf("Code: %s%n", pythonCode.replace("\n", "\\n"));
            System.out.printf("Output:%n");
            for (String line : pythonResult.getLogs().getStdout()) {
                System.out.printf("  %s%n", line);
            }
            System.out.printf("Execution count: %d%n%n", pythonResult.getExecutionCount());

            // JavaScript example
            System.out.println("--- JavaScript Execution ---");
            String jsCode
                = "console.log('Hello from JavaScript!');\nconst result = 5 * 7;\nconsole.log(`Result: ${result}`);";
            Execution jsResult = interpreter.runCode(jsCode, RunCodeLanguage.JAVASCRIPT.getValue());

            System.out.printf("Code: %s%n", jsCode.replace("\n", "\\n"));
            System.out.printf("Output:%n");
            for (String line : jsResult.getLogs().getStdout()) {
                System.out.printf("  %s%n", line);
            }
            System.out.printf("Execution count: %d%n", jsResult.getExecutionCount());

            // Python with options example
            System.out.println("\n--- Python with Options ---");
            Map<String, String> envVars = new HashMap<>();
            envVars.put("MY_VAR", "Hello from env!");
            
            RunCodeOptions opts = new RunCodeOptions()
                .setEnvVars(envVars)
                .setTimeoutMs(10000L)
                .setOnStdout(event -> System.out.print("[REALTIME] " + event.getText()))
                .setOnStderr(event -> System.err.print("[ERROR] " + event.getText()));
            
            String codeWithEnv = "import os\nprint('ENV:', os.environ.get('MY_VAR'))";
            Execution envResult = interpreter.runCode(codeWithEnv, RunCodeLanguage.PYTHON.getValue(), opts);
            
            System.out.printf("%nFinal execution count: %d%n", envResult.getExecutionCount());

            // Context API example
            System.out.println("\n--- Context API Example ---");
            Context ctx = interpreter.createCodeContext("/tmp", RunCodeLanguage.PYTHON.getValue());
            System.out.printf("✓ Context created: %s%n", ctx);
            
            // List all contexts
            List<Context> contexts = interpreter.listCodeContexts();
            System.out.printf("✓ Active contexts: %d%n", contexts.size());
            for (Context c : contexts) {
                System.out.printf("  - %s%n", c);
            }
            
            RunCodeOptions ctxOpts = new RunCodeOptions()
                .setContextId(ctx.getId())
                .setOnStdout(event -> System.out.print("[CTX] " + event.getText()));
            
            String ctxCode = "import os\nprint('CWD:', os.getcwd())";
            interpreter.runCode(ctxCode, RunCodeLanguage.PYTHON.getValue(), ctxOpts);
            
            interpreter.removeCodeContext(ctx.getId());
            System.out.printf("✓ Context removed: %s%n", ctx.getId());

            System.out.println("\n========== Example Completed Successfully ==========");

        } catch (Exception e) {
            System.err.println("✗ Error: " + e.getMessage());
            e.printStackTrace();
        } finally {
            if (sandboxId != null) {
                try {
                    api.kill(sandboxId);
                    System.out.println("✓ Sandbox cleaned up: " + sandboxId);
                } catch (Exception e) {
                    System.err.println("✗ Cleanup failed: " + e.getMessage());
                }
            }
        }
    }

    /** Builds the connection config the same way as the other demos: private
     *  path-gateway routing by default, scheme derived from SSL_CERT_FILE
     *  presence, custom trust store for self-signed CAs. The HTTP client keeps
     *  this example's longer timeouts. */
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

        System.out.printf("Config: template=%s, protocol=%s, scheme=%s%n%n",
            template, protocol, scheme);

        OkHttpClient.Builder clientBuilder = new OkHttpClient.Builder()
            .connectTimeout(CONNECT_TIMEOUT_SECONDS, TimeUnit.SECONDS)
            .readTimeout(READ_TIMEOUT_SECONDS, TimeUnit.SECONDS);

        // Trust the CA bundle from SSL_CERT_FILE (self-signed environments).
        if (certFile != null && !certFile.isEmpty() && "https".equals(scheme)) {
            try {
                applyTrust(clientBuilder, certFile);
            } catch (Exception e) {
                throw new IllegalStateException("Failed to load SSL_CERT_FILE " + certFile, e);
            }
        }

        // Reads E2B_API_KEY and E2B_DOMAIN from environment variables.
        return new ConnectionConfig.Builder()
            .protocol(ConnectionConfig.Protocol.valueOf(protocol.toUpperCase()))
            .scheme(scheme)
            .httpClient(clientBuilder.build())
            .build();
    }

    /** Makes the client trust only the PEM CA bundle at the given path,
     *  replacing the platform default trust store (self-signed
     *  environments). */
    private static void applyTrust(OkHttpClient.Builder clientBuilder, String certFile) throws Exception {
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
        clientBuilder.sslSocketFactory(sslContext.getSocketFactory(), trustManager);
    }
}
