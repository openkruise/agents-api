package io.openkruise.agents.client.e2b;

import com.google.gson.annotations.SerializedName;

import java.time.OffsetDateTime;

/**
 * Immutable information about one build of a template, as found in {@link TemplateDetail#getBuilds()}.
 * The fields mirror the JSON response of the management API; unknown fields are ignored.
 */
public final class TemplateBuild {

    @SerializedName("buildID")
    private final String buildID;

    @SerializedName("status")
    private final String status;

    @SerializedName("createdAt")
    private final OffsetDateTime createdAt;

    @SerializedName("updatedAt")
    private final OffsetDateTime updatedAt;

    @SerializedName("finishedAt")
    private final OffsetDateTime finishedAt;

    @SerializedName("cpuCount")
    private final int cpuCount;

    @SerializedName("memoryMB")
    private final int memoryMB;

    @SerializedName("diskSizeMB")
    private final Integer diskSizeMB;

    @SerializedName("envdVersion")
    private final String envdVersion;

    private TemplateBuild() {
        this.buildID = null;
        this.status = null;
        this.createdAt = null;
        this.updatedAt = null;
        this.finishedAt = null;
        this.cpuCount = 0;
        this.memoryMB = 0;
        this.diskSizeMB = null;
        this.envdVersion = null;
    }

    /** Returns the ID of the build. */
    public String getBuildID() {
        return buildID;
    }

    /** Returns the build status as reported by the server, e.g. {@code ready}, {@code error} or {@code deleting}. */
    public String getStatus() {
        return status;
    }

    /** Returns when the build was started. */
    public OffsetDateTime getCreatedAt() {
        return createdAt;
    }

    /** Returns when the build was last updated. */
    public OffsetDateTime getUpdatedAt() {
        return updatedAt;
    }

    /** Returns when the build finished, or null while it is still running. */
    public OffsetDateTime getFinishedAt() {
        return finishedAt;
    }

    /** Returns the number of CPUs a sandbox created from the build gets. */
    public int getCpuCount() {
        return cpuCount;
    }

    /** Returns the memory a sandbox created from the build gets, in megabytes. */
    public int getMemoryMB() {
        return memoryMB;
    }

    /** Returns the disk size of a sandbox created from the build, in megabytes, or null when not reported. */
    public Integer getDiskSizeMB() {
        return diskSizeMB;
    }

    /** Returns the version of envd running in sandboxes created from the build. */
    public String getEnvdVersion() {
        return envdVersion;
    }

    @Override
    public String toString() {
        return "TemplateBuild{buildID='" + buildID + "', status='" + status + "', createdAt=" + createdAt
            + ", updatedAt=" + updatedAt + ", finishedAt=" + finishedAt + ", cpuCount=" + cpuCount
            + ", memoryMB=" + memoryMB + ", diskSizeMB=" + diskSizeMB + ", envdVersion='" + envdVersion + "'}";
    }
}
