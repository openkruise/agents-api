package io.openkruise.agents.client.e2b;

import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

/**
 * Immutable information about a snapshot.
 * The snapshot ID can be passed to {@link SandboxApi#create(String)} as the
 * template, to create a sandbox from the snapshot.
 */
public class SnapshotInfo {

    private final String snapshotID;
    private final List<String> names;

    private SnapshotInfo(String snapshotID, List<String> names) {
        this.snapshotID = snapshotID;
        this.names = Collections.unmodifiableList(new ArrayList<>(names));
    }

    static SnapshotInfo fromResponse(io.openkruise.agents.client.e2b.api.models.SnapshotInfo response) {
        return new SnapshotInfo(
            response.getSnapshotID(),
            response.getNames() != null ? response.getNames() : Collections.<String>emptyList());
    }

    /** Returns the ID of the snapshot. */
    public String getSnapshotID() {
        return snapshotID;
    }

    /** Returns the full names of the snapshot template; Kruise Agents currently always returns an empty list. */
    public List<String> getNames() {
        return names;
    }

    @Override
    public String toString() {
        return "SnapshotInfo{snapshotID='" + snapshotID + "', names=" + names + "}";
    }
}
