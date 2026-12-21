package io.openkruise.agents.client.examples;

import com.google.gson.Gson;
import com.google.gson.annotations.SerializedName;
import com.google.gson.JsonElement;
import com.google.gson.JsonParser;
import io.openkruise.agents.client.e2b.ConnectionConfig;
import io.openkruise.agents.client.e2b.Sandbox;
import io.openkruise.agents.client.e2b.SandboxApi;
import io.openkruise.agents.client.e2b.Volume;
import io.openkruise.agents.client.e2b.VolumeApi;
import io.openkruise.agents.client.e2b.api.invoker.ApiException;
import io.openkruise.agents.client.e2b.api.models.NewSandbox;
import io.openkruise.agents.client.runtime.commands.CommandExitException;
import io.openkruise.agents.client.runtime.commands.CommandResult;

import java.io.FileInputStream;
import java.io.InputStream;
import java.security.KeyStore;
import java.security.cert.Certificate;
import java.security.cert.CertificateFactory;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.UUID;
import java.util.concurrent.TimeUnit;
import javax.net.ssl.SSLContext;
import javax.net.ssl.TrustManager;
import javax.net.ssl.TrustManagerFactory;
import javax.net.ssl.X509TrustManager;

import okhttp3.HttpUrl;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.Response;

/**
 * subPath mount example for the Java e2b SDK, the counterpart of
 * {@code examples/volume-subpath-example} of the Go SDK: it mounts a single
 * volume into one sandbox three times, the whole volume, its {@code data}
 * subPath and its {@code logs} subPath, each at its own mount path, and shows
 * that the subPath mounts are views into the same volume.
 *
 * <p>The request-level {@code volumeMounts} of the sandbox carry a name and a
 * path only; a subPath is an Agents CSI mount extension, passed as JSON under
 * the {@code e2b.agents.kruise.io/csi-volume-config} metadata key, with
 * {@code pvName} set to the volume ID. The server merges every subPath into the
 * volume's CSI path, so the {@code data} and {@code logs} mount paths are
 * directories of the very same volume that the {@code whole} mount path exposes
 * in full.
 *
 * <p>Environment variables (defaults in parentheses) so a prebuilt jar can be
 * pointed at any environment without recompiling:
 *
 * <ul>
 *   <li>{@code E2B_API_KEY} -> API key ({@code your-apiKey})
 *   <li>{@code E2B_DOMAIN} -> domain ({@code your.domain.com})
 *   <li>{@code E2B_TEMPLATE} -> template (optional; when unset a template whose
 *       ID contains {@code -csi-} is preferred, else the first one: a naming
 *       convention, not a check of CSI support, so set a template known to
 *       support CSI)
 *   <li>{@code E2B_VOLUME_STORAGE_CLASS}, {@code E2B_VOLUME_ACCESS_MODE},
 *       {@code E2B_VOLUME_SIZE}, {@code E2B_VOLUME_WAIT_SUCCESS_SECONDS} -> the
 *       {@code x-e2b-kruise-volume-*} storage headers of {@code create}; unset
 *       ones are omitted, so the volume is created from the StorageClass
 *       Agents marks as default (not the Kubernetes default class)
 *   <li>{@code E2B_VOLUME_KEEP} -> when set to a non-empty value, keep the
 *       created volume and sandbox instead of cleaning them up
 *   <li>{@code E2B_PROTOCOL} -> protocol ({@code PRIVATE}; {@code NATIVE} for subdomain routing)
 *   <li>{@code E2B_SCHEME} -> scheme ({@code https}; set {@code http} for a
 *       cluster served plain, which sends the API key unencrypted)
 *   <li>{@code SSL_CERT_FILE} -> CA bundle trusted for https (PEM)
 * </ul>
 */
public class SandboxVolumeSubPathExample {
    private static final String DEFAULT_API_KEY = "your-apiKey";
    private static final String DEFAULT_DOMAIN = "your.domain.com";

    /** Metadata key carrying the CSI mount extension of Agents
     *  ({@code agents.kruise.io/v1alpha1.AnnotationCSIVolumeConfig} of
     *  agents-api). */
    private static final String CSI_VOLUME_CONFIG_ANNOTATION = "e2b.agents.kruise.io/csi-volume-config";

    /** The three mount points of the same volume. Paths of our own, so they
     *  cannot collide with anything the template mounts by itself. */
    private static final String MOUNT_ROOT = "/mnt/e2b-subpath";
    private static final String MOUNT_WHOLE = MOUNT_ROOT + "/whole"; // the volume in full
    private static final String MOUNT_DATA = MOUNT_ROOT + "/data";  // subPath "data"
    private static final String MOUNT_LOGS = MOUNT_ROOT + "/logs";  // subPath "logs"

    /** Timeout of the sandbox, in seconds, like the Go example. */
    private static final int SANDBOX_TIMEOUT_SECONDS = 300;

    private static String protocol;
    private static String scheme;
    private static OkHttpClient trustedClient;

    /** An entry of the CSI mount extension; the field names are the JSON keys
     *  of {@code CSIMountConfig} in agents-api. A null field is left out of
     *  the JSON, so an unset subPath mounts the volume root. */
    private static final class CsiMount {
        @SerializedName("pvName") String pvName;
        @SerializedName("mountPath") String mountPath;
        @SerializedName("subPath") String subPath;

        CsiMount(String pvName, String mountPath, String subPath) {
            this.pvName = pvName;
            this.mountPath = mountPath;
            this.subPath = subPath;
        }
    }

    /** The exit code and stdout of a command run inside the sandbox. */
    private static final class Cmd {
        final int exit;
        final String stdout;

        Cmd(int exit, String stdout) {
            this.exit = exit;
            this.stdout = stdout == null ? "" : stdout;
        }
    }

    private static String envOr(String key, String fallback) {
        String v = System.getenv(key);
        return (v == null || v.isEmpty()) ? fallback : v;
    }

    private static boolean flag(String key) {
        String v = System.getenv(key);
        return v != null && !v.isEmpty();
    }

    public static void main(String[] args) {
        String err;
        try {
            initConnection();
            err = run(flag("E2B_VOLUME_KEEP"), storageHeaders());
        } catch (Exception e) {
            err = describe(e);
        }
        if (err != null) {
            System.err.println("Error: " + err);
            System.exit(1);
        }
    }

    // ------------------------------------------------------------------
    // Connection
    // ------------------------------------------------------------------

    /** Resolves the routing protocol, the scheme and, for https with a
     *  self-signed CA, the trusting HTTP client from the environment. */
    private static void initConnection() throws Exception {
        protocol = envOr("E2B_PROTOCOL", "PRIVATE").toUpperCase(Locale.ROOT);
        String certFile = System.getenv("SSL_CERT_FILE");
        boolean hasCert = certFile != null && !certFile.isEmpty();
        // https unless set otherwise, as the SDK defaults: the API key is not
        // sent in plain text to a cluster that was not asked for it. Lower-cased,
        // so E2B_SCHEME=HTTPS is the same as https for the URL and the CA below.
        scheme = envOr("E2B_SCHEME", "https").toLowerCase(Locale.ROOT);
        trustedClient = (hasCert && "https".equals(scheme)) ? trustingClient(certFile) : null;
    }

    private static ConnectionConfig.Builder newBuilder() {
        ConnectionConfig.Builder builder = new ConnectionConfig.Builder()
            .apiKey(envOr("E2B_API_KEY", DEFAULT_API_KEY))
            .domain(envOr("E2B_DOMAIN", DEFAULT_DOMAIN))
            .protocol(ConnectionConfig.Protocol.valueOf(protocol))
            .scheme(scheme);
        if (trustedClient != null) {
            builder.httpClient(trustedClient);
        }
        return builder;
    }

    /**
     * The VolumeApi of the example. The SDK uses a custom HTTP client as it
     * is, so with SSL_CERT_FILE set the budgets are applied on the example's
     * own client: requestTimeoutMs for the ordinary operations, plus for
     * create the PVC wait the server applies (a positive
     * E2B_VOLUME_WAIT_SUCCESS_SECONDS, else its default of 60s). Reads are not
     * limited on their own, since a create waits for the PVC and OkHttp's 10s
     * default read timeout would cut it short. Without a custom client the SDK
     * derives the budgets itself.
     */
    private static VolumeApi volumeApi(boolean forCreate) {
        ConnectionConfig.Builder builder = newBuilder();
        if (trustedClient != null) {
            long budget = Math.max(builder.build().getRequestTimeoutMs(), 0);
            if (forCreate && budget > 0) {
                budget += pvcWaitMillis();
            }
            // Beyond what OkHttp accepts as a call timeout: capped, so the
            // budget stays finite.
            if (budget < 0 || budget > Integer.MAX_VALUE) {
                budget = Integer.MAX_VALUE;
            }
            builder.httpClient(trustedClient.newBuilder()
                .readTimeout(0, TimeUnit.MILLISECONDS)
                .callTimeout(budget, TimeUnit.MILLISECONDS)
                .build());
        }
        return new VolumeApi(builder.build());
    }

    /** The PVC wait the server applies to create, in milliseconds, derived
     *  the way the server derives it: E2B_VOLUME_WAIT_SUCCESS_SECONDS as a
     *  64-bit integer of seconds times a second, a positive result as given,
     *  anything else (unset, empty, not positive) the server default of 60s. A
     *  value the server rejects with 400 is not waited for. The counterpart
     *  of VolumeApi.waitNanos, which covers the client the SDK builds: the two
     *  derivations stay in sync. */
    private static long pvcWaitMillis() {
        String value = System.getenv("E2B_VOLUME_WAIT_SUCCESS_SECONDS");
        String trimmed = value == null ? "" : value.trim();
        if (trimmed.isEmpty()) {
            return TimeUnit.SECONDS.toMillis(60);
        }
        long seconds;
        try {
            seconds = Long.parseLong(trimmed);
        } catch (NumberFormatException e) {
            // The server rejects it with 400 and does not wait.
            return 0;
        }
        long nanos = seconds * 1_000_000_000L;
        return nanos > 0 ? TimeUnit.NANOSECONDS.toMillis(nanos) : TimeUnit.SECONDS.toMillis(60);
    }

    /** Turns the storage environment variables into the per-call headers of
     *  {@code create}. Only the variables that are set are sent; with none
     *  set, {@code create} relies on the StorageClass Agents marks as default
     *  and its annotations. */
    private static Map<String, String> storageHeaders() {
        Map<String, String> headers = new HashMap<>();
        putIfSet(headers, "x-e2b-kruise-volume-storage-class", System.getenv("E2B_VOLUME_STORAGE_CLASS"));
        putIfSet(headers, "x-e2b-kruise-volume-access-mode", System.getenv("E2B_VOLUME_ACCESS_MODE"));
        putIfSet(headers, "x-e2b-kruise-volume-size", System.getenv("E2B_VOLUME_SIZE"));
        putIfSet(headers, "x-e2b-kruise-volume-wait-success-seconds", System.getenv("E2B_VOLUME_WAIT_SUCCESS_SECONDS"));
        return headers;
    }

    private static void putIfSet(Map<String, String> headers, String name, String value) {
        if (value != null && !value.isEmpty()) {
            headers.put(name, value);
        }
    }

    // ------------------------------------------------------------------
    // The example
    // ------------------------------------------------------------------

    /** Runs the example and returns the first failed check, or null. The
     *  cleanup runs before the process exits with a non-zero status, and a
     *  failed cleanup is reported as an error as well, so a leaked volume
     *  does not exit 0 either. */
    private static String run(boolean keep, Map<String, String> storageHeaders) {
        ConnectionConfig config = newBuilder().build();
        SandboxApi sandboxApi = new SandboxApi(config);
        VolumeApi volApi = volumeApi(false);
        VolumeApi createApi = volumeApi(true);
        String[] volumeId = new String[1];
        Sandbox[] sandbox = new Sandbox[1];

        System.out.println("========== E2B Volume subPath Java SDK Example ==========");
        System.out.printf("Config: domain=%s, template=%s, storage headers=%d%n",
            config.getDomain(), envOr("E2B_TEMPLATE", "(auto)"), storageHeaders.size());

        String err;
        try {
            err = steps(config, sandboxApi, volApi, createApi, volumeId, sandbox, storageHeaders);
        } catch (Exception e) {
            err = describe(e);
        }
        if (!keep) {
            System.out.println("\n--- Cleaning up ---");
            String cleanupErr = cleanup(volApi, sandboxApi, volumeId[0], sandbox[0]);
            if (cleanupErr != null) {
                err = (err == null) ? cleanupErr : err + "; " + cleanupErr;
            }
        }
        // The local handle is released whether or not the remote resources
        // are kept: E2B_VOLUME_KEEP affects the remote resources only.
        if (sandbox[0] != null) {
            sandbox[0].close();
        }
        if (err == null) {
            System.out.println("\n========== Example completed ==========");
        }
        return err;
    }

    private static String steps(ConnectionConfig config, SandboxApi sandboxApi, VolumeApi volApi, VolumeApi createApi,
        String[] volumeId, Sandbox[] sandbox, Map<String, String> storageHeaders) throws Exception {
        String template = System.getenv("E2B_TEMPLATE");
        try {
            if (template == null || template.isEmpty()) {
                System.out.println("\n--- No E2B_TEMPLATE set, picking a template ---");
                template = pickTemplate(config, "");
                if (template == null) {
                    return "no template available for this API key";
                }
                System.out.println("    Using template " + template);
            }

            // ========== 1. Create the volume ==========
            // A per-run name: a later run could otherwise get the volume a
            // previous E2B_VOLUME_KEEP run left behind.
            String volumeName = "java-sdk-subpath-example-" + UUID.randomUUID();
            System.out.println("\n--- Creating volume: " + volumeName + " ---");
            Volume vol = createApi.create(volumeName, storageHeaders.isEmpty() ? null : storageHeaders);
            volumeId[0] = vol.getVolumeID();
            System.out.printf("Created volume: id=%s, name=%s%n", vol.getVolumeID(), vol.getName());

            // ========== 2. Describe the three mounts of the same volume ==========
            // Every entry names the same pvName (the volume ID); only mountPath
            // and subPath differ. An empty subPath mounts the volume root.
            List<CsiMount> csiMounts = Arrays.asList(
                new CsiMount(vol.getVolumeID(), MOUNT_WHOLE, null),
                new CsiMount(vol.getVolumeID(), MOUNT_DATA, "data"),
                new CsiMount(vol.getVolumeID(), MOUNT_LOGS, "logs"));
            String rawMounts = new Gson().toJson(csiMounts);

            // ========== 3. Create the sandbox with the mounts ==========
            System.out.printf("%n--- Creating sandbox with the volume mounted at %s, %s (subPath data) and %s (subPath logs) ---%n",
                MOUNT_WHOLE, MOUNT_DATA, MOUNT_LOGS);
            Sandbox sb;
            try {
                sb = createSandboxWithSubPaths(sandboxApi, template, rawMounts);
            } catch (ApiException e) {
                printCreateSandboxError(e);
                // Only a template the server rejected is retried with another
                // one: any other failure may have created the sandbox already
                // (a response not read), and a retry would leak it. Volume
                // mounts need a CSI-enabled template, hence the preference
                // for "-csi-".
                if (!templateRejected(e)) {
                    throw e;
                }
                String picked = pickTemplate(config, template);
                if (picked == null) {
                    return "no alternative template available for the sandbox";
                }
                System.out.println("    Retrying with template " + picked);
                template = picked;
                sb = createSandboxWithSubPaths(sandboxApi, template, rawMounts);
            }
            sandbox[0] = sb;
            System.out.println("Created sandbox: " + sb.getSandboxID() + " (template " + template + ")");

            // ========== 4. Inspect the mounts ==========
            // Each mount point is a symlink into the CSI mount root. The target
            // ends in md5(mount path), so the three mounts have three different
            // targets; which volume they expose is shown by the file checks.
            System.out.println("\n[1] Mount points inside the sandbox");
            Cmd ls = runInSandbox(sb, "ls -la " + MOUNT_ROOT);
            if (ls.exit != 0) {
                return "listing " + MOUNT_ROOT + ": exit=" + ls.exit;
            }
            for (String name : new String[]{"whole", "data", "logs"}) {
                if (!ls.stdout.contains(name + " -> ")) {
                    return MOUNT_ROOT + "/" + name + " is not a mounted symlink; ls output:\n" + ls.stdout;
                }
            }

            // ========== 5. Write through the subPath mounts ==========
            System.out.println("\n[2] Writing a file through each subPath mount");
            Cmd written = runInSandbox(sb, "echo 'hello from data' > " + MOUNT_DATA + "/hello.txt"
                + " && echo 'line from logs' > " + MOUNT_LOGS + "/app.log && echo written");
            if (written.exit != 0) {
                return "writing through the subPath mounts: exit=" + written.exit;
            }

            // ========== 6. Read everything back through the whole-volume mount ==========
            // Both files must show up below the whole-volume mount, inside the
            // "data" and "logs" directories: the subPath mounts are the same
            // volume. The mount point is a symlink, so find gets -H to follow
            // it; without that it would list nothing. find runs without a pipe
            // so its exit status is the one checked (a trailing sort would hide
            // a traversal error). The subPath directories did not exist
            // beforehand: the storage driver creates them on demand.
            System.out.println("\n[3] Listing the whole volume through " + MOUNT_WHOLE
                + " (expects data/hello.txt and logs/app.log)");
            Cmd found = runInSandbox(sb, "find -H " + MOUNT_WHOLE + " -type f");
            if (found.exit != 0) {
                return "listing the whole volume: exit=" + found.exit;
            }
            for (String rel : new String[]{"data/hello.txt", "logs/app.log"}) {
                if (!found.stdout.contains(MOUNT_WHOLE + "/" + rel)) {
                    return rel + " is not visible through the whole-volume mount; find output:\n" + found.stdout;
                }
            }

            // Each file is read back through the whole-volume mount and its
            // content compared as is, including the trailing newline echo
            // writes, so extra whitespace or a missing newline counts as a
            // difference; a listing alone cannot stand in for the data.
            String[][] files = {{"data/hello.txt", "hello from data\n"}, {"logs/app.log", "line from logs\n"}};
            for (String[] f : files) {
                System.out.println("\n[4] Reading " + f[0] + " through " + MOUNT_WHOLE);
                Cmd read = runInSandbox(sb, "cat " + MOUNT_WHOLE + "/" + f[0]);
                if (read.exit != 0) {
                    return "reading " + f[0] + " through the whole-volume mount: exit=" + read.exit;
                }
                if (!f[1].equals(read.stdout)) {
                    return f[0] + " reads " + quote(read.stdout) + " through the whole-volume mount, want " + quote(f[1]);
                }
            }
            return null;
        } catch (Exception e) {
            return describe(e);
        }
    }

    /** Kills the sandbox and destroys the volume of the run. Both are
     *  attempted even after a failure; the failures are joined into one
     *  message, or null when everything was released. The local sandbox
     *  handle is closed by the caller. */
    private static String cleanup(VolumeApi volApi, SandboxApi sandboxApi, String volumeId, Sandbox sandbox) {
        List<String> failures = new ArrayList<>();
        if (sandbox != null) {
            String sandboxId = sandbox.getSandboxID();
            try {
                boolean killed = sandboxApi.kill(sandboxId);
                System.out.printf("Sandbox %s killed: %b%n", sandboxId, killed);
            } catch (Exception e) {
                System.out.println("Sandbox " + sandboxId + " kill error: " + describe(e));
                failures.add("cleanup: killing sandbox " + sandboxId + ": " + describe(e));
            }
        }
        if (volumeId != null) {
            try {
                boolean destroyed = volApi.destroy(volumeId);
                System.out.printf("Volume %s destroyed: %b%n", volumeId, destroyed);
            } catch (Exception e) {
                System.out.println("Volume " + volumeId + " destroy error: " + describe(e));
                failures.add("cleanup: destroying volume " + volumeId + ": " + describe(e));
            }
        }
        return failures.isEmpty() ? null : String.join("; ", failures);
    }

    /** Creates a sandbox from template carrying the CSI mount metadata. */
    private static Sandbox createSandboxWithSubPaths(SandboxApi sandboxApi, String template, String rawMounts)
        throws ApiException {
        NewSandbox body = new NewSandbox().templateID(template).timeout(SANDBOX_TIMEOUT_SECONDS)
            .putMetadataItem(CSI_VOLUME_CONFIG_ANNOTATION, rawMounts);
        return sandboxApi.create(body);
    }

    /** Prints the create failure and, when available, the response body (the
     *  generated client only exposes it through the error). */
    private static void printCreateSandboxError(ApiException e) {
        System.out.println("Failed to create sandbox: " + describe(e));
    }

    /** Whether the server rejected the template itself ("Template or
     *  Checkpoint not found", 400): the one failure after which no sandbox
     *  exists, so a retry with another template cannot leave one behind. */
    private static boolean templateRejected(ApiException e) {
        return e.getCode() == 400
            && String.valueOf(e.getResponseBody()).contains("Template or Checkpoint not found");
    }

    /** Returns a template the API key may use, preferring one whose ID
     *  contains "-csi-" (a naming convention, not a check of CSI support) and
     *  skipping exclude, the template that just failed. It returns null when
     *  none is available. */
    private static String pickTemplate(ConnectionConfig config, String exclude) {
        Templates templates = listTemplates(config);
        if (templates.failure != null) {
            System.out.println("    Error listing templates: " + templates.failure);
            return null;
        }
        if (templates.ids.isEmpty()) {
            System.out.println("    No template available for this API key");
            return null;
        }
        List<String> ids = templates.ids;
        System.out.println("    Templates available: " + ids.size());
        for (String id : ids) {
            if (!id.equals(exclude) && id.contains("-csi-")) {
                return id;
            }
        }
        for (String id : ids) {
            if (!id.equals(exclude)) {
                return id;
            }
        }
        return null;
    }

    /** The templates of the cluster, or the failure that kept them from being
     *  read, so that a failed request or an undecodable body is not mistaken
     *  for an empty list. */
    private static final class Templates {
        final List<String> ids = new ArrayList<>();
        String failure;
    }

    /**
     * Lists the templates like the Go example: a plain GET /templates reading
     * only the templateID of each entry. The generated model is not used: the
     * Agents server returns {@code createdBy: null} and cannot be decoded by
     * it. The listing is bounded so an unresponsive endpoint cannot hang the
     * example.
     */
    private static Templates listTemplates(ConnectionConfig config) {
        Templates result = new Templates();
        try {
            HttpUrl base = HttpUrl.parse(config.getAPIURL());
            Request request = new Request.Builder()
                .url(base.newBuilder().addPathSegment("templates").build())
                .header("X-API-Key", config.getApiKey())
                .build();
            // Redirects are not followed: the API key stays with this origin.
            OkHttpClient.Builder client = (trustedClient != null
                ? trustedClient.newBuilder() : new OkHttpClient.Builder().followRedirects(false));
            try (Response response = client.callTimeout(30, TimeUnit.SECONDS).build().newCall(request).execute()) {
                if (!response.isSuccessful()) {
                    result.failure = "HTTP " + response.code();
                    return result;
                }
                JsonElement element = JsonParser.parseString(response.body().string());
                if (!element.isJsonArray()) {
                    result.failure = "unexpected body: " + element;
                    return result;
                }
                for (JsonElement item : element.getAsJsonArray()) {
                    JsonElement id = item.isJsonObject() ? item.getAsJsonObject().get("templateID") : null;
                    if (id != null && id.isJsonPrimitive()) {
                        result.ids.add(id.getAsString());
                    }
                }
            }
        } catch (Exception e) {
            result.failure = e.toString();
        }
        return result;
    }

    /** Runs a command inside the sandbox, prints its output and returns its
     *  exit code with stdout. A command that could not be run at all throws;
     *  a non-zero exit is reported through the exit code, so the caller
     *  decides whether it is the expected outcome. */
    private static Cmd runInSandbox(Sandbox sb, String cmd) throws Exception {
        try {
            CommandResult res = sb.commands.run(cmd);
            printCommandOutput(res.getExitCode(), res.getStdout(), res.getStderr());
            return new Cmd(res.getExitCode(), res.getStdout());
        } catch (CommandExitException e) {
            // The official throw-on-non-zero contract: the result rides on the
            // exception.
            printCommandOutput(e.getExitCode(), e.getStdout(), e.getStderr());
            return new Cmd(e.getExitCode(), e.getStdout());
        }
    }

    /** Prints the exit status and the streams of a command; a stdout without
     *  trailing newline gets one, so the next line starts cleanly. */
    private static void printCommandOutput(int code, String stdout, String stderr) {
        System.out.print("    Exit: " + code + ", Stdout: " + (stdout == null ? "" : stdout));
        if (stdout == null || !stdout.endsWith("\n")) {
            System.out.println();
        }
        if (stderr != null && !stderr.isEmpty()) {
            System.out.print("    Stderr: " + stderr);
            if (!stderr.endsWith("\n")) {
                System.out.println();
            }
        }
    }

    /** The message of an exception on one line: the generated ApiException
     *  appends the response details to getMessage() on further lines, so the
     *  response body is appended explicitly when there is one. */
    private static String describe(Exception e) {
        if (!(e instanceof ApiException)) {
            return String.valueOf(e);
        }
        ApiException apiErr = (ApiException) e;
        String first = firstLine(apiErr.getMessage());
        String body = apiErr.getResponseBody();
        if (body == null || body.trim().isEmpty()) {
            return first;
        }
        return first + " (response body: " + body.trim() + ")";
    }

    private static String firstLine(String message) {
        if (message == null) {
            return "";
        }
        String first = message.split("\\R", 2)[0];
        return first.startsWith("Message: ") ? first.substring("Message: ".length()) : first;
    }

    private static String quote(String s) {
        return "\"" + s + "\"";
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
            .followRedirects(false)
            .sslSocketFactory(sslContext.getSocketFactory(), trustManager)
            .build();
    }
}
