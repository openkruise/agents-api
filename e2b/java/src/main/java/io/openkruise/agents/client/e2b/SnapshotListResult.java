package io.openkruise.agents.client.e2b;

import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

/**
 * Immutable result of listing snapshots, with the cursor for the next page.
 */
public class SnapshotListResult {

    private final List<SnapshotInfo> snapshots;
    private final String nextToken;

    SnapshotListResult(List<SnapshotInfo> snapshots, String nextToken) {
        this.snapshots = Collections.unmodifiableList(new ArrayList<>(snapshots));
        this.nextToken = nextToken;
    }

    /** Returns the snapshots of this page; never null. */
    public List<SnapshotInfo> getSnapshots() {
        return snapshots;
    }

    /**
     * Returns the cursor to pass as {@code nextToken} for the next page, or an
     * empty string when this page is the last one.
     */
    public String getNextToken() {
        return nextToken;
    }

    @Override
    public String toString() {
        return "SnapshotListResult{snapshots=" + snapshots + ", nextToken='" + nextToken + "'}";
    }
}
