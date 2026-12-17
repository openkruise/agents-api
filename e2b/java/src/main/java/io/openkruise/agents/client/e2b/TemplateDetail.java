package io.openkruise.agents.client.e2b;

import com.google.gson.annotations.SerializedName;

import java.time.OffsetDateTime;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

/**
 * Immutable information about a template together with its builds, as returned by
 * {@link TemplateApi#getInfo(String)}.
 * The fields mirror the JSON response of the management API; unknown fields are ignored.
 */
public final class TemplateDetail {

    @SerializedName("templateID")
    private final String templateID;

    @SerializedName("names")
    private final List<String> names;

    @SerializedName("public")
    private final boolean isPublic;

    @SerializedName("spawnCount")
    private final long spawnCount;

    @SerializedName("createdAt")
    private final OffsetDateTime createdAt;

    @SerializedName("updatedAt")
    private final OffsetDateTime updatedAt;

    @SerializedName("lastSpawnedAt")
    private final OffsetDateTime lastSpawnedAt;

    @SerializedName("builds")
    private final List<TemplateBuild> builds;

    private TemplateDetail() {
        this.templateID = null;
        this.names = null;
        this.isPublic = false;
        this.spawnCount = 0L;
        this.createdAt = null;
        this.updatedAt = null;
        this.lastSpawnedAt = null;
        this.builds = null;
    }

    /** Returns the ID of the template. */
    public String getTemplateID() {
        return templateID;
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

    /** Returns the builds of the template; empty when it reports none. */
    public List<TemplateBuild> getBuilds() {
        return builds != null
            ? Collections.unmodifiableList(new ArrayList<>(builds))
            : Collections.<TemplateBuild>emptyList();
    }

    @Override
    public String toString() {
        return "TemplateDetail{templateID='" + templateID + "', names=" + names + ", public=" + isPublic
            + ", spawnCount=" + spawnCount + ", createdAt=" + createdAt + ", updatedAt=" + updatedAt
            + ", lastSpawnedAt=" + lastSpawnedAt + ", builds=" + builds + "}";
    }
}
