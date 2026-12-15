package io.openkruise.agents.client.e2b;

/**
 * Describes a volume on the control plane (official: VolumeInfo): its ID and
 * the name it was created with.
 */
public class VolumeInfo {

    private final String volumeID;
    private final String name;

    public VolumeInfo(String volumeID, String name) {
        this.volumeID = volumeID;
        this.name = name;
    }

    /** Returns the volume ID, the only identifier the Agents server looks volumes up by. */
    public String getVolumeID() {
        return volumeID;
    }

    /** Returns the volume name given at creation. */
    public String getName() {
        return name;
    }

    @Override
    public String toString() {
        return "VolumeInfo{volumeID='" + volumeID + "', name='" + name + "'}";
    }
}
