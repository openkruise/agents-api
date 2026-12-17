package io.openkruise.agents.client.runtime.commands;

import com.google.protobuf.ByteString;
import io.openkruise.agents.client.runtime.EnvdMethods;
import io.openkruise.agents.client.runtime.RuntimeConfig;
import io.openkruise.agents.client.runtime.envd.process.PTY;
import io.openkruise.agents.client.runtime.envd.process.ProcessConfig;
import io.openkruise.agents.client.runtime.envd.process.ProcessInput;
import io.openkruise.agents.client.runtime.envd.process.ProcessSelector;
import io.openkruise.agents.client.runtime.envd.process.SendInputRequest;
import io.openkruise.agents.client.runtime.envd.process.StartRequest;
import io.openkruise.agents.client.runtime.envd.process.UpdateRequest;

import java.util.HashMap;
import java.util.Map;
import java.util.function.Consumer;

/**
 * Pty provides PTY (pseudo-terminal) sessions in the sandbox via the envd
 * process service. A PTY is an interactive /bin/bash shell whose output is a
 * single byte stream, delivered to the callback given when the session is
 * created or connected to.
 * <p>
 * PTY output is not command output: it only goes to the {@code onData}
 * callback of the session, never to the stdout and stderr callbacks or the
 * result of {@link CommandHandle#waitForCompletion()}. Input goes through the
 * PTY's own interfaces ({@link #sendInput(int, byte[])} and
 * {@link #streamInput(int, Commands.StreamInputOpts)}), which address it by
 * PTY input rather than stdin.
 */
public class Pty {
    private final Commands commands;

    /** Creates a Pty working through the given Commands client. */
    public Pty(Commands commands) {
        this.commands = commands;
    }

    /** Options for {@link #create(PtyCreateOptions)}. */
    public static class PtyCreateOptions {
        private int cols;
        private int rows;
        private Consumer<byte[]> onData;
        private Long timeoutMs;
        private Long requestTimeoutMs;
        private String user;
        private Map<String, String> envs;
        private String cwd;

        /** Sets the number of columns of the PTY. */
        public PtyCreateOptions cols(int cols) {
            this.cols = cols;
            return this;
        }

        /** Sets the number of rows of the PTY. */
        public PtyCreateOptions rows(int rows) {
            this.rows = rows;
            return this;
        }

        /** Sets the callback receiving the PTY's output, as it arrives.
         * Without it the output is dropped. Invoked on the handle's read
         * thread. */
        public PtyCreateOptions onData(Consumer<byte[]> onData) {
            this.onData = onData;
            return this;
        }

        /**
         * Sets the maximum duration in milliseconds of the PTY session's
         * output stream. Once it expires the stream fails and
         * {@link CommandHandle#waitForCompletion()} throws, while the
         * process keeps running in the sandbox (kill it via {@link #kill(int)}
         * or {@link CommandHandle#kill()}). Unset uses the default of 60
         * seconds, like the official E2B SDK; zero means no limit.
         */
        public PtyCreateOptions timeoutMs(long timeoutMs) {
            if (timeoutMs < 0) {
                throw new IllegalArgumentException("Timeout must not be negative (zero means no limit)");
            }
            this.timeoutMs = timeoutMs;
            return this;
        }

        /**
         * Sets the time limit in milliseconds for waiting for the PTY to
         * start — the wait until the runtime confirms with a start event.
         * Once the start event arrives the limit is disarmed and does not
         * restrict how long the session may keep running afterwards. Zero
         * disables the wait; when unset, falls back to the client-level
         * request timeout (60s by default).
         */
        public PtyCreateOptions requestTimeoutMs(long requestTimeoutMs) {
            if (requestTimeoutMs < 0) {
                throw new IllegalArgumentException("RequestTimeout must not be negative (zero disables the wait)");
            }
            this.requestTimeoutMs = requestTimeoutMs;
            return this;
        }

        /**
         * Sets the user to run the PTY as, with the same constraints as
         * {@link Commands.RunOptions#user(String)}.
         */
        public PtyCreateOptions user(String user) {
            this.user = user;
            return this;
        }

        /** Sets environment variables for the PTY. TERM, LANG and LC_ALL
         * default to xterm-256color and C.UTF-8 when not set here. */
        public PtyCreateOptions envs(Map<String, String> envs) {
            if (envs != null) {
                this.envs = new HashMap<>(envs);
            }
            return this;
        }

        /** Sets the working directory for the PTY. Unset uses the user's
         * home directory. */
        public PtyCreateOptions cwd(String cwd) {
            this.cwd = cwd;
            return this;
        }

        public int getCols() {
            return cols;
        }

        public int getRows() {
            return rows;
        }

        public Consumer<byte[]> getOnData() {
            return onData;
        }

        public Long getTimeoutMs() {
            return timeoutMs;
        }

        public Long getRequestTimeoutMs() {
            return requestTimeoutMs;
        }

        public String getUser() {
            return user;
        }

        public Map<String, String> getEnvs() {
            return envs;
        }

        public String getCwd() {
            return cwd;
        }
    }

    /** Options for {@link #connect(int, PtyConnectOptions)}. */
    public static class PtyConnectOptions {
        private Consumer<byte[]> onData;
        private Long timeoutMs;
        private Long requestTimeoutMs;

        /** Sets the callback receiving the PTY's output, as it arrives.
         * Without it the output is dropped. Invoked on the handle's read
         * thread. */
        public PtyConnectOptions onData(Consumer<byte[]> onData) {
            this.onData = onData;
            return this;
        }

        /**
         * Sets the maximum duration in milliseconds of the connected output
         * stream, with the same semantics as
         * {@link PtyCreateOptions#timeoutMs(long)}.
         */
        public PtyConnectOptions timeoutMs(long timeoutMs) {
            if (timeoutMs < 0) {
                throw new IllegalArgumentException("Timeout must not be negative (zero means no limit)");
            }
            this.timeoutMs = timeoutMs;
            return this;
        }

        /**
         * Sets the time limit in milliseconds for waiting for the connect
         * event, with the same semantics as
         * {@link PtyCreateOptions#requestTimeoutMs(long)}.
         */
        public PtyConnectOptions requestTimeoutMs(long requestTimeoutMs) {
            if (requestTimeoutMs < 0) {
                throw new IllegalArgumentException("RequestTimeout must not be negative (zero disables the wait)");
            }
            this.requestTimeoutMs = requestTimeoutMs;
            return this;
        }

        public Consumer<byte[]> getOnData() {
            return onData;
        }

        public Long getTimeoutMs() {
            return timeoutMs;
        }

        public Long getRequestTimeoutMs() {
            return requestTimeoutMs;
        }
    }

    /**
     * Creates a PTY running an interactive login bash shell
     * ({@code /bin/bash -i -l}) and returns a handle to it. The handle
     * delivers the PTY's output to the options' {@code onData} from the
     * moment it is returned, without waiting.
     * <p>
     * {@link CommandHandle#waitForCompletion()} on the returned handle waits
     * for the shell to exit; {@link CommandHandle#disconnect()} stops
     * receiving its output without ending the session.
     *
     * @param options the options of the session; cols and rows are the size
     *                of the PTY
     */
    public CommandHandle create(PtyCreateOptions options) {
        if (options == null) {
            throw new IllegalArgumentException("Options cannot be null");
        }

        // Copy the environment before filling in the defaults, so the
        // caller's map is not changed.
        Map<String, String> envs = new HashMap<>();
        if (options.getEnvs() != null) {
            envs.putAll(options.getEnvs());
        }
        for (String name : new String[] {"LANG", "LC_ALL"}) {
            if (!envs.containsKey(name)) {
                envs.put(name, "C.UTF-8");
            }
        }
        if (!envs.containsKey("TERM")) {
            envs.put("TERM", "xterm-256color");
        }

        ProcessConfig.Builder processConfig = ProcessConfig.newBuilder()
            .setCmd("/bin/bash")
            .addArgs("-i")
            .addArgs("-l")
            .putAllEnvs(envs);
        if (options.getCwd() != null && !options.getCwd().isEmpty()) {
            processConfig.setCwd(options.getCwd());
        }

        StartRequest startReq = StartRequest.newBuilder()
            .setProcess(processConfig)
            .setPty(PTY.newBuilder()
                .setSize(PTY.Size.newBuilder()
                    .setCols(options.getCols())
                    .setRows(options.getRows())))
            .build();

        // Unset defaults to 60s (the official E2B default); zero means no
        // limit, which armedTimeout cannot tell apart from unset, so the
        // default is applied here.
        long timeoutMs = options.getTimeoutMs() == null ? RuntimeConfig.DEFAULT_STREAM_TIMEOUT_MS
            : options.getTimeoutMs();
        // The runtime sends keepalives on the PTY stream so that an idle
        // shell is not dropped by a proxy in between.
        Commands.OpenedStream opened = commands.openStartStream(startReq, "create PTY", "start event", "PTY create",
            new Commands.StreamLimits(timeoutMs > 0 ? timeoutMs : null, "PtyCreateOptions.timeoutMs",
                options.getRequestTimeoutMs(), options.getRequestTimeoutMs() != null
                    ? "PtyCreateOptions.requestTimeoutMs" : "client-level request timeout"),
            options.getUser(), Commands.keepaliveHeaders());
        return commands.newHandle(opened, null, null, options.getOnData(), "PtyCreateOptions.timeoutMs");
    }

    /** Connects to a running PTY by PID; see
     * {@link #connect(int, PtyConnectOptions)}. */
    public CommandHandle connect(int pid) {
        return connect(pid, null);
    }

    /**
     * Connects to a running PTY by PID and returns a handle to it. The list
     * of running PTYs is available through {@link Commands#list()}. The
     * handle delivers the PTY's output to the options' {@code onData} from
     * the moment it is returned, without waiting.
     *
     * @param pid     PID of the PTY
     * @param options per-call limits and the output callback; null uses the
     *                defaults
     */
    public CommandHandle connect(int pid, PtyConnectOptions options) {
        commands.validatePid(pid);
        if (options == null) {
            options = new PtyConnectOptions();
        }
        long timeoutMs = options.getTimeoutMs() == null ? RuntimeConfig.DEFAULT_STREAM_TIMEOUT_MS
            : options.getTimeoutMs();
        Commands.OpenedStream opened = commands.openConnectStream(pid, "connect to PTY", "connect event", "PTY connect",
            new Commands.StreamLimits(timeoutMs > 0 ? timeoutMs : null, "PtyConnectOptions.timeoutMs",
                options.getRequestTimeoutMs(), options.getRequestTimeoutMs() != null
                    ? "PtyConnectOptions.requestTimeoutMs" : "client-level request timeout"),
            Commands.keepaliveHeaders());
        return commands.newHandle(opened, null, null, options.getOnData(), "PtyConnectOptions.timeoutMs");
    }

    /**
     * Sends input to a PTY by PID.
     *
     * @param pid  PID of the PTY
     * @param data the input
     */
    public void sendInput(int pid, byte[] data) {
        commands.validatePid(pid);
        if (data == null) {
            throw new IllegalArgumentException("Data cannot be null");
        }
        SendInputRequest params = SendInputRequest.newBuilder()
            .setProcess(ProcessSelector.newBuilder().setPid(pid).build())
            .setInput(ProcessInput.newBuilder().setPty(ByteString.copyFrom(data)))
            .build();
        commands.post(params, EnvdMethods.PROCESS_SEND_INPUT, "send PTY input");
    }

    /**
     * Opens an ordered, long-lived input stream to a PTY and starts feeding
     * it right away, with the default limits. Input is delivered in send
     * order, unlike {@link #sendInput(int, byte[])} whose every call is a
     * separate request.
     *
     * @param pid PID of the PTY
     */
    public CommandInputHandle streamInput(int pid) {
        return streamInput(pid, null);
    }

    /**
     * Opens an ordered, long-lived input stream to a PTY and starts feeding
     * it right away; see {@link #streamInput(int)}.
     *
     * @param pid     PID of the PTY
     * @param options per-call limits; null uses the defaults
     */
    public CommandInputHandle streamInput(int pid, Commands.StreamInputOpts options) {
        commands.validatePid(pid);
        return new CommandInputHandle(commands, pid, true,
            options != null ? options : new Commands.StreamInputOpts());
    }

    /**
     * Sets the size of a PTY, for when its terminal window is resized.
     *
     * @param pid  PID of the PTY
     * @param cols the new number of columns
     * @param rows the new number of rows
     */
    public void resize(int pid, int cols, int rows) {
        commands.validatePid(pid);
        UpdateRequest params = UpdateRequest.newBuilder()
            .setProcess(ProcessSelector.newBuilder().setPid(pid).build())
            .setPty(PTY.newBuilder()
                .setSize(PTY.Size.newBuilder().setCols(cols).setRows(rows)))
            .build();
        commands.post(params, EnvdMethods.PROCESS_UPDATE, "resize PTY");
    }

    /**
     * Kills a running PTY by PID using SIGKILL.
     *
     * @return false when no process with that PID exists
     */
    public boolean kill(int pid) {
        return commands.kill(pid);
    }
}
