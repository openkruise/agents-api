package io.openkruise.agents.client.runtime.filesystem;

import com.google.protobuf.util.JsonFormat;
import io.openkruise.agents.client.runtime.EnvdMethods;
import io.openkruise.agents.client.runtime.RuntimeConfig;
import io.openkruise.agents.client.runtime.envd.filesystem.*;
import io.openkruise.agents.client.runtime.exceptions.SandboxException;
import io.openkruise.agents.client.runtime.utils.ConnectStreamReader;
import io.openkruise.agents.client.runtime.utils.MessageStream;
import okhttp3.Call;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.Response;
import okhttp3.ResponseBody;

import java.io.BufferedReader;
import java.io.FilterInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.Reader;
import java.net.HttpURLConnection;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.ScheduledFuture;
import java.util.concurrent.ScheduledThreadPoolExecutor;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.Consumer;
import java.util.logging.Level;
import java.util.logging.Logger;

/**
 * Filesystem provides filesystem operation functionality within the sandbox.
 * <p>
 * All implemented based on OkHttp + Connect Protocol, without depending on gRPC.
 */
public class Filesystem {
    private static final Logger LOG = Logger.getLogger(Filesystem.class.getName());
    private static final JsonFormat.Parser PROTO_PARSER = JsonFormat.parser().ignoringUnknownFields();
    /**
     * Bounds the wait for a watch to start (WatchOptions.requestTimeoutMs); a
     * task is scheduled per watch and cancelled once the start event arrived.
     */
    private static final ScheduledThreadPoolExecutor WATCH_START_SCHEDULER = createWatchdogScheduler();
    private final String sandboxID;
    private final RuntimeConfig config;
    private final OkHttpClient httpClient;
    private final OkHttpClient streamingClient;
    /** Tracks active WatchHandles so they can be closed when the client shuts down (M5). */
    private final Set<WatchHandle> activeWatchHandles =
        ConcurrentHashMap.newKeySet();

    private static ScheduledThreadPoolExecutor createWatchdogScheduler() {
        ScheduledThreadPoolExecutor scheduler = new ScheduledThreadPoolExecutor(1, runnable -> {
            Thread thread = new Thread(runnable, "filesystem-watch-watchdog");
            thread.setDaemon(true);
            return thread;
        });
        scheduler.setRemoveOnCancelPolicy(true);
        return scheduler;
    }

    public Filesystem(String sandboxID, RuntimeConfig config, OkHttpClient httpClient, OkHttpClient streamingClient) {
        this.sandboxID = Objects.requireNonNull(sandboxID, "sandboxID cannot be null");
        this.config = Objects.requireNonNull(config, "RuntimeConfig cannot be null");
        this.httpClient = Objects.requireNonNull(httpClient, "httpClient cannot be null");
        this.streamingClient = Objects.requireNonNull(streamingClient, "streamingClient cannot be null");
    }

    /**
     * List entries in a directory.
     *
     * @param path path to the directory
     * @return list of entries in the directory
     */
    public List<EntryInfo> listDir(String path) {
        if (path == null || path.trim().isEmpty()) {
            throw new IllegalArgumentException("Path cannot be null or empty");
        }
        return listDir(path, 1);
    }

    /**
     * List entries in a directory with specified depth.
     *
     * @param path  path to the directory
     * @param depth depth of the directory to list
     * @return list of entries in the directory
     */
    public List<EntryInfo> listDir(String path, int depth) {
        if (path == null || path.trim().isEmpty()) {
            throw new IllegalArgumentException("Path cannot be null or empty");
        }
        if (depth < 1) {
            throw new IllegalArgumentException("Depth must be at least 1");
        }

        ListDirRequest params = ListDirRequest.newBuilder().setPath(path).setDepth(depth).build();
        Request request = config.buildHttpRequest(EnvdMethods.FILESYSTEM_SERVICE, EnvdMethods.FS_LIST_DIR, params, sandboxID);

        try (Response response = httpClient.newCall(request).execute()) {
            if (!response.isSuccessful()) {
                throw new IOException("ListDir HTTP request failed: " + response.code() + " " + response.message());
            }

            Reader reader = response.body().charStream();
            ListDirResponse.Builder builder = ListDirResponse.newBuilder();
            PROTO_PARSER.merge(reader, builder);
            ListDirResponse listDirResponse = builder.build();

            List<EntryInfo> entries = new ArrayList<>(listDirResponse.getEntriesCount());
            for (io.openkruise.agents.client.runtime.envd.filesystem.EntryInfo entry :
                listDirResponse.getEntriesList()) {
                entries.add(toEntryInfo(entry));
            }
            return entries;
        } catch (Exception e) {
            throw new RuntimeException("Failed to listDir", e);
        }
    }

    /**
     * Create a new directory and all directories along the way if needed on the specified path.
     *
     * @param path path to a new directory
     * @return true if the directory was created, false if it already exists
     */
    public boolean makeDir(String path) {
        MakeDirRequest params = MakeDirRequest.newBuilder()
            .setPath(path)
            .build();

        Request request = config.buildHttpRequest(EnvdMethods.FILESYSTEM_SERVICE, EnvdMethods.FS_MAKE_DIR, params, sandboxID);

        try (Response response = httpClient.newCall(request).execute()) {
            if (!response.isSuccessful()) {
                throw new IOException("MakeDir HTTP request failed: " + response.code() + " " + response.message());
            }
            return response.isSuccessful();
        } catch (Exception e) {
            throw new RuntimeException("Failed to makeDir", e);
        }
    }

    /**
     * Rename a file or directory.
     *
     * @param oldPath path to the file or directory to rename
     * @param newPath new path for the file or directory
     * @return information about renamed file or directory
     * @deprecated use {@link #rename(String, String)}, which returns the
     *             information of the renamed entry; this alias only reports
     *             whether the request succeeded
     */
    @Deprecated
    public boolean move(String oldPath, String newPath) {
        return rename(oldPath, newPath) != null;
    }

    /**
     * Renames (moves) a file or directory and returns information about the
     * renamed entry.
     *
     * @param oldPath path to the file or directory to rename
     * @param newPath new path for the file or directory
     * @return information about the renamed file or directory; an empty
     *         EntryInfo when the runtime reports none, as in the official E2B
     *         Python SDK 2.68.0
     */
    public EntryInfo rename(String oldPath, String newPath) {
        MoveRequest params = MoveRequest.newBuilder()
            .setSource(oldPath)
            .setDestination(newPath)
            .build();

        Request request = config.buildHttpRequest(EnvdMethods.FILESYSTEM_SERVICE, EnvdMethods.FS_MOVE, params, sandboxID);

        MoveResponse moveResponse;
        try (Response response = httpClient.newCall(request).execute()) {
            if (!response.isSuccessful()) {
                throw new IOException("Move HTTP request failed: " + response.code() + " " + response.message());
            }

            Reader reader = response.body().charStream();
            MoveResponse.Builder builder = MoveResponse.newBuilder();
            PROTO_PARSER.merge(reader, builder);
            moveResponse = builder.build();
        } catch (Exception e) {
            throw new RuntimeException("Failed to rename", e);
        }
        // As in the official E2B Python SDK 2.68.0, a response without
        // information about the renamed entry yields an empty EntryInfo
        // rather than an error.
        return toEntryInfo(moveResponse.getEntry());
    }

    /**
     * Remove a file or directory.
     *
     * @param path path to a file or directory
     */
    public boolean remove(String path) {
        RemoveRequest params = RemoveRequest.newBuilder()
            .setPath(path)
            .build();

        Request request = config.buildHttpRequest(EnvdMethods.FILESYSTEM_SERVICE, EnvdMethods.FS_REMOVE, params, sandboxID);

        try (Response response = httpClient.newCall(request).execute()) {
            if (!response.isSuccessful()) {
                throw new IOException("Remove HTTP request failed: " + response.code() + " " + response.message());
            }
            return response.isSuccessful();
        } catch (Exception e) {
            throw new RuntimeException("Failed to remove", e);
        }
    }

    /**
     * Check if a file or a directory exists.
     *
     * @param path path to a file or a directory
     * @return true if the file or directory exists, false otherwise
     */
    public boolean exists(String path) {
        StatRequest params = StatRequest.newBuilder()
            .setPath(path)
            .build();

        Request request = config.buildHttpRequest(EnvdMethods.FILESYSTEM_SERVICE, EnvdMethods.FS_STAT, params, sandboxID);

        try (Response response = httpClient.newCall(request).execute()) {
            if (response.code() == HttpURLConnection.HTTP_NOT_FOUND) {
                return false;
            }
            if (!response.isSuccessful()) {
                throw new IOException("Stat HTTP request failed: " + response.code() + " " + response.message());
            }
            return response.isSuccessful();
        } catch (Exception e) {
            throw new RuntimeException("Failed to check if file exists: " + path, e);
        }
    }

    /**
     * Get information about a file or directory.
     *
     * @param path path to a file or directory
     * @return information about the file or directory; an empty EntryInfo
     *         when the runtime reports none, as in the official E2B Python
     *         SDK 2.68.0
     */
    public EntryInfo getInfo(String path) {
        StatRequest params = StatRequest.newBuilder()
            .setPath(path)
            .build();

        Request request = config.buildHttpRequest(EnvdMethods.FILESYSTEM_SERVICE, EnvdMethods.FS_STAT, params, sandboxID);

        StatResponse statResponse;
        try (Response response = httpClient.newCall(request).execute()) {
            if (!response.isSuccessful()) {
                throw new IOException("Stat HTTP request failed: " + response.code() + " " + response.message());
            }

            Reader reader = response.body().charStream();
            StatResponse.Builder builder = StatResponse.newBuilder();
            PROTO_PARSER.merge(reader, builder);
            statResponse = builder.build();
        } catch (Exception e) {
            throw new RuntimeException("Failed to get file info: " + path, e);
        }
        // As in the official E2B Python SDK 2.68.0, a response without file
        // information yields an empty EntryInfo rather than an error.
        return toEntryInfo(statResponse.getEntry());
    }

    /**
     * Reads file content and returns byte array.
     * An optional user can be provided to run the operation as that user.
     * When omitted, no username is sent and envd runs the operation as its
     * configured default user (official E2B semantics).
     *
     * @param path file path
     * @return file content
     */
    public byte[] read(String path) {
        return read(path, null);
    }

    /**
     * Reads file content and returns byte array.
     * An optional user can be provided to run the operation as that user.
     * When omitted, no username is sent and envd runs the operation as its
     * configured default user (official E2B semantics).
     *
     * @param path file path
     * @param user username executing the operation; null/empty omits it
     * @return file content
     */
    public byte[] read(String path, String user) {
        Request request = buildFileReadRequest(path, user);
        try (Response response = httpClient.newCall(request).execute()) {
            if (response.code() == HttpURLConnection.HTTP_NOT_FOUND) {
                throw new RuntimeException("File not found: " + path);
            }
            if (!response.isSuccessful()) {
                String body = "";
                try {
                    if (response.body() != null) {
                        body = response.body().string();
                    }
                } catch (IOException ignored) {
                }
                throw new IOException("Read file failed (status " + response.code() + "): " + body);
            }
            final ResponseBody responseBody = response.body();
            if (responseBody == null) {
                throw new IOException("Read file failed: empty response body for " + path);
            }
            return responseBody.bytes();
        } catch (IOException e) {
            throw new RuntimeException("Failed to read file: " + path, e);
        }
    }

    /**
     * Reads file content and returns string (UTF-8).
     * An optional user can be provided to run the operation as that user.
     * When omitted, no username is sent and envd runs the operation as its
     * configured default user (official E2B semantics).
     *
     * @param path file path
     * @return file content as string
     */
    public String readText(String path) {
        return new String(read(path), StandardCharsets.UTF_8);
    }

    /**
     * Reads file content and returns string (UTF-8).
     * An optional user can be provided to run the operation as that user.
     * When omitted, no username is sent and envd runs the operation as its
     * configured default user (official E2B semantics).
     *
     * @param path file path
     * @param user username executing the operation; null/empty omits it
     * @return file content as string
     */
    public String readText(String path, String user) {
        return new String(read(path, user), StandardCharsets.UTF_8);
    }

    /**
     * Opens a streaming InputStream to file content for memory-efficient reading of large files.
     * The returned InputStream must be closed by the caller after reading to release HTTP resources.
     * <p>
     * Unlike {@link #read(String)} which loads the entire file into a {@code byte[]},
     * this method streams the HTTP response body, keeping memory usage constant
     * regardless of file size.
     * An optional user can be provided to run the operation as that user.
     * When omitted, no username is sent and envd runs the operation as its
     * configured default user (official E2B semantics).
     *
     * @param path file path
     * @return InputStream of file content; must be closed by the caller
     */
    public InputStream readStream(String path) {
        return readStream(path, null);
    }

    /**
     * Opens a streaming InputStream to file content for memory-efficient reading of large files.
     * The returned InputStream must be closed by the caller after reading to release HTTP resources.
     * An optional user can be provided to run the operation as that user.
     * When omitted, no username is sent and envd runs the operation as its
     * configured default user (official E2B semantics).
     *
     * @param path file path
     * @param user username executing the operation; null/empty omits it
     * @return InputStream of file content; must be closed by the caller
     */
    public InputStream readStream(String path, String user) {
        Request request = buildFileReadRequest(path, user);

        try {
            final Response response = streamingClient.newCall(request).execute();

            if (response.code() == HttpURLConnection.HTTP_NOT_FOUND) {
                response.close();
                throw new RuntimeException("File not found: " + path);
            }
            if (!response.isSuccessful()) {
                String body = "";
                try {
                    if (response.body() != null) {
                        body = response.body().string();
                    }
                } catch (IOException ignored) {
                } finally {
                    response.close();
                }
                throw new IOException("Read file failed (status " + response.code() + "): " + body);
            }

            final ResponseBody responseBody = response.body();
            if (responseBody == null) {
                response.close();
                throw new IOException("Read file failed: empty response body for " + path);
            }
            final InputStream rawStream = responseBody.byteStream();
            // Wrap so that closing the InputStream also closes the underlying OkHttp Response
            return new FilterInputStream(rawStream) {
                @Override
                public void close() throws IOException {
                    try {
                        super.close();
                    } finally {
                        response.close();
                    }
                }
            };
        } catch (IOException e) {
            throw new RuntimeException("Failed to read file: " + path, e);
        }
    }

    /**
     * Opens a BufferedReader for streaming text content of a file (UTF-8),
     * suitable for reading large text files line by line without loading the
     * entire content into memory.
     * The returned Reader must be closed by the caller after reading.
     * An optional user can be provided to run the operation as that user.
     * When omitted, no username is sent and envd runs the operation as its
     * configured default user (official E2B semantics).
     *
     * @param path file path
     * @return BufferedReader of file content; must be closed by the caller
     */
    public BufferedReader readTextStream(String path) {
        return readTextStream(path, null);
    }

    /**
     * Opens a BufferedReader for streaming text content of a file (UTF-8).
     * The returned Reader must be closed by the caller after reading.
     * An optional user can be provided to run the operation as that user.
     * When omitted, no username is sent and envd runs the operation as its
     * configured default user (official E2B semantics).
     *
     * @param path file path
     * @param user username executing the operation; null/empty omits it
     * @return BufferedReader of file content; must be closed by the caller
     */
    public BufferedReader readTextStream(String path, String user) {
        return new BufferedReader(
            new InputStreamReader(readStream(path, user), StandardCharsets.UTF_8));
    }

    /**
     * Writes file content. Creates the file if it doesn't exist, overwrites if it does.
     * Parent directories are created automatically if they don't exist.
     * An optional user can be provided to run the operation as that user.
     * When omitted, no username is sent and envd runs the operation as its
     * configured default user (official E2B semantics).
     *
     * @param path file path
     * @param data file content
     * @return write result information
     */
    public WriteInfo write(String path, byte[] data) {
        return write(path, data, null);
    }

    /**
     * Writes file content. Creates the file if it doesn't exist, overwrites if it does.
     * An optional user can be provided to run the operation as that user.
     * When omitted, no username is sent and envd runs the operation as its
     * configured default user (official E2B semantics).
     *
     * @param path file path
     * @param data file content
     * @param user username executing the operation; null/empty omits it
     * @return write result information
     */
    public WriteInfo write(String path, byte[] data, String user) {
        if (path == null || path.trim().isEmpty()) {
            throw new IllegalArgumentException("Path cannot be null or empty");
        }
        if (data == null) {
            throw new IllegalArgumentException("Data cannot be null");
        }

        // Official E2B semantics: a username is sent only when explicitly
        // provided; without one envd runs the operation as its configured
        // default user. (The official SDKs also send "user" for envd < 0.4.0,
        // which never had a default user; the envd versions supported here
        // all do, so that legacy fallback is intentionally not implemented.)
        String baseUrl = config.getSandboxURL(sandboxID);
        StringBuilder fileUrl = new StringBuilder(baseUrl)
            .append(EnvdMethods.FILES_ROUTE)
            .append("?path=").append(urlEncode(path));
        if (user != null && !user.isEmpty()) {
            fileUrl.append("&username=").append(urlEncode(user));
        }

        // Build multipart/form-data request body
        okhttp3.MultipartBody requestBody = new okhttp3.MultipartBody.Builder()
            .setType(okhttp3.MultipartBody.FORM)
            .addFormDataPart("file", path,
                okhttp3.RequestBody.create(data, okhttp3.MediaType.get("application/octet-stream")))
            .build();

        Request request = new Request.Builder()
            .url(fileUrl.toString())
            .post(requestBody)
            .build();
        request = addSandboxHeaders(request);

        try (Response response = httpClient.newCall(request).execute()) {
            if (response.code() != HttpURLConnection.HTTP_OK
                && response.code() != HttpURLConnection.HTTP_CREATED) {
                String body = response.body() != null ? response.body().string() : "";
                throw new IOException("Write file failed (status " + response.code() + "): " + body);
            }

            // Try to parse response
            String respBody = response.body() != null ? response.body().string() : "";
            if (!respBody.isEmpty()) {
                try {
                    com.google.gson.JsonArray arr = com.google.gson.JsonParser.parseString(respBody).getAsJsonArray();
                    if (arr.size() > 0) {
                        com.google.gson.JsonObject obj = arr.get(0).getAsJsonObject();
                        return new WriteInfo(
                            obj.has("path") ? obj.get("path").getAsString() : path,
                            obj.has("type") ? obj.get("type").getAsString() : "file");
                    }
                } catch (Exception e) {
                    LOG.log(Level.FINE, "Failed to parse write response for " + path + ", falling back to basic info", e);
                }
            }
            return new WriteInfo(path, "file");
        } catch (IOException e) {
            throw new RuntimeException("Failed to write file: " + path, e);
        }
    }

    /**
     * Writes text content to file (UTF-8).
     * An optional user can be provided to run the operation as that user.
     * When omitted, no username is sent and envd runs the operation as its
     * configured default user (official E2B semantics).
     *
     * @param path    file path
     * @param content text content
     * @return write result information
     */
    public WriteInfo writeText(String path, String content) {
        return write(path, content.getBytes(StandardCharsets.UTF_8));
    }

    /**
     * Writes text content to file (UTF-8).
     *
     * @param path    file path
     * @param content text content
     * @param user    username executing the operation; null/empty omits it
     * @return write result information
     */
    public WriteInfo writeText(String path, String content, String user) {
        return write(path, content.getBytes(StandardCharsets.UTF_8), user);
    }

    // ======================== Directory watching ========================

    /**
     * Start watching a directory for filesystem events, with the default
     * limits (the watch ends after {@link RuntimeConfig#DEFAULT_STREAM_TIMEOUT_MS}).
     *
     * @param path    path to directory to watch
     * @param onEvent callback to call when an event in the directory occurs
     * @return WatchHandle object for stopping watching directory
     */
    public WatchHandle watchDir(String path, Consumer<WatchHandle.FilesystemEvent> onEvent) {
        return watchDir(path, false, onEvent);
    }

    /**
     * Start watching a directory for filesystem events, with the default time
     * limit ({@link RuntimeConfig#DEFAULT_STREAM_TIMEOUT_MS}).
     *
     * @param path      path to directory to watch
     * @param recursive whether to watch subdirectories recursively
     * @param onEvent   callback to call when an event in the directory occurs
     * @return WatchHandle object for stopping watching directory
     */
    public WatchHandle watchDir(String path, boolean recursive, Consumer<WatchHandle.FilesystemEvent> onEvent) {
        return watchDir(path, new WatchOptions().recursive(recursive).onEvent(onEvent));
    }

    /**
     * Start watching a directory and call the options' {@code onEvent} for
     * each change in it, from a background thread, until the watch ends: when
     * {@link WatchHandle#stop()} is called, when the options' time limit
     * expires, or when the stream fails. The options' {@code onExit} reports
     * how it ended.
     * <p>
     * The returned handle is ready: the runtime has confirmed the watch.
     * Events of a kind this SDK does not know are skipped, like in the
     * official E2B SDK.
     *
     * @param path    path to directory to watch
     * @param options the options of the watch
     * @return WatchHandle object for stopping watching directory
     */
    public WatchHandle watchDir(String path, WatchOptions options) {
        if (path == null || path.trim().isEmpty()) {
            throw new IllegalArgumentException("Path cannot be null or empty");
        }
        if (options == null) {
            throw new IllegalArgumentException("Options cannot be null");
        }
        WatchDirRequest watchReq = WatchDirRequest.newBuilder()
            .setPath(path).setRecursive(options.isRecursive()).build();

        // The runtime sends keepalives on the watch stream so that an idle
        // watch is not dropped by a proxy in between.
        Map<String, String> extraHeaders = new HashMap<>();
        extraHeaders.put(RuntimeConfig.KEEPALIVE_PING_INTERVAL_HEADER,
            RuntimeConfig.KEEPALIVE_PING_INTERVAL_HEADER_VALUE);

        // Initiate request via Connect Protocol Server-Streaming
        Request httpRequest = config.buildStreamingRequest(EnvdMethods.FILESYSTEM_SERVICE,
            EnvdMethods.FS_WATCH_DIR, watchReq, sandboxID, extraHeaders);
        Call call = streamingClient.newCall(httpRequest);
        // Overall limit of the watch (WatchOptions.timeoutMs): unset
        // defaults to 60s like the official E2B SDK, zero means no limit. On
        // timeout OkHttp cancels the call and the watch ends with the
        // timeout error reported to onExit.
        long timeoutMs = options.getTimeoutMs() == null
            ? RuntimeConfig.DEFAULT_STREAM_TIMEOUT_MS : options.getTimeoutMs();
        if (timeoutMs > 0) {
            call.timeout().timeout(timeoutMs, TimeUnit.MILLISECONDS);
        }
        // The wait for the watch to start is bounded by the request timeout
        // (WatchOptions.requestTimeoutMs, else the client-level value), and
        // only that wait: the watchdog is disarmed once the start event
        // arrived. Zero disables the wait.
        long requestTimeoutMs = options.getRequestTimeoutMs() != null
            ? options.getRequestTimeoutMs() : config.getRequestTimeoutMs();
        String requestTimeoutSource = options.getRequestTimeoutMs() != null
            ? "WatchOptions.requestTimeoutMs" : "client-level request timeout";
        AtomicBoolean watchdogFired = new AtomicBoolean(false);
        ScheduledFuture<?> requestWatchdog = requestTimeoutMs > 0
            ? WATCH_START_SCHEDULER.schedule(() -> {
                watchdogFired.set(true);
                call.cancel();
            }, requestTimeoutMs, TimeUnit.MILLISECONDS)
            : null;

        Response response;
        try {
            // noinspection WithSSRFCheckingInspection
            response = call.execute();
        } catch (IOException e) {
            disarm(requestWatchdog);
            if (watchdogFired.get()) {
                throw new SandboxException(watchStartTimeoutMessage(requestTimeoutMs, requestTimeoutSource), e);
            }
            // The overall limit (armed on the call) may be shorter than the
            // wait for the start event.
            if (timeoutMs > 0 && call.isCanceled()) {
                throw new SandboxException(watchTimedOutMessage(timeoutMs), e);
            }
            throw new SandboxException("Failed to watch directory", e);
        }
        if (!response.isSuccessful()) {
            disarm(requestWatchdog);
            String msg = "WatchDir HTTP request failed: " + response.code() + " " + response.message();
            response.close();
            throw new SandboxException(msg);
        }

        InputStream responseStream = response.body().byteStream();
        ConnectStreamReader<WatchDirResponse> streamReader =
            new ConnectStreamReader<>(responseStream, WatchDirResponse.parser());

        boolean handedOff = false;
        try {
            // Wait for the start event: the runtime confirms the watch with
            // it, so the returned handle is ready.
            if (!streamReader.hasNext()) {
                if (watchdogFired.get()) {
                    throw new SandboxException(watchStartTimeoutMessage(requestTimeoutMs, requestTimeoutSource),
                        streamReader.getLastError());
                }
                String trailerError = streamReader.getTrailerError();
                if (timeoutMs > 0 && call.isCanceled()) {
                    throw new SandboxException(watchTimedOutMessage(timeoutMs), streamReader.getLastError());
                }
                throw new SandboxException("Failed to watch directory: "
                    + (trailerError != null ? trailerError : "no response from server"));
            }
            WatchDirResponse firstEvent = streamReader.next();
            if (!firstEvent.hasStart()) {
                throw new SandboxException("Failed to watch directory: expected start event");
            }

            // Ownership handoff: once handedOff is set the finally block no
            // longer closes the stream — the handle and its background
            // thread take it over.
            WatchHandle handle = new WatchHandle(streamReader, response, call::cancel);
            // Tracked before the thread starts, so a concurrent
            // closeAllWatchHandles cannot miss a watch it should stop.
            activeWatchHandles.add(handle);
            Thread watchThread = new Thread(
                () -> readWatchStream(handle, streamReader, call, path, options, timeoutMs),
                "watchDir-" + path);
            watchThread.setDaemon(true);
            watchThread.start();
            handedOff = true;
            return handle;
        } finally {
            // Close exactly once on every failure path. Also disarm the
            // request watchdog so it never fires mid-stream (null when the
            // wait was disabled).
            if (!handedOff) {
                streamReader.close();
                response.close();
            }
            disarm(requestWatchdog);
        }
    }

    /** Dispatches the watch events until the stream ends, then reports how
     * it ended to the options' onExit — with null after WatchHandle.stop or
     * a clean end of the stream, else with the error that ended it. It is
     * the only reader of the stream. Package-private so the stop race can
     * be staged with a stream of the test's choosing. */
    void readWatchStream(WatchHandle handle, MessageStream<WatchDirResponse> streamReader,
                         Call call, String path, WatchOptions options, long timeoutMs) {
        SandboxException exit = null;
        try {
            while (streamReader.hasNext()) {
                WatchDirResponse watchResponse = streamReader.next();
                // WatchDirResponse is oneof event { StartEvent, FilesystemEvent, KeepAlive }
                if (!watchResponse.hasFilesystem() || options.getOnEvent() == null) {
                    // Ignore start and keepalive events
                    continue;
                }
                FilesystemEvent fsEvent = watchResponse.getFilesystem();
                WatchHandle.FilesystemEventType eventType = mapEventType(fsEvent.getType());
                if (eventType == null) {
                    // An event type this SDK does not know: skipped.
                    continue;
                }
                options.getOnEvent().accept(new WatchHandle.FilesystemEvent(fsEvent.getName(), eventType));
            }
        } catch (Exception e) {
            // A read error after stop() is the clean end stop() asks for, not
            // a failure: stop() closes the reader, and a read thread that was
            // outside read() at that moment (e.g. dispatching an onEvent
            // callback) can re-enter a closed okio source and get its
            // "closed" IllegalStateException — which hasNext() does not
            // catch. Checked here like in the finally branch below.
            if (!handle.isStopped()) {
                exit = new SandboxException("Error while reading the directory events", e);
            }
        } finally {
            try {
                streamReader.close();
            } catch (IOException ignored) {
                // Resource cleanup of a stream that already ended.
            }
            if (exit == null && !handle.isStopped()) {
                IOException lastError = streamReader.getLastError();
                String trailerError = streamReader.getTrailerError();
                // By this point the request watchdog is disarmed, so a
                // canceled call can only be the overall watch timeout
                // (a stop is filtered out by the handle's flag above).
                if (lastError != null && timeoutMs > 0 && call.isCanceled()) {
                    exit = new SandboxException(watchTimedOutMessage(timeoutMs), lastError);
                } else if (lastError != null) {
                    String message = lastError.getMessage();
                    exit = new SandboxException("Watch directory stream failed: "
                        + (message != null ? message : lastError.getClass().getSimpleName()), lastError);
                } else if (trailerError != null) {
                    exit = new SandboxException("Watch directory stream failed: " + trailerError);
                }
            }
            activeWatchHandles.remove(handle);
            if (options.getOnExit() != null) {
                try {
                    options.getOnExit().accept(exit);
                } catch (Exception e) {
                    // Like the official E2B SDK, an onExit callback that
                    // throws must not break the watch's shutdown.
                    LOG.log(Level.WARNING, "Watch directory onExit callback failed for path: " + path, e);
                }
            }
        }
    }

    private static void disarm(ScheduledFuture<?> watchdog) {
        if (watchdog != null) {
            watchdog.cancel(false);
        }
    }

    private static String watchTimedOutMessage(long timeoutMs) {
        return "Timed out after " + timeoutMs + "ms (WatchOptions.timeoutMs)";
    }

    private static String watchStartTimeoutMessage(long requestTimeoutMs, String source) {
        return "Timed out after " + requestTimeoutMs + "ms waiting for the watch to start ("
            + source + ")";
    }

    /**
     * Stops all active directory watches and clears the tracking set.
     * Called by {@link io.openkruise.agents.client.runtime.RuntimeClient#close()} before config shutdown.
     */
    public void closeAllWatchHandles() {
        for (WatchHandle handle : activeWatchHandles) {
            try {
                handle.stop();
            } catch (Exception e) {
                LOG.log(Level.WARNING, "Error stopping watch handle during shutdown", e);
            }
        }
        activeWatchHandles.clear();
    }

    /** Maps an event type of the runtime; returns null for one this SDK does
     * not know. */
    private WatchHandle.FilesystemEventType mapEventType(EventType eventType) {
        switch (eventType) {
            case EVENT_TYPE_CHMOD:
                return WatchHandle.FilesystemEventType.CHMOD;
            case EVENT_TYPE_CREATE:
                return WatchHandle.FilesystemEventType.CREATE;
            case EVENT_TYPE_REMOVE:
                return WatchHandle.FilesystemEventType.REMOVE;
            case EVENT_TYPE_RENAME:
                return WatchHandle.FilesystemEventType.RENAME;
            case EVENT_TYPE_WRITE:
                return WatchHandle.FilesystemEventType.WRITE;
            default:
                return null;
        }
    }

    /** Options for {@link #watchDir(String, WatchOptions)}. */
    public static class WatchOptions {
        private boolean recursive;
        private Long timeoutMs;
        private Long requestTimeoutMs;
        private Consumer<WatchHandle.FilesystemEvent> onEvent;
        private Consumer<SandboxException> onExit;

        /** Sets whether to also watch the subdirectories of the directory. */
        public WatchOptions recursive(boolean recursive) {
            this.recursive = recursive;
            return this;
        }

        /**
         * Sets the maximum duration in milliseconds of the watch, from the
         * moment it is started. Once it expires the watch ends and
         * {@link #onExit(Consumer)} is called with the timeout error. Unset
         * uses the default of 60 seconds, like the official E2B SDK; zero
         * means no limit.
         */
        public WatchOptions timeoutMs(long timeoutMs) {
            if (timeoutMs < 0) {
                throw new IllegalArgumentException("Timeout must not be negative (zero means no limit)");
            }
            this.timeoutMs = timeoutMs;
            return this;
        }

        /**
         * Sets the time limit in milliseconds for waiting for the watch to
         * start — the wait until the runtime confirms with a start event.
         * Once the start event arrives the limit is disarmed and does not
         * restrict how long the watch may keep running afterwards. Zero
         * disables the wait; when unset, falls back to the client-level
         * request timeout (60s by default).
         */
        public WatchOptions requestTimeoutMs(long requestTimeoutMs) {
            if (requestTimeoutMs < 0) {
                throw new IllegalArgumentException("RequestTimeout must not be negative (zero disables the wait)");
            }
            this.requestTimeoutMs = requestTimeoutMs;
            return this;
        }

        /** Sets the callback receiving each event of the watched directory,
         * as it arrives. It is invoked on the watch's read thread. */
        public WatchOptions onEvent(Consumer<WatchHandle.FilesystemEvent> onEvent) {
            this.onEvent = onEvent;
            return this;
        }

        /** Sets the callback called exactly once when the watch has ended:
         * with the error that ended it, or with null after
         * {@link WatchHandle#stop()} or a clean end of the stream. It is
         * invoked on the watch's read thread, after the last event. */
        public WatchOptions onExit(Consumer<SandboxException> onExit) {
            this.onExit = onExit;
            return this;
        }

        public boolean isRecursive() {
            return recursive;
        }

        public Long getTimeoutMs() {
            return timeoutMs;
        }

        public Long getRequestTimeoutMs() {
            return requestTimeoutMs;
        }

        public Consumer<WatchHandle.FilesystemEvent> getOnEvent() {
            return onEvent;
        }

        public Consumer<SandboxException> getOnExit() {
            return onExit;
        }
    }

    private EntryInfo toEntryInfo(io.openkruise.agents.client.runtime.envd.filesystem.EntryInfo entry) {
        // An entry the runtime left unset carries no type: as in the official
        // E2B Python SDK 2.68.0, its type is then null rather than an error.
        FileType type = entry.getType() == io.openkruise.agents.client.runtime.envd.filesystem.FileType.FILE_TYPE_UNSPECIFIED
            ? null
            : mapFileType(entry.getType());
        return new EntryInfo(entry.getName(), type, entry.getPath(), entry.getSize(),
            entry.getMode(), entry.getPermissions(), entry.getOwner(), entry.getGroup(),
            entry.hasModifiedTime() ? entry.getModifiedTime() : null,
            entry.hasSymlinkTarget() ? entry.getSymlinkTarget() : null);
    }

    private FileType mapFileType(io.openkruise.agents.client.runtime.envd.filesystem.FileType fileType) {
        switch (fileType) {
            case FILE_TYPE_DIRECTORY:
                return FileType.DIR;
            case FILE_TYPE_FILE:
                return FileType.FILE;
            case FILE_TYPE_SYMLINK:
                return FileType.SYMLINK;
            default:
                throw new SandboxException("Unknown file type: " + fileType);
        }
    }

    public enum FileType {
        FILE,
        DIR,
        SYMLINK
    }

    public static class EntryInfo {
        private final String name;
        private final FileType type;
        private final String path;
        private final long size;
        private final int mode;
        private final String permissions;
        private final String owner;
        private final String group;
        private final com.google.protobuf.Timestamp modifiedTime; // Use correct Timestamp type
        private final String symlinkTarget;

        public EntryInfo(String name, FileType type, String path, long size, int mode, String permissions, String owner,
            String group, com.google.protobuf.Timestamp modifiedTime, String symlinkTarget) {
            this.name = name;
            this.type = type;
            this.path = path;
            this.size = size;
            this.mode = mode;
            this.permissions = permissions;
            this.owner = owner;
            this.group = group;
            this.modifiedTime = modifiedTime;
            this.symlinkTarget = symlinkTarget;
        }

        // Getters
        public String getName() {return name;}

        public FileType getType() {return type;}

        public String getPath() {return path;}

        public long getSize() {return size;}

        public int getMode() {return mode;}

        public String getPermissions() {return permissions;}

        public String getOwner() {return owner;}

        public String getGroup() {return group;}

        public com.google.protobuf.Timestamp getModifiedTime() {return modifiedTime;} // More accurate type

        public String getSymlinkTarget() {return symlinkTarget;}

        @Override
        public String toString() {
            return String.format("EntryInfo{name='%s', type=%s, path='%s', size=%d}", name, type, path, size);
        }
    }

    /**
     * File write result information.
     */
    public static class WriteInfo {
        private final String path;
        private final String type;

        public WriteInfo(String path, String type) {
            this.path = path;
            this.type = type;
        }

        public String getPath() {return path;}

        public String getType() {return type;}

        @Override
        public String toString() {
            return "WriteInfo{path='" + path + "', type='" + type + "'}";
        }
    }

    // ======================== Internal helper methods ========================

    private Request buildFileReadRequest(String path, String user) {
        if (path == null || path.trim().isEmpty()) {
            throw new IllegalArgumentException("Path cannot be null or empty");
        }

        // Official E2B semantics: a username is sent only when explicitly
        // provided; without one envd runs the operation as its configured
        // default user (see the comment on the Write path for the legacy
        // envd < 0.4.0 fallback that is intentionally not implemented).
        String baseUrl = config.getSandboxURL(sandboxID);
        StringBuilder fileUrl = new StringBuilder(baseUrl)
            .append(EnvdMethods.FILES_ROUTE)
            .append("?path=").append(urlEncode(path));
        if (user != null && !user.isEmpty()) {
            fileUrl.append("&username=").append(urlEncode(user));
        }

        Request request = new Request.Builder()
            .url(fileUrl.toString())
            .get()
            .build();
        return addSandboxHeaders(request);
    }

    private String urlEncode(String value) {
        try {
            return java.net.URLEncoder.encode(value, StandardCharsets.UTF_8.name());
        } catch (java.io.UnsupportedEncodingException e) {
            throw new RuntimeException(e);
        }
    }

    private Request addSandboxHeaders(Request original) {
        Map<String, String> hdrs = config.getSandboxHeaders(sandboxID);
        Request.Builder builder = original.newBuilder();
        for (Map.Entry<String, String> entry : hdrs.entrySet()) {
            builder.addHeader(entry.getKey(), entry.getValue());
        }
        return builder.build();
    }
}
