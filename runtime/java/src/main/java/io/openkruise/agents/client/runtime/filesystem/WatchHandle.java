package io.openkruise.agents.client.runtime.filesystem;

import io.openkruise.agents.client.runtime.utils.ConnectStreamReader;
import okhttp3.Response;

import java.io.Closeable;
import java.util.logging.Level;
import java.util.logging.Logger;

/**
 * WatchHandle represents a handle to a directory event stream being watched.
 * <p>
 * Stops watching and closes the underlying HTTP stream via {@link #stop()}.
 */
public class WatchHandle {
    private static final Logger LOG = Logger.getLogger(WatchHandle.class.getName());
    private final Closeable streamReader;
    private final Response streamingResponse;
    /** Cancels the HTTP call of the watch, interrupting an idle stream. */
    private final Runnable cancelAction;
    private volatile boolean stopped = false;

    public WatchHandle(Closeable streamReader, Response streamingResponse) {
        this(streamReader, streamingResponse, null);
    }

    public WatchHandle(Closeable streamReader, Response streamingResponse, Runnable cancelAction) {
        this.streamReader = streamReader;
        this.streamingResponse = streamingResponse;
        this.cancelAction = cancelAction;
    }

    /**
     * Stops watching the directory. The watch's {@code onExit} callback, if
     * any, is then called without an error.
     */
    public void stop() {
        if (!stopped) {
            // Set first, so the read thread sees the watch as stopped by
            // the caller and does not report the cancellation as an error.
            stopped = true;
            if (cancelAction != null) {
                try {
                    cancelAction.run();
                } catch (Exception e) {
                    LOG.log(Level.WARNING, "Error canceling watch stream", e);
                }
            }
            try {
                streamReader.close();
            } catch (Exception e) {
                LOG.log(Level.WARNING, "Error closing watch stream reader", e);
            } finally {
                if (streamingResponse != null) {
                    try {
                        streamingResponse.close();
                    } catch (Exception ignored) {
                    }
                }
            }
        }
    }

    public boolean isStopped() {
        return stopped;
    }

    public enum FilesystemEventType {
        CHMOD,
        CREATE,
        REMOVE,
        RENAME,
        WRITE
    }

    public static class FilesystemEvent {
        private final String name;
        private final FilesystemEventType type;

        public FilesystemEvent(String name, FilesystemEventType type) {
            this.name = name;
            this.type = type;
        }

        public String getName() {
            return name;
        }

        public FilesystemEventType getType() {
            return type;
        }

        @Override
        public String toString() {
            return String.format("FilesystemEvent{name='%s', type=%s}", name, type);
        }
    }
}
