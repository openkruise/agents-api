package io.openkruise.agents.client.examples;

import com.google.gson.JsonElement;
import com.google.gson.JsonParser;
import io.openkruise.agents.client.e2b.ConnectionConfig;
import io.openkruise.agents.client.e2b.Sandbox;
import io.openkruise.agents.client.e2b.SandboxApi;
import io.openkruise.agents.client.e2b.Volume;
import io.openkruise.agents.client.e2b.VolumeAndToken;
import io.openkruise.agents.client.e2b.VolumeApi;
import io.openkruise.agents.client.e2b.VolumeAuthenticationException;
import io.openkruise.agents.client.e2b.VolumeException;
import io.openkruise.agents.client.e2b.VolumeInfo;
import io.openkruise.agents.client.e2b.VolumeNotFoundException;
import io.openkruise.agents.client.e2b.api.invoker.ApiException;
import io.openkruise.agents.client.e2b.api.models.NewSandbox;
import io.openkruise.agents.client.e2b.api.models.SandboxVolumeMount;
import io.openkruise.agents.client.runtime.commands.CommandExitException;
import io.openkruise.agents.client.runtime.commands.CommandResult;

import java.io.FileInputStream;
import java.io.InputStream;
import java.security.KeyStore;
import java.security.cert.Certificate;
import java.security.cert.CertificateFactory;
import java.util.ArrayList;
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
 * Volume control plane and mount example for the Java e2b SDK, the
 * counterpart of {@code examples/volume-example} of the Go SDK: list the
 * volumes, exercise the typed errors of the control plane, create two
 * volumes, mount both into one sandbox and check that each mount is its own
 * volume, reconnect by ID and destroy them.
 *
 * <p>The request-level {@code volumeMounts} of the sandbox carry a name and a
 * path only; the files of a volume are read and written from inside the
 * sandbox, since the Agents server does not serve the volume content API.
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
 *       created volumes and sandbox instead of cleaning them up
 *   <li>{@code E2B_VOLUME_CHECK_AUTH} -> when set to a non-empty value, also
 *       check that an invalid API key is rejected with 401; a cluster with API
 *       key authentication disabled handles it as an anonymous user instead
 *   <li>{@code E2B_PROTOCOL} -> protocol ({@code PRIVATE}; {@code NATIVE} for subdomain routing)
 *   <li>{@code E2B_SCHEME} -> scheme ({@code https}; set {@code http} for a
 *       cluster served plain, which sends the API key unencrypted)
 *   <li>{@code SSL_CERT_FILE} -> CA bundle trusted for https (PEM)
 * </ul>
 */
public class SandboxVolumeExample {
    private static final String DEFAULT_API_KEY = "your-apiKey";
    private static final String DEFAULT_DOMAIN = "your.domain.com";

    /** Where the volume is mounted inside the sandbox. A path of our own, so
     *  it cannot collide with anything the template mounts by itself. */
    private static final String MOUNT_PATH = "/mnt/e2b-volume";

    /** Mounts a second volume next to the first one, to show that each mount
     *  is isolated to its own volume. */
    private static final String MOUNT_PATH_B = MOUNT_PATH + "-b";

    /** Where the CSI driver exposes the volume mounts inside the sandbox:
     *  each mount path is a symlink into this directory. */
    private static final String CSI_MOUNT_ROOT = "/run/csi/mount-root/";

    /** Timeout of the sandbox, in seconds, like the Go example. */
    private static final int SANDBOX_TIMEOUT_SECONDS = 300;

    private static String protocol;
    private static String scheme;
    private static OkHttpClient trustedClient;

    /** Everything the cleanup at the end has to release. */
    private static final class Resources {
        Volume volume;
        Volume volumeB;
        Sandbox sandbox;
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
            err = run(flag("E2B_VOLUME_KEEP"), flag("E2B_VOLUME_CHECK_AUTH"), storageHeaders());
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
    private static String run(boolean keep, boolean checkAuth, Map<String, String> storageHeaders) {
        ConnectionConfig config = newBuilder().build();
        SandboxApi sandboxApi = new SandboxApi(config);
        VolumeApi volApi = volumeApi(false);
        VolumeApi createApi = volumeApi(true);
        Resources res = new Resources();

        System.out.println("========== E2B Volume Java SDK Example ==========");
        System.out.printf("Config: domain=%s, template=%s, storage headers=%d%n",
            config.getDomain(), envOr("E2B_TEMPLATE", "(auto)"), storageHeaders.size());

        String err;
        try {
            err = steps(config, sandboxApi, volApi, createApi, res, checkAuth, storageHeaders);
        } catch (Exception e) {
            err = describe(e);
        }
        if (!keep) {
            System.out.println("\n--- Cleaning up ---");
            String cleanupErr = cleanup(volApi, sandboxApi, res);
            if (cleanupErr != null) {
                err = (err == null) ? cleanupErr : err + "; " + cleanupErr;
            }
        }
        // The local handle is released whether or not the remote resources
        // are kept: E2B_VOLUME_KEEP affects the remote resources only.
        if (res.sandbox != null) {
            res.sandbox.close();
        }
        if (err == null) {
            System.out.println("\n========== Example completed ==========");
        }
        return err;
    }

    private static String steps(ConnectionConfig config, SandboxApi sandboxApi, VolumeApi volApi, VolumeApi createApi,
        Resources res, boolean checkAuth, Map<String, String> storageHeaders) throws Exception {
        String template = System.getenv("E2B_TEMPLATE");
        String volumeName = "java-sdk-example-" + UUID.randomUUID();
        String err;
        try {
            if (template == null || template.isEmpty()) {
                System.out.println("\n--- No E2B_TEMPLATE set, picking a template ---");
                template = pickTemplate(config, "");
                if (template == null) {
                    return "no template available for this API key";
                }
                System.out.println("    Using template " + template);
            }

            // ========== 1. Volume control plane ==========
            System.out.println("\n--- Listing existing volumes ---");
            List<VolumeInfo> volumes = volApi.list();
            System.out.println("Total volumes: " + volumes.size());
            for (VolumeInfo v : volumes) {
                System.out.println("  - ID: " + v.getVolumeID() + ", Name: " + v.getName());
            }

            // Error mapping on the control plane: a missing volume is a
            // VolumeNotFoundException, and with E2B_VOLUME_CHECK_AUTH a wrong
            // API key a VolumeAuthenticationException (HTTP 401).
            System.out.println("\n--- Control plane error mapping ---");
            err = demonstrateControlPlaneErrors(volApi, checkAuth);
            if (err != null) {
                return err;
            }

            System.out.println("\n--- Creating volume: " + volumeName + " ---");
            res.volume = createApi.create(volumeName, storageHeaders.isEmpty() ? null : storageHeaders);
            System.out.printf("Created volume: id=%s, name=%s, domain=%s%n",
                res.volume.getVolumeID(), res.volume.getName(), quote(res.volume.getDomain()));

            // VolumeApi.getInfo returns the VolumeAndToken (id + name + token +
            // domain) that VolumeApi.connect resolves through the same
            // GET /volumes/{id} call.
            VolumeAndToken info = volApi.getInfo(res.volume.getVolumeID());
            if (!res.volume.getVolumeID().equals(info.getVolumeID())
                || !res.volume.getName().equals(info.getName())) {
                return "getInfo returned id=" + info.getVolumeID() + " name=" + info.getName()
                    + ", want id=" + res.volume.getVolumeID() + " name=" + res.volume.getName();
            }
            // The token is a credential: print only whether it is present.
            System.out.printf("GetInfo: id=%s, name=%s, token-present=%b, domain=%s%n",
                info.getVolumeID(), info.getName(), info.getToken() != null && !info.getToken().isEmpty(),
                quote(info.getDomain()));

            // A Volume can be rebuilt locally from persisted id/name/token/domain
            // without a control plane call; only the handle is shown.
            Volume local = new Volume(res.volume.getVolumeID(), res.volume.getName(),
                res.volume.getToken(), res.volume.getDomain(), config);
            System.out.println("Locally built volume: id=" + local.getVolumeID() + ", name=" + local.getName());

            // A second volume, mounted next to the first one, shows that each
            // mount is isolated to its own volume.
            System.out.println("\n--- Creating second volume: " + volumeName + "-b ---");
            res.volumeB = createApi.create(volumeName + "-b", storageHeaders.isEmpty() ? null : storageHeaders);
            System.out.printf("Created volume: id=%s, name=%s%n", res.volumeB.getVolumeID(), res.volumeB.getName());

            // ========== 2. Mount the volume into a sandbox ==========
            System.out.println("\n--- Mounting the volumes into a sandbox ---");
            Sandbox sb;
            try {
                sb = createSandboxWithVolume(sandboxApi, template, res.volume, res.volumeB);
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
                sb = createSandboxWithVolume(sandboxApi, template, res.volume, res.volumeB);
            }
            res.sandbox = sb;
            System.out.printf("Created sandbox: %s (template %s, volumes mounted at %s and %s)%n",
                sb.getSandboxID(), template, MOUNT_PATH, MOUNT_PATH_B);

            // ========== 3. Check the mounts ==========
            // Both mount points must be the requested volume mounts, not plain
            // writable directories: the isolation check below would pass on
            // those as well. The symlink and its target are asserted, which
            // tells a mount of the Agents CSI layout from a plain directory; it
            // does not prove the target is currently mounted. The two-way marker
            // check therefore verifies the file isolation between the two paths,
            // not the identity of the volumes.
            err = checkMounts(sb);
            if (err != null) {
                return err;
            }

            // ========== 4. Reconnect by ID ==========
            System.out.println("\n--- Reconnecting to the volume by ID ---");
            // connect resolves the volume on the control plane (GET /volumes/{id}).
            Volume reconnected = volApi.connect(res.volume.getVolumeID());
            if (!reconnected.getVolumeID().equals(res.volume.getVolumeID())
                || !reconnected.getName().equals(res.volume.getName())) {
                return "reconnected to id=" + reconnected.getVolumeID() + " name=" + reconnected.getName()
                    + ", want id=" + res.volume.getVolumeID() + " name=" + res.volume.getName();
            }
            System.out.println("Reconnected: id=" + reconnected.getVolumeID() + ", name=" + reconnected.getName());
            return null;
        } catch (Exception e) {
            return describe(e);
        }
    }

    /** Kills the sandbox and destroys the volumes of the run. Every item is
     *  attempted even after a failure; the failures are joined into one
     *  message, or null when everything was released. The local sandbox
     *  handle is closed by the caller. */
    private static String cleanup(VolumeApi volApi, SandboxApi sandboxApi, Resources res) {
        List<String> failures = new ArrayList<>();
        if (res.sandbox != null) {
            String sandboxId = res.sandbox.getSandboxID();
            try {
                boolean killed = sandboxApi.kill(sandboxId);
                System.out.printf("Sandbox %s killed: %b%n", sandboxId, killed);
            } catch (Exception e) {
                System.out.println("Sandbox " + sandboxId + " kill error: " + describe(e));
                failures.add("cleanup: killing sandbox " + sandboxId + ": " + describe(e));
            }
        }
        for (Volume v : new Volume[]{res.volume, res.volumeB}) {
            if (v == null) {
                continue;
            }
            try {
                boolean destroyed = volApi.destroy(v.getVolumeID());
                System.out.printf("Volume %s destroyed: %b%n", v.getVolumeID(), destroyed);
            } catch (Exception e) {
                System.out.println("Volume " + v.getVolumeID() + " destroy error: " + describe(e));
                failures.add("cleanup: destroying volume " + v.getVolumeID() + ": " + describe(e));
            }
        }
        return failures.isEmpty() ? null : String.join("; ", failures);
    }

    /** Exercises the typed errors of the control plane and returns the first
     *  answer that does not map to the expected type, or null. */
    private static String demonstrateControlPlaneErrors(VolumeApi volApi, boolean checkAuth) {
        // 1. 401 -> VolumeAuthenticationException, only when asked for: a cluster
        // with API key authentication disabled handles an invalid key as an
        // anonymous user.
        if (checkAuth) {
            try {
                new VolumeApi(newBuilder().apiKey("invalid-api-key").build()).list();
                return "an invalid API key was accepted by the server";
            } catch (VolumeAuthenticationException e) {
                System.out.println("    401 -> VolumeAuthenticationException: " + firstLine(e.getMessage()));
            } catch (ApiException e) {
                return "an invalid API key: got " + e.getClass().getSimpleName() + " " + describe(e)
                    + ", want VolumeAuthenticationException";
            }
        } else {
            System.out.println("    401 check skipped (set E2B_VOLUME_CHECK_AUTH on a cluster with API key authentication enabled)");
        }

        // 2. 404 -> VolumeNotFoundException, which is a VolumeException as well.
        try {
            volApi.getInfo("vol_does_not_exist");
            return "getInfo of a missing volume succeeded, want VolumeNotFoundException";
        } catch (VolumeNotFoundException e) {
            System.out.println("    404 -> VolumeNotFoundException: " + firstLine(e.getMessage()));
            System.out.println("    as VolumeException: status=" + e.getStatusCode() + " message=" + quote(firstLine(e.getMessage())));
        } catch (ApiException e) {
            return "getInfo of a missing volume: got " + e.getClass().getSimpleName() + " " + describe(e)
                + ", want VolumeNotFoundException";
        }
        // Destroy of a missing volume returns false instead of an error.
        try {
            boolean destroyed = volApi.destroy("vol_does_not_exist");
            if (destroyed) {
                return "destroy of a missing volume returned true, want false";
            }
            System.out.println("    Destroy of a missing volume returned: " + destroyed);
        } catch (ApiException e) {
            return "destroy of a missing volume: " + describe(e);
        }
        return null;
    }

    /** Checks that both mount points are CSI mounts and that the two volumes
     *  are isolated from each other; returns the first failed check, or null. */
    private static String checkMounts(Sandbox sb) throws Exception {
        System.out.println("\n[0] Checking the mounts inside the sandbox");
        Cmd ls = runInSandbox(sb, "ls -la /mnt/ ; ls -la " + MOUNT_PATH + "/ " + MOUNT_PATH_B + "/");
        if (ls.exit != 0) {
            return "listing the mount points: exit=" + ls.exit;
        }

        System.out.println("\n[0a] Checking that both mount points are CSI mounts");
        for (String m : new String[]{MOUNT_PATH, MOUNT_PATH_B}) {
            Cmd readlink = runInSandbox(sb, "readlink " + m);
            if (readlink.exit != 0) {
                // readlink exits 1 on a path that is not a symlink; anything else
                // (the command missing, a permission problem) shows the same way.
                return "readlink " + m + " exited with " + readlink.exit
                    + ": not a symlink (a plain directory?), or readlink itself failed";
            }
            if (!readlink.stdout.trim().startsWith(CSI_MOUNT_ROOT)) {
                return m + " points to " + quote(readlink.stdout.trim()) + ", want a path under " + CSI_MOUNT_ROOT;
            }
            System.out.println("    " + m + " -> " + readlink.stdout.trim());
        }

        // Each mount must be its own volume. A failed cat proves nothing (the
        // mount could be broken), so each mount first has to write and read back
        // its own marker; then a successful directory listing of each mount must
        // not contain the other mount's marker.
        System.out.println("\n[0b] Checking that the two volumes are isolated");
        String[] paths = {MOUNT_PATH, MOUNT_PATH_B};
        String[] markers = {"marker.txt", "marker-b.txt"};
        for (int i = 0; i < paths.length; i++) {
            Cmd written = runInSandbox(sb, "echo isolated > " + paths[i] + "/" + markers[i]);
            if (written.exit != 0) {
                return "writing " + paths[i] + "/" + markers[i] + ": exit=" + written.exit;
            }
            Cmd read = runInSandbox(sb, "cat " + paths[i] + "/" + markers[i]);
            if (read.exit != 0) {
                return "reading back " + paths[i] + "/" + markers[i] + ": exit=" + read.exit;
            }
            if (!"isolated".equals(read.stdout.trim())) {
                return paths[i] + "/" + markers[i] + " reads back " + quote(read.stdout.trim()) + ", want \"isolated\"";
            }
        }
        for (int i = 0; i < paths.length; i++) {
            String foreign = markers[1 - i];
            System.out.println("    Listing " + paths[i] + " (must not contain " + foreign + ")");
            Cmd listed = runInSandbox(sb, "ls -A " + paths[i] + "/");
            if (listed.exit != 0) {
                return "listing " + paths[i] + ": exit=" + listed.exit;
            }
            if (listed.stdout.contains(foreign)) {
                return "volumes are not isolated: " + foreign + " is listed under " + paths[i]
                    + " (" + quote(listed.stdout.trim()) + ")";
            }
        }
        return null;
    }

    /** Creates a sandbox from template with the two volumes mounted at
     *  MOUNT_PATH and MOUNT_PATH_B. */
    private static Sandbox createSandboxWithVolume(SandboxApi sandboxApi, String template, Volume vol, Volume volB)
        throws ApiException {
        NewSandbox body = new NewSandbox().templateID(template).timeout(SANDBOX_TIMEOUT_SECONDS)
            .addVolumeMountsItem(new SandboxVolumeMount().name(vol.getName()).path(MOUNT_PATH))
            .addVolumeMountsItem(new SandboxVolumeMount().name(volB.getName()).path(MOUNT_PATH_B));
        return sandboxApi.create(body);
    }

    /** Prints the create failure and the server's response body: the
     *  generated client reports only the status, the reason is in the body. */
    private static void printCreateSandboxError(ApiException e) {
        System.out.println("Failed to create sandbox with the volumes mounted: " + describe(e));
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
