package io.openkruise.agents.client.examples;

import java.io.FileInputStream;
import java.io.InputStream;
import java.security.KeyStore;
import java.security.cert.Certificate;
import java.security.cert.CertificateFactory;
import java.util.Arrays;
import java.util.List;
import javax.net.ssl.SSLContext;
import javax.net.ssl.TrustManager;
import javax.net.ssl.TrustManagerFactory;
import javax.net.ssl.X509TrustManager;

import io.openkruise.agents.client.e2b.ConnectionConfig;
import io.openkruise.agents.client.e2b.Sandbox;
import io.openkruise.agents.client.e2b.SandboxApi;
import io.openkruise.agents.client.e2b.SandboxInfo;
import io.openkruise.agents.client.e2b.SnapshotInfo;
import io.openkruise.agents.client.e2b.SnapshotListResult;
import io.openkruise.agents.client.e2b.TemplateApi;
import io.openkruise.agents.client.e2b.TemplateDetail;
import io.openkruise.agents.client.e2b.TemplateInfo;
import io.openkruise.agents.client.e2b.api.invoker.ApiException;
import io.openkruise.agents.client.e2b.api.models.NewSandbox;
import io.openkruise.agents.client.e2b.api.models.SandboxNetworkUpdateConfig;

import okhttp3.OkHttpClient;

/**
 * SandboxApi usage example
 * <p>
 * Demonstrates complete sandbox lifecycle management via SandboxApi,
 * including: create, list, pause, get info, reconnect, set timeout, snapshots,
 * templates, network update, destroy.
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
public class SandboxApiManagerExample {
    private static final String DEFAULT_TEMPLATE = "code-interpreter";

    private static String envOr(String key, String fallback) {
        String v = System.getenv(key);
        return (v == null || v.isEmpty()) ? fallback : v;
    }

    public static void main(String[] args) throws ApiException {
        // 1. Build connection configuration
        // Defaults to the private path-gateway routing ({domain}/kruise/...)
        // like the Go e2b-example; set E2B_PROTOCOL=NATIVE for subdomain-based
        // routing. The scheme is derived from the presence of SSL_CERT_FILE
        // unless set explicitly, and the CA bundle it points to is trusted.
        String template = envOr("E2B_TEMPLATE", DEFAULT_TEMPLATE);
        String protocol = envOr("E2B_PROTOCOL", "PRIVATE");

        // Derive scheme from SSL_CERT_FILE presence unless set explicitly.
        String scheme = envOr("E2B_SCHEME", "");
        String certFile = System.getenv("SSL_CERT_FILE");
        if (scheme.isEmpty()) {
            scheme = (certFile != null && !certFile.isEmpty()) ? "https" : "http";
        }

        System.out.printf("Config: template=%s, protocol=%s, scheme=%s%n", template, protocol, scheme);

        // Reads E2B_API_KEY and E2B_DOMAIN from environment variables as defaults
        ConnectionConfig.Builder configBuilder = new ConnectionConfig.Builder()
            .protocol(ConnectionConfig.Protocol.valueOf(protocol.toUpperCase()))
            .scheme(scheme);

        // Trust the CA bundle from SSL_CERT_FILE (self-signed environments).
        if (certFile != null && !certFile.isEmpty() && "https".equals(scheme)) {
            try {
                configBuilder.httpClient(trustingClient(certFile));
            } catch (Exception e) {
                throw new IllegalStateException("Failed to load SSL_CERT_FILE " + certFile, e);
            }
        }

        ConnectionConfig config = configBuilder.build();

        SandboxApi api = new SandboxApi(config);
        TemplateApi templates = new TemplateApi(config);
        String sandboxId = null;
        // A snapshot that was created but not deleted by its own step would
        // stay behind as a template; the finally block removes it.
        String snapshotID = null;
        // The snapshot created in step 11 [1]; step 12 [3] deletes it again.
        String namedSnapshotID = null;
        Sandbox resumed = null;

        try {
            // 2. Create sandbox
            Sandbox sandbox = api.create(template);
            sandboxId = sandbox.getSandboxID();
            System.out.println("Sandbox created successfully, sandboxId: " + sandboxId);

            // 3. List sandboxes
            List<SandboxInfo> sandboxList = api.list();
            System.out.println("Current sandbox count: " + sandboxList.size());

            // 4. Get sandbox details
            SandboxInfo info = api.getInfo(sandboxId);
            System.out.println("Sandbox status: " + info);

            // 5. Set timeout (in seconds)
            api.setTimeout(sandboxId, 600);
            System.out.println("Timeout set to 600 seconds");

            // 6. Pause sandbox
            api.pause(sandboxId);
            System.out.println("Sandbox paused");

            // 7. Reconnect sandbox (resume from pause)
            resumed = api.connect(sandboxId);
            System.out.println("Sandbox reconnected");

            // The numbers of steps 11-13 are those of the same steps in the Go
            // e2b-example; the steps of this example keep their own numbering.
            // 11. Snapshots: create one, list the snapshots of the sandbox,
            // restore it and delete it — through the sandbox, then through the
            // sandbox API with the snapshots listed page by page. A file
            // written before the snapshot proves that the restored sandbox has
            // the sandbox's state at that moment.
            System.out.println("\n--- Snapshot Demo ---");
            String markerPath = "/tmp/snapshot-marker.txt";
            String marker = "snapshot-" + System.nanoTime();
            resumed.files.writeText(markerPath, marker);

            // [1] Create a snapshot of the running sandbox.
            System.out.println("\n[1] Creating a snapshot named \"e2b-example-snapshot\" (Sandbox.createSnapshot)...");
            SnapshotInfo snapshot = resumed.createSnapshot("e2b-example-snapshot");
            namedSnapshotID = snapshot.getSnapshotID();
            snapshotID = namedSnapshotID;
            System.out.println("    Snapshot ID: " + snapshotID);
            // Kruise Agents does not store the name of a snapshot: it answers
            // with an empty names list, even though the request carried the
            // name above. The name is sent by the SDK; only the snapshot ID
            // identifies a snapshot.
            System.out.println("    Names: " + snapshot.getNames());

            // [2] List the snapshots of this sandbox.
            System.out.println("\n[2] Listing the snapshots of this sandbox (Sandbox.listSnapshots)...");
            SnapshotListResult snapshots = resumed.listSnapshots();
            System.out.println("    Snapshots: " + snapshots.getSnapshots().size());
            for (SnapshotInfo s : snapshots.getSnapshots()) {
                System.out.printf("      - ID: %s, Names: %s%n", s.getSnapshotID(), s.getNames());
            }

            // [3] Restore: create a sandbox with the snapshot ID as the
            // template ID.
            //
            // Whether the restored sandbox carries the files written before
            // the snapshot is a server-side setting: the sandbox controller
            // passes the snapshot ID to the runtime through a pod annotation
            // only when it is started with --checkpoint-id-annotation-key
            // <key>. Without that flag the restored sandbox starts from the
            // template image and the marker file is missing. The E2B API does
            // not report the flag, so the SDK cannot check it beforehand; the
            // read below is the only signal.
            System.out.println("\n[3] Restoring the snapshot (sandbox created with the snapshot ID as template)...");
            Sandbox restored = api.create(new NewSandbox().templateID(snapshotID).timeout(120));
            System.out.println("    Restored sandbox: " + restored.getSandboxID());
            try {
                try {
                    String content = restored.files.readText(markerPath);
                    if (content.trim().equals(marker)) {
                        System.out.printf("    PASS: %s holds \"%s\" in the restored sandbox%n", markerPath, marker);
                    } else {
                        System.out.printf("    FAIL: %s holds \"%s\" in the restored sandbox, expected \"%s\"%n",
                            markerPath, content.trim(), marker);
                    }
                } catch (RuntimeException e) {
                    // Like the Go e2b-example: report and carry on, the steps
                    // below do not depend on the restored sandbox.
                    System.out.printf("    Error reading %s in the restored sandbox: %s%n", markerPath, e.getMessage());
                    System.out.println("    Hint: when the file is missing, the server most likely does not restore the filesystem; check whether the sandbox controller runs with --checkpoint-id-annotation-key <key>");
                }
            } finally {
                api.kill(restored.getSandboxID());
                restored.close();
                System.out.println("    Restored sandbox destroyed");
            }

            // [4] Delete the snapshot. Like in the official E2B SDK, deleting
            // is an operation of the sandbox API rather than of the sandbox.
            System.out.println("\n[4] Deleting the snapshot (SandboxApi.deleteSnapshot)...");
            System.out.println("    Deleted: " + api.deleteSnapshot(snapshotID));
            snapshotID = null;
            resumed.files.remove(markerPath);

            // [5] The same operations on the sandbox API, which takes the
            // sandbox ID instead of working through the Sandbox.
            System.out.println("\n[5] Creating an unnamed snapshot through the sandbox API (SandboxApi.createSnapshot)...");
            SnapshotInfo unnamed = api.createSnapshot(sandboxId);
            snapshotID = unnamed.getSnapshotID();
            System.out.println("    Snapshot ID: " + snapshotID);

            // [6] The snapshots of the sandbox, one per page.
            System.out.println("\n[6] Listing the snapshots page by page, one per page (SandboxApi.listSnapshots)...");
            int total = 0;
            int pages = 0;
            String next = "";
            while (pages < 20) {
                SnapshotListResult page;
                try {
                    page = api.listSnapshots(sandboxId, next.isEmpty() ? null : next, 1);
                } catch (Exception e) {
                    System.out.println("    Error on page " + (pages + 1) + ": " + e.getMessage());
                    break;
                }
                pages++;
                total += page.getSnapshots().size();
                System.out.printf("    Page %d: %d snapshot(s)%n", pages, page.getSnapshots().size());
                if (page.getNextToken().isEmpty()) {
                    break;
                }
                next = page.getNextToken();
            }
            System.out.printf("    %d snapshot(s) on %d page(s) (expect at least 1)%n", total, pages);

            // [7] Delete the unnamed snapshot.
            System.out.println("\n[7] Deleting that snapshot (SandboxApi.deleteSnapshot)...");
            System.out.println("    Deleted: " + api.deleteSnapshot(snapshotID));
            snapshotID = null;

            // 12. Templates: list the templates, get the details of the one
            // this sandbox was created from, and delete a template.
            System.out.println("\n--- Template Demo ---");
            // [1] List the templates.
            System.out.println("\n[1] Listing templates (TemplateApi.list)...");
            List<TemplateInfo> templateList = templates.list();
            System.out.println("    Templates: " + templateList.size());
            for (int i = 0; i < templateList.size(); i++) {
                if (i == 5) {
                    System.out.printf("      ... and %d more%n", templateList.size() - 5);
                    break;
                }
                TemplateInfo listed = templateList.get(i);
                System.out.printf("      - ID: %s, Build: %s, Status: %s, CPU: %d, Memory: %d MB%n",
                    listed.getTemplateID(), listed.getBuildID(), listed.getBuildStatus(),
                    listed.getCpuCount(), listed.getMemoryMB());
            }

            // [2] Get the details of the template this sandbox was created from.
            System.out.printf("%n[2] Getting the details of template \"%s\" (TemplateApi.getInfo)...%n", template);
            TemplateDetail detail = templates.getInfo(template);
            System.out.printf("    Public: %s, Names: %s, Builds: %d, Spawned %d times%n",
                detail.isPublic(), detail.getNames(), detail.getBuilds().size(),
                detail.getSpawnCount());

            // [3] Delete a template. The snapshot of step 11 is deleted again,
            // so that no template in use is removed: a snapshot is restored as
            // a template, and deleting one uses the same endpoint. Kruise
            // Agents answers the deletion of a template that does not exist
            // with success, so deleted is true there; the official E2B
            // reports it as false.
            System.out.println("\n[3] Deleting a template (TemplateApi.delete)...");
            if (namedSnapshotID == null) {
                System.out.println("    Skipped: step 11 created no snapshot");
            } else {
                System.out.printf("    Deleted %s: %s%n", namedSnapshotID, templates.delete(namedSnapshotID));
            }

            // 13. Update the network configuration of a running sandbox. The
            // egress configuration is replaced as a whole: the rules that are
            // not given again are cleared. allowOut and denyOut apply to every
            // sandbox; allowInternetAccess only to a sandbox created with the
            // network-policy annotation (README section 8).
            api.updateNetwork(sandboxId, new SandboxNetworkUpdateConfig().denyOut(Arrays.asList("203.0.113.0/24")));
            System.out.println("Network updated: 203.0.113.0/24 is denied, the other egress configuration was replaced");

            // 8. Destroy sandbox
            api.kill(sandboxId);
            sandboxId = null;
            System.out.println("Sandbox destroyed");

        } catch (Exception e) {
            System.err.println("Operation error: " + e.getMessage());
            e.printStackTrace();
        } finally {
            // Ensure sandbox resources are released
            if (resumed != null) {
                resumed.close();
            }
            if (sandboxId != null) {
                try {
                    api.kill(sandboxId);
                    System.out.println("Sandbox cleaned up: " + sandboxId);
                } catch (Exception ignored) {
                    System.out.println("Sandbox cleanup error: " + sandboxId);
                }
            }
            // A snapshot that was created but not deleted by step 11 would
            // stay behind as a template.
            if (snapshotID != null) {
                try {
                    api.deleteSnapshot(snapshotID);
                    System.out.println("Snapshot cleaned up: " + snapshotID);
                } catch (Exception ignored) {
                    System.out.println("Snapshot cleanup error: " + snapshotID);
                }
            }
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
