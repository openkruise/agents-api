package io.openkruise.agents.client.e2b;

import com.google.gson.JsonObject;
import com.google.gson.JsonParser;
import io.openkruise.agents.client.e2b.api.invoker.ApiException;
import io.openkruise.agents.client.e2b.api.models.SandboxNetworkUpdateConfig;
import io.openkruise.agents.client.e2b.ManagementMockServer.RecordedRequest;
import io.openkruise.agents.client.e2b.ManagementMockServer.Reply;
import org.junit.Test;

import java.util.Arrays;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;
import static org.junit.Assert.fail;

/**
 * Behavior tests of the snapshot and network operations of the sandbox API
 * against an in-process stand-in for the management API (a mirror of
 * e2b/snapshot_test.go on the Go side).
 */
public class SandboxApiTest {

    private static final String API_KEY = "test-api-key";

    private static SandboxApi apiFor(ManagementMockServer server) {
        return new SandboxApi(configFor(server));
    }

    private static ConnectionConfig configFor(ManagementMockServer server) {
        return new ConnectionConfig.Builder()
            .apiURL(server.baseUrl())
            .apiKey(API_KEY)
            .build();
    }

    private static JsonObject json(String body) {
        return JsonParser.parseString(body).getAsJsonObject();
    }

    // ------------------------------------------------------------------
    // Snapshots
    // ------------------------------------------------------------------

    @Test(timeout = 30000)
    public void createSnapshotSendsAnEmptyJsonObject() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.json(201, "{\"snapshotID\":\"snap-1\",\"names\":[\"snap-name\"]}"))) {
            SnapshotInfo snapshot = apiFor(server).createSnapshot("sbx-1");

            assertEquals("snap-1", snapshot.getSnapshotID());
            assertEquals(Arrays.asList("snap-name"), snapshot.getNames());

            // The body is always sent: the management API rejects an empty one.
            RecordedRequest recorded = server.last();
            assertEquals("POST", recorded.method);
            assertEquals("/sandboxes/sbx-1/snapshots", recorded.rawPath);
            assertEquals("{}", recorded.body);
            assertEquals(API_KEY, recorded.header("x-api-key"));
        }
    }

    @Test(timeout = 30000)
    public void createSnapshotSendsTheName() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.json(201, "{\"snapshotID\":\"snap-1\",\"names\":[]}"))) {
            SnapshotInfo snapshot = apiFor(server).createSnapshot("sbx-1", "my-snapshot");

            assertEquals(1, json(server.last().body).entrySet().size());
            assertEquals("my-snapshot", json(server.last().body).get("name").getAsString());

            // A snapshot without names has none, not a null list.
            assertTrue(snapshot.getNames().isEmpty());
        }
    }

    @Test(timeout = 30000)
    public void createSnapshotReportsAMissingSandbox() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.json(404, "{\"message\":\"Sandbox not found\"}"))) {
            try {
                apiFor(server).createSnapshot("missing");
                fail("createSnapshot() on a missing sandbox must throw");
            } catch (SandboxNotFoundException e) {
                assertEquals("missing", e.getSandboxID());
            }
        }
    }

    @Test(timeout = 30000)
    public void createSnapshotReportsOtherFailuresAsTheyAre() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.json(500, "{\"message\":\"Failed to create checkpoint\"}"))) {
            try {
                apiFor(server).createSnapshot("sbx-1");
                fail("createSnapshot() on a server error must throw");
            } catch (SandboxNotFoundException e) {
                fail("a server error must not be reported as a missing sandbox");
            } catch (ApiException e) {
                assertEquals(500, e.getCode());
            }
        }
    }

    @Test(timeout = 30000)
    public void listSnapshotsSendsTheFiltersAndReturnsTheNextPageToken() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.json(200, "[{\"snapshotID\":\"snap-1\",\"names\":[]},"
                    + "{\"snapshotID\":\"snap-2\",\"names\":[\"n\"]}]")
                    .header("x-next-token", "token-2"))) {
            SnapshotListResult result = apiFor(server).listSnapshots("sbx-1", "token-1", 2);

            assertEquals(2, result.getSnapshots().size());
            assertEquals("snap-1", result.getSnapshots().get(0).getSnapshotID());
            assertTrue(result.getSnapshots().get(0).getNames().isEmpty());
            assertEquals(Arrays.asList("n"), result.getSnapshots().get(1).getNames());
            assertEquals("token-2", result.getNextToken());

            RecordedRequest recorded = server.last();
            assertEquals("GET", recorded.method);
            assertEquals("/snapshots", recorded.rawPath);
            assertEquals("sandboxID=sbx-1&limit=2&nextToken=token-1", recorded.query);
            assertEquals(API_KEY, recorded.header("x-api-key"));
        }
    }

    @Test(timeout = 30000)
    public void listSnapshotsSendsNoFilterByDefault() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.json(200, "[{\"snapshotID\":\"snap-1\",\"names\":[]}]"))) {
            SnapshotListResult result = apiFor(server).listSnapshots("sbx-1");

            assertEquals(1, result.getSnapshots().size());
            // An exhausted list has no next page, and only the sandbox is sent as a filter.
            assertEquals("", result.getNextToken());
            assertEquals("sandboxID=sbx-1", server.last().query);
        }
    }

    @Test(timeout = 30000)
    public void listSnapshotsLeavesOutABlankCursorAndANonPositiveLimit() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.json(200, "[{\"snapshotID\":\"snap-1\",\"names\":[]}]"))) {
            SnapshotListResult result = apiFor(server).listSnapshots("sbx-1", "  ", 0);

            assertEquals(1, result.getSnapshots().size());
            // The cursor of an exhausted list is "": sent back as nextToken= it
            // would make Kruise Agents read the first page again.
            assertEquals("sandboxID=sbx-1", server.last().query);
        }
    }

    @Test(timeout = 30000)
    public void listSnapshotsHandlesAListWithoutABody() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(request -> Reply.empty(200))) {
            SnapshotListResult result = apiFor(server).listSnapshots("sbx-1");

            assertTrue(result.getSnapshots().isEmpty());
            assertEquals("", result.getNextToken());
        }
    }

    @Test(timeout = 30000)
    public void listSnapshotsPassesA404ThroughAsApiException() throws Exception {
        // Kruise Agents answers 404 only for an invalid nextToken, never for a
        // missing sandbox, so the 404 is not turned into SandboxNotFoundException.
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.json(404, "{\"message\":\"Invalid next token\"}"))) {
            try {
                apiFor(server).listSnapshots("sbx-1");
                fail("listSnapshots() must throw on a 404");
            } catch (ApiException e) {
                assertEquals(404, e.getCode());
            }
        }
    }

    @Test(timeout = 30000)
    public void sandboxSnapshotMethodsAreScopedToTheSandbox() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(request -> {
            if ("POST".equals(request.method) && "/sandboxes".equals(request.rawPath)) {
                return Reply.json(201, "{\"sandboxID\":\"sbx-1\",\"clientID\":\"client-1\",\"envdVersion\":\"0.1.1\","
                    + "\"templateID\":\"tpl-1\",\"envdAccessToken\":\"envd-token\"}");
            }
            if ("GET".equals(request.method)) {
                return Reply.json(200, "[{\"snapshotID\":\"snap-1\",\"names\":[]}]");
            }
            return Reply.json(201, "{\"snapshotID\":\"snap-1\",\"names\":[]}");
        })) {
            Sandbox sandbox = apiFor(server).create("tpl-1");
            try {
                SnapshotInfo snapshot = sandbox.createSnapshot("my-snapshot");
                SnapshotListResult list = sandbox.listSnapshots();
                SnapshotListResult page = sandbox.listSnapshots("token-1", 5);

                assertEquals("snap-1", snapshot.getSnapshotID());
                assertEquals(1, list.getSnapshots().size());
                assertEquals(1, page.getSnapshots().size());
                assertEquals("/sandboxes/sbx-1/snapshots", server.requests().get(1).rawPath);
                assertEquals("sandboxID=sbx-1", server.requests().get(2).query);
                // The page parameters are sent next to the sandbox, which stays the only filter.
                assertEquals("sandboxID=sbx-1&limit=5&nextToken=token-1", server.requests().get(3).query);
            } finally {
                sandbox.close();
            }
        }
    }

    @Test(timeout = 30000)
    public void deleteSnapshotDeletesThroughTheTemplateEndpoint() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(request -> Reply.empty(204))) {
            assertTrue(apiFor(server).deleteSnapshot("snap-1"));

            RecordedRequest recorded = server.last();
            assertEquals("DELETE", recorded.method);
            assertEquals("/templates/snap-1", recorded.rawPath);
            assertEquals(API_KEY, recorded.header("x-api-key"));
        }
    }

    @Test(timeout = 30000)
    public void deleteSnapshotReportsAMissingSnapshot() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(request -> Reply.empty(404))) {
            assertFalse(apiFor(server).deleteSnapshot("missing"));
        }
    }

    // ------------------------------------------------------------------
    // Network update
    // ------------------------------------------------------------------

    @Test(timeout = 30000)
    public void updateNetworkPutsTheConfiguration() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(request -> Reply.empty(204))) {
            SandboxNetworkUpdateConfig network = new SandboxNetworkUpdateConfig()
                .allowOut(Arrays.asList("10.0.0.0/8"));

            apiFor(server).updateNetwork("sbx-1", network);

            RecordedRequest recorded = server.last();
            assertEquals("PUT", recorded.method);
            assertEquals("/sandboxes/sbx-1/network", recorded.rawPath);
            assertEquals(API_KEY, recorded.header("x-api-key"));
            JsonObject body = json(recorded.body);
            // The configuration replaces the whole egress configuration: the
            // generated model always carries (an empty) rules object.
            assertEquals(2, body.entrySet().size());
            assertEquals("10.0.0.0/8", body.get("allowOut").getAsJsonArray().get(0).getAsString());
            assertEquals(0, body.getAsJsonObject("rules").entrySet().size());
        }
    }

    @Test(timeout = 30000)
    public void updateNetworkReportsAMissingSandbox() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.json(404, "{\"message\":\"Sandbox not found\"}"))) {
            try {
                apiFor(server).updateNetwork("missing", new SandboxNetworkUpdateConfig());
                fail("updateNetwork() on a missing sandbox must throw");
            } catch (SandboxNotFoundException e) {
                assertEquals("missing", e.getSandboxID());
            }
        }
    }

    @Test(timeout = 30000)
    public void updateNetworkReportsAConflictAsItIs() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.json(409, "{\"message\":\"Conflict\"}"))) {
            try {
                apiFor(server).updateNetwork("sbx-1", new SandboxNetworkUpdateConfig());
                fail("updateNetwork() on a conflict must throw");
            } catch (ApiException e) {
                assertEquals(409, e.getCode());
            }
        }
    }
}
