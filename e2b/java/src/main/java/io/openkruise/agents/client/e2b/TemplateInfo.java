package io.openkruise.agents.client.e2b;

import com.google.gson.annotations.SerializedName;

import java.time.OffsetDateTime;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

/**
 * Immutable information about one template, as returned by {@link TemplateApi#list()}.
 * The fields mirror the JSON response of the management API; unknown fields are ignored.
 *
 * <p>The build status is kept as a plain string: it is an open set on the
 * server side (Kruise Agents reports {@code deleting} for a template that is
 * being deleted), not the closed enum of the generated API models.
 */
public final class TemplateInfo {

    @SerializedName("templateID")
    private final String templateID;

    @SerializedName("buildID")
    private final String buildID;

    @SerializedName("names")
    private final List<String> names;

    @SerializedName("public")
    private final boolean isPublic;

    @SerializedName("buildStatus")
    private final String buildStatus;

    @SerializedName("cpuCount")
    private final int cpuCount;

    @SerializedName("memoryMB")
    private final int memoryMB;

    @SerializedName("diskSizeMB")
    private final int diskSizeMB;

    @SerializedName("envdVersion")
    private final String envdVersion;

    @SerializedName("buildCount")
    private final int buildCount;

    @SerializedName("spawnCount")
    private final long spawnCount;

    @SerializedName("createdAt")
    private final OffsetDateTime createdAt;

    @SerializedName("updatedAt")
    private final OffsetDateTime updatedAt;

    @SerializedName("lastSpawnedAt")
    private final OffsetDateTime lastSpawnedAt;

    private TemplateInfo() {
        this.templateID = null;
        this.buildID = null;
        this.names = null;
        this.isPublic = false;
        this.buildStatus = null;
        this.cpuCount = 0;
        this.memoryMB = 0;
        this.diskSizeMB = 0;
        this.envdVersion = null;
        this.buildCount = 0;
        this.spawnCount = 0L;
        this.createdAt = null;
        this.updatedAt = null;
        this.lastSpawnedAt = null;
    }

    /** Returns the ID of the template. */
    public String getTemplateID() {
        return templateID;
    }

    /** Returns the ID of the build the template currently points to. */
    public String getBuildID() {
        return buildID;
    }

    /** Returns the full names of the template; empty when it has none. */
    public List<String> getNames() {
        return names != null
            ? Collections.unmodifiableList(new ArrayList<>(names))
            : Collections.<String>emptyList();
    }

    /** Returns whether the template is public. */
    public boolean isPublic() {
        return isPublic;
    }

    /** Returns the build status as reported by the server, e.g. {@code ready} or {@code deleting}. */
    public String getBuildStatus() {
        return buildStatus;
    }

    /** Returns the number of CPUs a sandbox created from the template gets. */
    public int getCpuCount() {
        return cpuCount;
    }

    /** Returns the memory a sandbox created from the template gets, in megabytes. */
    public int getMemoryMB() {
        return memoryMB;
    }

    /** Returns the disk size of a sandbox created from the template, in megabytes. */
    public int getDiskSizeMB() {
        return diskSizeMB;
    }

    /** Returns the version of envd running in sandboxes created from the template. */
    public String getEnvdVersion() {
        return envdVersion;
    }

    /** Returns the number of builds of the template. */
    public int getBuildCount() {
        return buildCount;
    }

    /** Returns how many sandboxes were created from the template. */
    public long getSpawnCount() {
        return spawnCount;
    }

    /** Returns when the template was created. */
    public OffsetDateTime getCreatedAt() {
        return createdAt;
    }

    /** Returns when the template was last updated. */
    public OffsetDateTime getUpdatedAt() {
        return updatedAt;
    }

    /** Returns when a sandbox was last created from the template, or null when never. */
    public OffsetDateTime getLastSpawnedAt() {
        return lastSpawnedAt;
    }

    @Override
    public String toString() {
        return "TemplateInfo{templateID='" + templateID + "', buildID='" + buildID + "', names=" + names
            + ", public=" + isPublic + ", buildStatus='" + buildStatus + "', cpuCount=" + cpuCount
            + ", memoryMB=" + memoryMB + ", diskSizeMB=" + diskSizeMB + ", envdVersion='" + envdVersion
            + "', buildCount=" + buildCount + ", spawnCount=" + spawnCount + ", createdAt=" + createdAt
            + ", updatedAt=" + updatedAt + ", lastSpawnedAt=" + lastSpawnedAt + "}";
    }
}
