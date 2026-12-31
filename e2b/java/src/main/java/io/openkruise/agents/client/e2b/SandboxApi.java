package io.openkruise.agents.client.e2b;

import io.openkruise.agents.client.e2b.api.SandboxesApi;
import io.openkruise.agents.client.e2b.api.SnapshotsApi;
import io.openkruise.agents.client.e2b.api.invoker.ApiException;
import io.openkruise.agents.client.e2b.api.invoker.ApiResponse;
import io.openkruise.agents.client.e2b.api.models.*;

import java.util.ArrayList;
import java.util.List;
import java.util.logging.Level;
import java.util.logging.Logger;

/**
 * Manages sandbox lifecycle (control plane): create, connect, list, kill, pause, snapshots, etc.
 */
public class SandboxApi {

    private static final Logger LOG = Logger.getLogger(SandboxApi.class.getName());

    private final ConnectionConfig config;
    private final SandboxesApi lowLevelApi;
    private volatile SnapshotsApi snapshotsApi;

    public SandboxApi(ConnectionConfig config) {
        this.config = config;
        this.lowLevelApi = config.getOrCreateSandboxesApi();
    }

    public Sandbox create(NewSandbox body) throws ApiException {
        if (body.getTemplateID() == null || body.getTemplateID().isEmpty()) {
            body.setTemplateID("code-interpreter");
        }
        if (body.getTimeout() == null || body.getTimeout() <= 0) {
            body.setTimeout(ConnectionConfig.DEFAULT_SANDBOX_TIMEOUT);
        }

        SandboxResponse resp = lowLevelApi.sandboxesPost(body);

        return new Sandbox(resp.getSandboxID(), resp.getEnvdAccessToken(), config);
    }

    public Sandbox create(String template) throws ApiException {
        return create(new NewSandbox().templateID(template).timeout(ConnectionConfig.DEFAULT_SANDBOX_TIMEOUT));
    }

    public Sandbox connect(String sandboxID, int timeout) throws ApiException {
        if (timeout <= 0) {
            timeout = ConnectionConfig.DEFAULT_SANDBOX_TIMEOUT;
        }
        try {
            ConnectSandbox body = new ConnectSandbox();
            body.setTimeout(timeout);
            SandboxResponse resp = lowLevelApi.sandboxesSandboxIDConnectPost(sandboxID, body);

            return new Sandbox(resp.getSandboxID(), resp.getEnvdAccessToken(), config);
        } catch (ApiException e) {
            if (e.getCode() == 404) {
                throw new SandboxNotFoundException(sandboxID, e);
            }
            throw e;
        }
    }

    public Sandbox connect(String sandboxID) throws ApiException {
        return connect(sandboxID, 0);
    }

    public List<SandboxInfo> list() throws ApiException {
        return list(null);
    }

    /**
     * Lists sandboxes filtered by metadata.
     */
    public List<SandboxInfo> list(String metadata) throws ApiException {
        return list(metadata, null, null, null);
    }

    /**
     * Lists sandboxes (v2) with support for metadata, state filtering, and pagination.
     */
    public List<SandboxInfo> list(String metadata, List<SandboxState> state,
        String nextToken, Integer limit) throws ApiException {
        List<SandboxesGet200ResponseInner> resp = lowLevelApi.v2SandboxesGet(metadata, state, nextToken, limit);
        List<SandboxInfo> result = new ArrayList<>();
        if (resp == null) {
            return result;
        }
        for (SandboxesGet200ResponseInner sb : resp) {
            result.add(toSandboxInfo(sb));
        }
        return result;
    }

    public SandboxInfo getInfo(String sandboxID) throws ApiException {
        try {
            SandboxDetail resp = lowLevelApi.sandboxesSandboxIDGet(sandboxID);
            return SandboxInfo.fromDetail(resp);
        } catch (ApiException e) {
            if (e.getCode() == 404) {
                throw new SandboxNotFoundException(sandboxID, e);
            }
            throw e;
        }
    }

    /**
     * Terminates a sandbox. Returns true if successful, false if not found.
     */
    public boolean kill(String sandboxID) throws ApiException {
        if (config.isDebug()) {
            LOG.log(Level.WARNING, "Debug mode: skipping kill for sandbox {0}", sandboxID);
            return true;
        }
        try {
            lowLevelApi.sandboxesSandboxIDDelete(sandboxID);
            return true;
        } catch (ApiException e) {
            if (e.getCode() == 404) {
                return false;
            }
            throw e;
        }
    }

    /**
     * Pauses a sandbox. 409 Conflict is treated as already paused.
     */
    public String pause(String sandboxID) throws ApiException {
        try {
            lowLevelApi.sandboxesSandboxIDPausePost(sandboxID);
            return sandboxID;
        } catch (ApiException e) {
            if (e.getCode() == 404) {
                throw new SandboxNotFoundException(sandboxID, e);
            }
            // 409 Conflict indicates already paused, treat as success
            if (e.getCode() == 409) {
                return sandboxID;
            }
            throw e;
        }
    }

    public void setTimeout(String sandboxID, int timeout) throws ApiException {
        if (config.isDebug()) {
            LOG.log(Level.WARNING, "Debug mode: skipping setTimeout({0}s) for sandbox {1}",
                new Object[] {timeout, sandboxID});
            return;
        }
        try {
            SandboxesSandboxIDTimeoutPostRequest body = new SandboxesSandboxIDTimeoutPostRequest();
            body.setTimeout(timeout);
            lowLevelApi.sandboxesSandboxIDTimeoutPost(sandboxID, body);
        } catch (ApiException e) {
            if (e.getCode() == 404) {
                throw new SandboxNotFoundException(sandboxID, e);
            }
            throw e;
        }
    }

    /**
     * Creates a snapshot of a running sandbox.
     * The returned snapshot ID can be passed to {@link #create(String)} as the
     * template, to create a sandbox from the snapshot.
     *
     * @param sandboxID ID of the sandbox to snapshot
     * @param name optional name of the snapshot template. Kruise Agents accepts
     *             it but does not use it: a snapshot is identified by its ID only
     * @throws SandboxNotFoundException when the sandbox does not exist
     */
    public SnapshotInfo createSnapshot(String sandboxID, String name) throws ApiException {
        // The request body is always sent: the management API rejects an empty body.
        SandboxesSandboxIDSnapshotsPostRequest body = new SandboxesSandboxIDSnapshotsPostRequest();
        if (name != null && !name.isEmpty()) {
            body.setName(name);
        }

        ApiResponse<io.openkruise.agents.client.e2b.api.models.SnapshotInfo> response;
        try {
            response = lowLevelApi.sandboxesSandboxIDSnapshotsPostWithHttpInfo(sandboxID, body);
        } catch (ApiException e) {
            if (e.getCode() == 404) {
                throw new SandboxNotFoundException(sandboxID, e);
            }
            throw e;
        }
        if (response.getData() == null) {
            throw new ApiException("The management API returned no information about the snapshot of sandbox "
                + sandboxID);
        }
        return SnapshotInfo.fromResponse(response.getData());
    }

    public SnapshotInfo createSnapshot(String sandboxID) throws ApiException {
        return createSnapshot(sandboxID, null);
    }

    /**
     * Lists the snapshots that were created from a sandbox, with pagination support.
     *
     * @param sandboxID ID of the sandbox the snapshots were created from
     * @param nextToken cursor to start the list from, or null (or blank, like
     *              the cursor of an exhausted list) for the first page
     * @param limit  maximum number of items to return per page (at most 100),
     *              or null (or zero or less) for the server default
     * @throws ApiException as the management API reports it. Kruise Agents answers
     *         200 with an empty list for a sandbox that has no snapshots or does
     *         not exist, so that case is not reported as
     *         {@link SandboxNotFoundException}
     */
    public SnapshotListResult listSnapshots(String sandboxID, String nextToken, Integer limit)
        throws ApiException {
        // A blank cursor and a non-positive page size are left out like null
        // ones, like the Go SDK does. Kruise Agents treats an empty cursor as
        // no cursor, so sending "nextToken=" for the last page of a list
        // would quietly read the first page again.
        if (nextToken != null && nextToken.trim().isEmpty()) {
            nextToken = null;
        }
        if (limit != null && limit <= 0) {
            limit = null;
        }
        ApiResponse<List<io.openkruise.agents.client.e2b.api.models.SnapshotInfo>> response =
            snapshotsApi().snapshotsGetWithHttpInfo(sandboxID, limit, nextToken);

        List<SnapshotInfo> snapshots = new ArrayList<>();
        if (response.getData() != null) {
            for (io.openkruise.agents.client.e2b.api.models.SnapshotInfo snapshot : response.getData()) {
                snapshots.add(SnapshotInfo.fromResponse(snapshot));
            }
        }
        return new SnapshotListResult(snapshots, firstHeader(response, "x-next-token"));
    }

    public SnapshotListResult listSnapshots(String sandboxID) throws ApiException {
        return listSnapshots(sandboxID, null, null);
    }

    /**
     * Deletes a snapshot.
     * Like in the official E2B SDK, deleting is an operation of the sandbox API
     * rather than of the sandbox.
     *
     * @return true if the snapshot was deleted, false if it was not found
     */
    public boolean deleteSnapshot(String snapshotID) throws ApiException {
        return new TemplateApi(config).delete(snapshotID);
    }

    /**
     * Updates the network configuration of a running sandbox: the current egress
     * configuration is replaced atomically, and fields that are omitted are
     * cleared on the server.
     *
     * @throws SandboxNotFoundException when the sandbox does not exist
     */
    public void updateNetwork(String sandboxID, SandboxNetworkUpdateConfig network) throws ApiException {
        try {
            lowLevelApi.sandboxesSandboxIDNetworkPutWithHttpInfo(sandboxID, network);
        } catch (ApiException e) {
            if (e.getCode() == 404) {
                throw new SandboxNotFoundException(sandboxID, e);
            }
            throw e;
        }
    }

    private SnapshotsApi snapshotsApi() {
        if (snapshotsApi == null) {
            synchronized (this) {
                if (snapshotsApi == null) {
                    snapshotsApi = new SnapshotsApi(config.getOrCreateApiClient());
                }
            }
        }
        return snapshotsApi;
    }

    private static String firstHeader(ApiResponse<?> response, String name) {
        List<String> values = response.getHeaders().get(name);
        return values != null && !values.isEmpty() && values.get(0) != null ? values.get(0) : "";
    }

    private SandboxInfo toSandboxInfo(SandboxesGet200ResponseInner sb) {
        return SandboxInfo.fromListResponse(sb);
    }
}
