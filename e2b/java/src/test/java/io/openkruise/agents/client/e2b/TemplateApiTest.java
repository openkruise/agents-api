package io.openkruise.agents.client.e2b;

import io.openkruise.agents.client.e2b.ManagementMockServer;
import io.openkruise.agents.client.e2b.ManagementMockServer.RecordedRequest;
import io.openkruise.agents.client.e2b.ManagementMockServer.Reply;
import io.openkruise.agents.client.e2b.api.invoker.ApiException;
import org.junit.Test;

import java.time.ZoneOffset;
import java.time.OffsetDateTime;
import java.util.List;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNull;
import static org.junit.Assert.assertTrue;
import static org.junit.Assert.fail;

/**
 * Behavior tests of the template API against an in-process stand-in for the
 * management API (a mirror of e2b/template_test.go on the Go side).
 */
public class TemplateApiTest {

    private static final String API_KEY = "test-api-key";

    private static TemplateApi apiFor(ManagementMockServer server) {
        return new TemplateApi(new ConnectionConfig.Builder()
            .apiURL(server.baseUrl())
            .apiKey(API_KEY)
            .build());
    }

    private static OffsetDateTime utc(int year, int month, int day, int hour, int minute, int second) {
        return OffsetDateTime.of(year, month, day, hour, minute, second, 0, ZoneOffset.UTC);
    }

    // ------------------------------------------------------------------
    // List
    // ------------------------------------------------------------------

    @Test(timeout = 30000)
    public void listReturnsEveryTemplateAsReportedByTheServer() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(request -> Reply.json(200, "["
            + "{"
            + "\"templateID\":\"tpl-1\","
            + "\"buildID\":\"build-1\","
            + "\"names\":[\"tpl-1\"],"
            + "\"public\":true,"
            + "\"buildStatus\":\"deleting\","
            + "\"cpuCount\":2,"
            + "\"memoryMB\":512,"
            + "\"diskSizeMB\":1024,"
            + "\"envdVersion\":\"0.1.1\","
            + "\"buildCount\":3,"
            + "\"spawnCount\":7,"
            + "\"createdAt\":\"2026-01-02T03:04:05Z\","
            + "\"updatedAt\":\"2026-01-03T04:05:06Z\","
            + "\"lastSpawnedAt\":\"2026-01-04T05:06:07Z\","
            + "\"someFieldAddedLater\":\"ignored\""
            + "},"
            + "{"
            + "\"templateID\":\"tpl-2\","
            + "\"buildStatus\":\"ready\","
            + "\"createdAt\":\"2026-01-02T11:04:05.123456789+08:00\""
            + "}"
            + "]"))) {
            List<TemplateInfo> templates = apiFor(server).list();

            assertEquals(2, templates.size());

            // A build status outside the enum of the generated models and a build
            // ID that is not a UUID are reported as they are.
            TemplateInfo first = templates.get(0);
            assertEquals("tpl-1", first.getTemplateID());
            assertEquals("build-1", first.getBuildID());
            assertEquals("deleting", first.getBuildStatus());
            assertTrue(first.isPublic());
            assertEquals(2, first.getCpuCount());
            assertEquals(512, first.getMemoryMB());
            assertEquals(1024, first.getDiskSizeMB());
            assertEquals("0.1.1", first.getEnvdVersion());
            assertEquals(3, first.getBuildCount());
            assertEquals(7L, first.getSpawnCount());
            assertEquals(utc(2026, 1, 2, 3, 4, 5), first.getCreatedAt());
            assertEquals(utc(2026, 1, 3, 4, 5, 6), first.getUpdatedAt());
            assertEquals(utc(2026, 1, 4, 5, 6, 7), first.getLastSpawnedAt());
            try {
                first.getNames().add("other");
                fail("the names must not be modifiable");
            } catch (UnsupportedOperationException expected) {
                // The list is a read-only view.
            }

            TemplateInfo second = templates.get(1);
            assertEquals("ready", second.getBuildStatus());
            assertTrue(second.getNames().isEmpty());
            assertNull(second.getLastSpawnedAt());
            // An offset and a fractional second are both understood.
            assertTrue(second.getCreatedAt().isEqual(
                OffsetDateTime.of(2026, 1, 2, 3, 4, 5, 123456789, ZoneOffset.UTC)));

            RecordedRequest recorded = server.last();
            assertEquals("GET", recorded.method);
            assertEquals("/templates", recorded.rawPath);
            assertEquals(API_KEY, recorded.header("x-api-key"));
            assertEquals("application/json", recorded.header("accept"));
        }
    }

    @Test(timeout = 30000)
    public void listIsEmptyWhenThereAreNoTemplates() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(request -> Reply.json(200, "[]"))) {
            assertTrue(apiFor(server).list().isEmpty());
        }
    }

    @Test(timeout = 30000)
    public void listSurfacesTheMessageOfAFailure() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.json(500, "{\"message\":\"Cache not available\"}"))) {
            try {
                apiFor(server).list();
                fail("list() on a server error must throw");
            } catch (ApiException e) {
                assertEquals(500, e.getCode());
                assertTrue(e.getMessage(), e.getMessage().startsWith("Message: status 500: Cache not available"));
            }
        }
    }

    // ------------------------------------------------------------------
    // GetInfo
    // ------------------------------------------------------------------

    @Test(timeout = 30000)
    public void getInfoReturnsTheTemplateWithItsBuilds() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(request -> Reply.json(200, "{"
            + "\"templateID\":\"tpl-1\","
            + "\"public\":true,"
            + "\"names\":[\"tpl-1\"],"
            + "\"createdAt\":\"2026-01-02T03:04:05Z\","
            + "\"updatedAt\":\"2026-01-03T04:05:06Z\","
            + "\"spawnCount\":7,"
            + "\"builds\":["
            + "{"
            + "\"buildID\":\"build-1\","
            + "\"status\":\"ready\","
            + "\"createdAt\":\"2026-01-02T03:04:05Z\","
            + "\"updatedAt\":\"2026-01-02T03:05:06Z\","
            + "\"finishedAt\":\"2026-01-02T03:05:06Z\","
            + "\"cpuCount\":2,"
            + "\"memoryMB\":512,"
            + "\"diskSizeMB\":1024,"
            + "\"envdVersion\":\"0.1.1\""
            + "},"
            + "{"
            + "\"buildID\":\"build-2\","
            + "\"status\":\"error\","
            + "\"cpuCount\":1,"
            + "\"memoryMB\":256"
            + "}"
            + "]"
            + "}"))) {
            TemplateDetail template = apiFor(server).getInfo("tpl-1");

            assertEquals("tpl-1", template.getTemplateID());
            assertTrue(template.isPublic());
            assertEquals(7L, template.getSpawnCount());
            assertEquals(utc(2026, 1, 2, 3, 4, 5), template.getCreatedAt());
            assertNull(template.getLastSpawnedAt());

            List<TemplateBuild> builds = template.getBuilds();
            assertEquals(2, builds.size());

            TemplateBuild ready = builds.get(0);
            assertEquals("build-1", ready.getBuildID());
            assertEquals("ready", ready.getStatus());
            assertEquals(utc(2026, 1, 2, 3, 5, 6), ready.getFinishedAt());
            assertEquals(2, ready.getCpuCount());
            assertEquals(512, ready.getMemoryMB());
            assertEquals(Integer.valueOf(1024), ready.getDiskSizeMB());
            assertEquals("0.1.1", ready.getEnvdVersion());

            // Optional fields stay empty when the server omits them.
            TemplateBuild failed = builds.get(1);
            assertEquals("error", failed.getStatus());
            assertNull(failed.getFinishedAt());
            assertNull(failed.getDiskSizeMB());

            assertEquals("/templates/tpl-1", server.last().rawPath);
        }
    }

    @Test(timeout = 30000)
    public void getInfoEscapesTheTemplateID() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(request -> Reply.json(200, "{}"))) {
            apiFor(server).getInfo("a/b");

            assertEquals("/templates/a%2Fb", server.last().rawPath);
        }
    }

    @Test(timeout = 30000)
    public void getInfoReportsAMissingTemplate() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.json(404, "{\"message\":\"Template not found: missing\"}"))) {
            try {
                apiFor(server).getInfo("missing");
                fail("getInfo() of a missing template must throw");
            } catch (ApiException e) {
                assertEquals(404, e.getCode());
                assertEquals("template missing not found", e.getMessage().split("\\R")[0].replace("Message: ", ""));
            }
        }
    }

    @Test(timeout = 30000)
    public void getInfoSurfacesTheMessageOfAFailure() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.json(500, "{\"message\":\"cache not available\"}"))) {
            try {
                apiFor(server).getInfo("tpl-1");
                fail("getInfo() on a server error must throw");
            } catch (ApiException e) {
                assertEquals(500, e.getCode());
                assertTrue(e.getMessage(), e.getMessage().startsWith("Message: status 500: cache not available"));
            }
        }
    }

    @Test(timeout = 30000)
    public void getInfoReportsAFailureWithoutAMessageByItsStatus() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.text(502, "Bad Gateway"))) {
            try {
                apiFor(server).getInfo("tpl-1");
                fail("getInfo() on a gateway error must throw");
            } catch (ApiException e) {
                assertEquals(502, e.getCode());
                assertTrue(e.getMessage(), e.getMessage().startsWith("Message: status 502"));
            }
        }
    }

    // ------------------------------------------------------------------
    // Delete
    // ------------------------------------------------------------------

    @Test(timeout = 30000)
    public void deleteRemovesTheTemplate() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(request -> Reply.empty(204))) {
            assertTrue(apiFor(server).delete("tpl-1"));

            RecordedRequest recorded = server.last();
            assertEquals("DELETE", recorded.method);
            assertEquals("/templates/tpl-1", recorded.rawPath);
            assertEquals(API_KEY, recorded.header("x-api-key"));
        }
    }

    @Test(timeout = 30000)
    public void deleteReportsAMissingTemplate() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(request -> Reply.empty(404))) {
            assertFalse(apiFor(server).delete("missing"));
        }
    }

    @Test(timeout = 30000)
    public void deleteSurfacesAFailure() throws Exception {
        try (ManagementMockServer server = ManagementMockServer.start(
                request -> Reply.json(500, "{\"message\":\"Failed to delete template\"}"))) {
            try {
                apiFor(server).delete("tpl-1");
                fail("delete() on a server error must throw");
            } catch (ApiException e) {
                assertEquals(500, e.getCode());
            }
        }
    }
}
