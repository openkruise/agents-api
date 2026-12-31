package io.openkruise.agents.client.runtime.commands;

import com.google.protobuf.ByteString;
import io.openkruise.agents.client.runtime.envd.process.StartResponse;
import io.openkruise.agents.client.runtime.envd.process.ProcessEvent;
import io.openkruise.agents.client.runtime.exceptions.SandboxException;
import io.openkruise.agents.client.runtime.utils.MessageStream;
import okhttp3.Response;

import java.io.IOException;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;

/**
 * CommandHandle represents a handle to a running command.
 * <p>
 * Reads streaming events from OkHttp Response via Connect Protocol Server-Streaming.
 * <p>
 * The output stream is read on a background thread from the moment the handle is
 * created: stdout and stderr are accumulated and dispatched to the callbacks as
 * they arrive, without {@link #waitForCompletion()} having to be called (the
 * official E2B SDK dispatches output the same way).
 * {@link #waitForCompletion()} only waits for the stream to finish and returns
 * the result; {@link #kill()} terminates the command.
 */
public class CommandHandle implements AutoCloseable {
    private final long pid;
    private final MessageStream<StartResponse> streamReader;
    private final Response streamingResponse;
    private final Runnable killAction;
    /** Cancels the underlying HTTP call without killing the process. */
    private final Runnable cancelAction;
    private final StringBuilder stdout = new StringBuilder();
    private final StringBuilder stderr = new StringBuilder();
    private final AtomicInteger exitCode = new AtomicInteger(-1);
    private final AtomicBoolean completed = new AtomicBoolean(false);
    private final AtomicBoolean closed = new AtomicBoolean(false);
    /** Set when the user called disconnect(): the stream was dropped on
     * purpose, which waitForCompletion reports distinctly from a network
     * failure. */
    private final AtomicBoolean disconnected = new AtomicBoolean(false);
    /** Set when an end event arrived, distinguishing a clean finish from a
     * stream that ended without one (disconnect, cancel, IO failure). */
    private volatile boolean sawEndEvent;
    /** Set (under stateLock) by kill() just before it claims completion.
     * Distinguishes a local kill from a stream failure in the read thread's
     * post-loop branch: the read loop breaks on the claim mid-stream (the
     * next frame was not necessarily the end event), and the outcome is the
     * synthetic exit code -1 — not the misleading "no end event" failure.
     * Cleared by the failed-kill rollback. */
    private volatile boolean killed;
    /** Set once the kill RPC settled successfully, making the claim
     * permanent — no rollback path
     * can run afterwards. Read by the entry fast path of
     * waitForCompletion() to decide whether closing the output stream is
     * safe: before the RPC settles, a failure would roll the claim back
     * and the stream must stay readable for a retry. */
    private volatile boolean killConfirmed;
    /** Set (under stateLock) when the read thread leaves the stream on the
     * completion claim of kill() — at loop-break time, or in finish() when
     * the stream ended while the claim was active — so the set is already
     * visible to a kill RPC rollback that runs right after. Once set the
     * stream is released and can never deliver an end event, so a rollback
     * of that claim (the kill RPC failing after the read thread observed
     * it) must record a failure instead of leaving a handle that is neither
     * completed nor readable. */
    private volatile boolean exitedOnKillClaim;
    /** The server-side error message delivered in the end event, when one
     * was present (envd reports e.g. spawn failures there); empty when the
     * process exited normally. Carried into the CommandResult like the
     * official SDKs (Python CommandResult.error, Go CommandResult.Error). */
    private volatile String endError = "";
    /** The failure reported when the stream ended without a usable result
     * (cancel, timeout, IO error, server trailer, disconnect, a throwing
     * output callback), recorded by the read thread. Replayed on every
     * waitForCompletion() call so a failed handle never silently returns a
     * partial result; completed stays false so kill() remains usable (the
     * process may still be running in the sandbox). */
    private volatile SandboxException failure;
    /** Per-call overall stream timeout (RunOptions.timeoutMs on the start
     * path, ConnectOptions.timeoutMs on the connect path) when one was armed
     * on the call via OkHttp call.timeout(); null otherwise. Lets the read
     * thread attribute a stream cut by that timeout to the option instead of
     * a generic IO failure (parity with Go's RunOpts.Timeout /
     * ConnectOpts.Timeout attribution). */
    private final Long timeoutMs;
    /** The user-facing option name that armed timeoutMs ("RunOptions.timeoutMs"
     * or "ConnectOptions.timeoutMs"). */
    private final String timeoutSource;
    /** Serializes the completed/exitCode/sawEndEvent transition between the
     * read thread (the end-event branch of processResponse) and kill():
     * without it, a kill() landing between the end event's exitCode.set and
     * completed.set overwrites the real exit code with the synthetic -1.
     * Held only for plain memory writes — never across I/O — so it cannot
     * block the read thread beyond nanoseconds. */
    private final Object stateLock = new Object();
    /** Reports whether the underlying OkHttp call was canceled (set by
     * Commands from call::isCanceled). OkHttp fires call.timeout() by
     * canceling the call, so "canceled && not user-canceled" is a structural
     * signal of the per-call timeout — used instead of matching error text,
     * which a genuine network error message could coincidentally match. Null
     * for handles constructed directly. */
    private final BooleanSupplier callCanceled;
    /** Released when the read thread has left the stream and recorded how it
     * ended. waitForCompletion() waits on it. */
    private final CountDownLatch done = new CountDownLatch(1);

    private final Consumer<String> onStdout;
    private final Consumer<String> onStderr;
    /** Receives the output of a PTY session, as it arrives. PTY output is not
     * command output: it is not accumulated and only goes to this callback. */
    private final Consumer<byte[]> onPty;

    /**
     * @param pid               Process PID
     * @param streamReader      Message stream reader (ConnectStreamReader or adapter)
     * @param streamingResponse OkHttp Response to close when handle is closed
     * @param killAction        Callback to terminate the command (calls Commands.kill)
     * @param onStdout          stdout callback
     * @param onStderr          stderr callback
     */
    public CommandHandle(long pid, MessageStream<StartResponse> streamReader,
                         Response streamingResponse,
                         Runnable killAction,
                         Consumer<String> onStdout, Consumer<String> onStderr) {
        this(pid, streamReader, streamingResponse, killAction, null,
            onStdout, onStderr, null, null, "RunOptions.timeoutMs", null);
    }

    /**
     * @param pid               Process PID
     * @param streamReader      Message stream reader (ConnectStreamReader or adapter)
     * @param streamingResponse OkHttp Response to close when handle is closed
     * @param killAction        Callback to terminate the command (calls Commands.kill)
     * @param cancelAction      Callback to cancel the underlying HTTP call
     *                          without killing the process (may be null)
     * @param onStdout          stdout callback
     * @param onStderr          stderr callback
     */
    public CommandHandle(long pid, MessageStream<StartResponse> streamReader,
                         Response streamingResponse,
                         Runnable killAction,
                         Runnable cancelAction,
                         Consumer<String> onStdout, Consumer<String> onStderr) {
        this(pid, streamReader, streamingResponse, killAction, cancelAction,
            onStdout, onStderr, null, null, "RunOptions.timeoutMs", null);
    }

    /**
     * Full constructor, used by Commands: the stream limits and the callbacks
     * are fixed before the read thread starts, so it never observes a
     * half-configured handle.
     *
     * @param pid               Process PID
     * @param streamReader      Message stream reader (ConnectStreamReader or adapter)
     * @param streamingResponse OkHttp Response to close when handle is closed
     * @param killAction        Callback to terminate the command (calls Commands.kill)
     * @param cancelAction      Callback to cancel the underlying HTTP call
     *                          without killing the process (may be null)
     * @param onStdout          stdout callback (may be null)
     * @param onStderr          stderr callback (may be null)
     * @param onPty             PTY output callback (may be null)
     * @param timeoutMs         the overall stream timeout armed on the call, in
     *                          milliseconds; null when none is armed
     * @param timeoutSource    the user-facing option name that armed timeoutMs
     * @param callCanceled      reports whether the underlying OkHttp call is
     *                          canceled (may be null)
     */
    CommandHandle(long pid, MessageStream<StartResponse> streamReader,
                  Response streamingResponse,
                  Runnable killAction,
                  Runnable cancelAction,
                  Consumer<String> onStdout, Consumer<String> onStderr,
                  Consumer<byte[]> onPty,
                  Long timeoutMs, String timeoutSource,
                  BooleanSupplier callCanceled) {
        if (pid <= 0) {
            throw new IllegalArgumentException("PID must be positive, got: " + pid);
        }
        this.pid = pid;
        this.streamReader = streamReader;
        this.streamingResponse = streamingResponse;
        this.killAction = killAction;
        this.cancelAction = cancelAction;
        this.onStdout = onStdout;
        this.onStderr = onStderr;
        this.onPty = onPty;
        this.timeoutMs = (timeoutMs != null && timeoutMs > 0) ? timeoutMs : null;
        this.timeoutSource = timeoutSource != null ? timeoutSource : "RunOptions.timeoutMs";
        this.callCanceled = callCanceled;

        Thread reader = new Thread(this::readLoop, "command-output-" + pid);
        reader.setDaemon(true);
        reader.start();
    }

    public long getPid() {
        return pid;
    }

    /** Whether the command has finished: an end event was received, or
     * {@link #kill()} claimed completion. It stays false when the stream was
     * cut without an end event (disconnect, timeout or failure) — the process
     * may still be running in the sandbox, so kill remains usable — and it
     * does not wait: call {@link #waitForCompletion()} to block until the
     * command finishes. */
    public boolean isCompleted() {
        return completed.get();
    }

    /**
     * Waits for the command execution to finish and returns the result. It
     * may be called more than once, including concurrently, and returns the
     * same result or throws the same exception each time; the output
     * callbacks fire independently of it, from the handle's read thread.
     * <p>
     * If the stream ends without an end event — dropped via
     * {@link #disconnect()}, interrupted by an IO failure, or closed by the
     * server — a {@link SandboxException} is thrown instead of silently
     * returning a partial result. A local {@link #kill()} is the one
     * exception: once its RPC has settled, every wait returns the synthetic
     * exit code -1 at once — one made after the kill as well as one that was
     * already blocked — without waiting for envd's end event (see kill()).
     * If the command finishes with a non-zero
     * exit code, a {@link CommandExitException} carrying the full result
     * (stdout, stderr, exit code) is thrown — the official E2B SDK
     * contract (Python CommandExitException, JS CommandExitError; the Go
     * SDK of this repository returns a CommandExitError).
     * <p>
     * A failed stream is sticky: every subsequent call replays the same
     * exception, and {@link #kill()} stays usable because the process may
     * still be running in the sandbox.
     *
     * @throws SandboxException if the thread waiting here is interrupted;
     *         the thread's interrupted flag is set again in that case
     */
    public CommandResult waitForCompletion() {
        // A recorded failure wins over completed: kill() after a failed
        // stream sets completed, and answering with a synthetic exit-code -1
        // result would swallow the real stream failure. The official SDKs
        // likewise let the iteration error take priority over any result.
        if (failure != null) {
            throw failure;
        }
        if (completed.get() && (sawEndEvent || killConfirmed)) {
            // Release the output stream when the claim is permanent: a
            // kill-then-wait does not depend on the read thread, which may
            // stay parked on a silent stream and hold the OkHttp connection
            // open until GC otherwise. While the kill RPC is still in flight
            // this path waits instead — a failed RPC rolls the claim back and
            // the kill can be retried; the handle stays readable only if no
            // concurrent waiter has closed the stream in the meantime (see
            // the kill() javadoc).
            // sawEndEvent means the end event is fully collected; close() is
            // CAS-guarded, so this is idempotent.
            close();
            return outcome();
        }
        try {
            done.await();
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new SandboxException("Interrupted while waiting for command completion", e);
        }
        return outcome();
    }

    /** Whether the read thread released the stream on a kill claim whose RPC
     * has not settled yet. No waiter may be released in that state: a
     * failing RPC rolls the claim back and the wait must report that
     * failure, not the synthetic result of a kill that never reached the
     * sandbox. kill() releases the waiters itself once the RPC settles. */
    private boolean releasedOnPendingKillClaim() {
        synchronized (stateLock) {
            return exitedOnKillClaim && !killConfirmed;
        }
    }

    /** The outcome of a finished stream: its recorded failure, or the result
     * — which throws when a real end event reported a non-zero exit code
     * (official E2B contract: Python CommandExitException, JS CommandExitError,
     * Go CommandExitError). Only a real end event's exit code triggers the
     * exception: the synthetic exit code -1 of a kill claim bypasses it, as
     * the caller asked for that outcome. The result is computed on every
     * call because output already collected is kept even when a kill claim
     * made the wait return early. */
    private CommandResult outcome() {
        if (failure != null) {
            throw failure;
        }
        CommandResult result = createResult();
        if (sawEndEvent && result.getExitCode() != 0) {
            throw new CommandExitException(result);
        }
        return result;
    }

    private CommandResult createResult() {
        // The buffers are appended to on the read thread; snapshot them under
        // their monitor so an early return after a kill claim never reads a
        // half-appended chunk.
        synchronized (stdout) {
            synchronized (stderr) {
                return new CommandResult(stdout.toString(), stderr.toString(), exitCode.get(), endError);
            }
        }
    }

    /** Reads the output stream until it ends, then records how it ended and
     * releases the stream. It is the only reader of the stream: closing the
     * stream here keeps close() from racing the read. */
    private void readLoop() {
        // Whether a kill claim ended the stream, decided under stateLock
        // when the read loop left it. A failed kill RPC rolls the claim
        // (and killed) back afterwards, but a stream the claim already
        // ended must not be retroactively turned into a stream failure —
        // nor may the rollback miss that the stream was released: the
        // decision is written to exitedOnKillClaim right here, before the
        // finally block's close(), so a rollback running during that close
        // already sees it.
        boolean unblockedByKill = false;
        try {
            while (streamReader != null && streamReader.hasNext()) {
                processResponse(streamReader.next());

                // Atomic check-and-decide: checked outside the lock, a
                // concurrent rollback could clear completed between the
                // check and the read of killed, leaving the loop broken
                // with the claim already erased. A real end event
                // processed after the claim keeps its result: that is a
                // completed command, not a stream released on the claim.
                synchronized (stateLock) {
                    if (completed.get()) {
                        unblockedByKill = killed && !sawEndEvent;
                        exitedOnKillClaim = unblockedByKill;
                        break;
                    }
                }
            }
        } catch (Exception e) {
            // Either the stream failed inside next() (hasNext() stashes IO
            // errors and returns false, but leaves others to next()) or an
            // output callback threw. Both end the stream for this handle —
            // unless the handle released it itself: a reader that re-enters
            // the stream after a concurrent close (the fast path of
            // waitForCompletion, disconnect) can hit okio's "closed"
            // IllegalStateException, which is not an IOException hasNext()
            // would catch. A completed command, a confirmed kill or a
            // disconnect already has its outcome, and recording a failure
            // there would retroactively turn a delivered result into a
            // sticky exception.
            boolean releasedOnPurpose;
            synchronized (stateLock) {
                releasedOnPurpose = sawEndEvent || killConfirmed || disconnected.get();
            }
            if (!releasedOnPurpose) {
                failure = new SandboxException("Error while reading the command output", e);
            }
        } finally {
            // close() is CAS-guarded, so a double close with a concurrent
            // fast-path release is safe.
            close();
            finish(unblockedByKill);
        }
    }

    /** Records how the stream ended and releases the waiters. It runs on the
     * read thread, before done is counted down, and the read thread writes
     * no state after it returns (kill() still records its RPC's outcome).
     * The command is finished only when its end event arrived. Otherwise
     * waitForCompletion() reports a failure: a disconnect
     * first — tearing the stream down is what disconnect() asks for —, then
     * the per-call timeout when it was what cut the stream, then the stream
     * error itself. A stream closed without an end event and without an
     * error is reported as such. A stream released on a kill claim is the
     * kill's outcome, not a failure; when the kill RPC has not settled yet
     * the waiters are left to kill(), which releases them with the RPC's
     * outcome. */
    private void finish(boolean unblockedByKill) {
        try {
            if (failure != null || sawEndEvent) {
                return;
            }
            if (!unblockedByKill) {
                // The loop exited on stream end rather than on the claim (the
                // claim landed while the read thread was parked inside
                // hasNext(), and the stream ended — typically closed by a
                // waiting thread — before another frame arrived). A claim
                // still active at this observation point also ended the
                // stream; read both flags under the lock so a concurrent
                // rollback cannot split them, and record the release there
                // as well so a rollback that follows sees it.
                synchronized (stateLock) {
                    unblockedByKill = killed && completed.get();
                    exitedOnKillClaim = unblockedByKill;
                }
            }
            if (unblockedByKill) {
                // A local kill ended this stream — the caller asked for
                // this outcome — so no failure is recorded and the wait
                // returns the synthetic result (exit code -1), matching the
                // entry fast path.
                return;
            }
            if (disconnected.get()) {
                failure = new SandboxException(
                    "Command stream disconnected; the process may still be running in the sandbox");
                return;
            }
            IOException lastError = streamReader != null ? streamReader.getLastError() : null;
            if (lastError != null) {
                // By this point the request watchdog is disarmed, so a
                // canceled call can only be the per-call call timeout (user
                // cancels are filtered out by the disconnected flag).
                // Attribute it to the option name like the Go side does for
                // RunOpts.Timeout.
                if (timeoutMs != null && isCallTimeout()) {
                    failure = new SandboxException("Timed out after " + timeoutMs
                        + "ms (" + timeoutSource + "; the process may still be running in the sandbox)", lastError);
                    return;
                }
                String message = lastError.getMessage();
                failure = new SandboxException("Command stream failed: "
                    + (message != null ? message : lastError.getClass().getSimpleName()), lastError);
                return;
            }
            // A mid-stream server error travels in the Connect Protocol
            // end-of-stream trailer rather than an IO error; surface it
            // instead of the misleading "no end event" default.
            String trailerError = streamReader != null ? streamReader.getTrailerError() : null;
            if (trailerError != null) {
                failure = new SandboxException("Command stream failed: " + trailerError);
                return;
            }
            failure = new SandboxException("Command ended without an end event");
        } finally {
            if (!releasedOnPendingKillClaim()) {
                done.countDown();
            }
        }
    }

    /** A stream failure caused by the per-call call timeout: the call was
     * canceled (OkHttp fires call.timeout() by canceling the call) while the
     * user's disconnect() flag is unset — by this point the request
     * watchdog is disarmed, so nothing else cancels the call. Structural
     * detection only: timeoutMs is set exclusively by Commands, which
     * always pairs it with the callCanceled supplier (defensively false if
     * it ever is null). */
    private boolean isCallTimeout() {
        if (disconnected.get()) {
            return false;
        }
        return callCanceled != null && callCanceled.getAsBoolean();
    }

    private void processResponse(StartResponse response) {
        if (!response.hasEvent()) {
            return;
        }

        ProcessEvent event = response.getEvent();

        if (event.hasData()) {
            ProcessEvent.DataEvent dataEvent = event.getData();

            if (dataEvent.hasStdout()) {
                String out = dataEvent.getStdout().toStringUtf8();
                synchronized (stdout) {
                    stdout.append(out);
                }
                dispatch(out, onStdout);
            }

            if (dataEvent.hasStderr()) {
                String err = dataEvent.getStderr().toStringUtf8();
                synchronized (stderr) {
                    stderr.append(err);
                }
                dispatch(err, onStderr);
            }

            // PTY output is not command output: it is not accumulated and
            // only goes to the PTY callback, as a copy so later stream reads
            // cannot alias what the callback keeps.
            if (dataEvent.hasPty() && onPty != null && !disconnected.get()) {
                ByteString data = dataEvent.getPty();
                byte[] chunk = new byte[data.size()];
                data.copyTo(chunk, 0);
                onPty.accept(chunk);
            }
        }

        if (event.hasEnd()) {
            ProcessEvent.EndEvent endEvent = event.getEnd();
            synchronized (stateLock) {
                // Real end-event data is authoritative: even when kill()
                // claimed completion first (leaving the synthetic -1), the
                // real exit code overwrites it, and sawEndEvent keeps
                // waitForCompletion() on the normal-completion path instead
                // of the synthetic early return.
                exitCode.set(endEvent.getExitCode());
                if (endEvent.hasError()) {
                    endError = endEvent.getError();
                }
                sawEndEvent = true;
                completed.set(true);
            }
        }
    }

    /** Invokes an output callback for one chunk. Once disconnect() was
     * called the callbacks are no longer invoked, like the official E2B SDK:
     * the flag is checked before every dispatch, so no callback fires for
     * output that arrives after disconnect() was called, even if the
     * underlying cancel has not torn the stream down yet. */
    private void dispatch(String chunk, Consumer<String> callback) {
        if (callback == null || disconnected.get()) {
            return;
        }
        callback.accept(chunk);
    }

    /**
     * Stops reading the command output without killing the process — the
     * official E2B SDK's disconnect() operation (the Go SDK of this
     * repository names it Disconnect()). A blocked
     * {@link #waitForCompletion()} fails with a {@link SandboxException},
     * while the process keeps running in the sandbox (terminate it
     * explicitly via {@link #kill()} if needed). The output callbacks are
     * not invoked for output that arrives after this call. Functionally
     * equivalent to the official SDK's per-call AbortSignal cancellation,
     * which the official handle exposes as disconnect().
     */
    public void disconnect() {
        disconnected.set(true);
        if (cancelAction != null) {
            cancelAction.run();
        }
        close();
    }

    /**
     * Terminates the command (SIGKILL) and claims completion. The claim
     * does not cancel the output stream: the handle's read thread is
     * released the next time it checks the claim — after processing whatever
     * frame arrives next, or when the stream ends — and a
     * {@link #waitForCompletion()} call blocked on the stream is released
     * with it. Such a wait returns the synthetic exit code -1 whenever the
     * stream ended on the completion claim without having processed an end
     * event: either the read thread broke on a non-end frame (e.g. a data
     * frame) while the claim was active — in which case a later end event is
     * never read, because the stream is closed on exit — or the stream
     * ended with no end event. A real end event (e.g. exit code 137) wins
     * only when it is actually processed before the stream is released; it
     * is then reported like any other end event (a non-zero code still
     * throws a {@link CommandExitException}). If the stream never yields
     * another frame after a successful kill — envd stall or crash, or a
     * dropped connection that has not timed out — the read thread stays
     * parked on it, which does not block waitForCompletion(): once the kill
     * RPC settled, every wait returns immediately with the synthetic exit
     * code -1 — a wait made after the kill as well as one that was already
     * blocked before it — without waiting for envd's end event. That early
     * return bypasses the non-zero-exit check, so only a real end event (not
     * the synthetic kill code) triggers the exception. A wait that finds the
     * kill already settled releases the output stream on its way out; a wait
     * that was blocked before the kill is released by kill() itself and
     * leaves the stream to the read thread, which stays on it until a frame
     * arrives or the handle is closed — close the handle to release a stream
     * that stays silent. One case reports a failure instead of the synthetic
     * -1: when the read thread hits a stream error while the kill RPC is still
     * in flight, the claim is not yet confirmed at that point, so the error is
     * recorded as the handle's failure; a kill() that then succeeds still
     * returns true, but waitForCompletion() throws the recorded stream error
     * rather than answering with the synthetic code. A permanent claim can no
     * longer be rolled back:
     * before the RPC settles a wait keeps the stream open and stays blocked,
     * so a kill that fails leaves the handle readable for a retry and never
     * answers a wait with the result of a kill that was not sent).
     * <p>
     * Concurrency: safe to call from any thread, including while a wait is
     * blocked. The completion claim, the killed flag and the synthetic -1
     * are written under the state lock shared with the end-event branch, so
     * a kill racing the final end event resolves deterministically: if the
     * end event is processed first, kill() returns false and the real exit
     * code is kept, never overwritten by the synthetic -1; if the kill
     * claims first, a real end event still processed before the stream is
     * released overwrites the synthetic code ("real data wins"). When the
     * claim wins and the read thread's next frame is not the end event, the
     * killed flag — read under the state lock when the read thread leaves
     * the read loop — tells it that this was a local kill, not a stream
     * failure: the wait returns the synthetic -1 instead of throwing the
     * misleading "no end event" error. The kill RPC runs outside the lock;
     * if it throws — a transport failure, or the process being gone so no
     * signal was sent (HTTP 404, surfaced like the Go handleKill's real
     * boolean) — the claim is rolled back (unless a real end event completed
     * it meanwhile — its data wins). The rollback restores the completion
     * state so the kill RPC can be retried, but it does not reopen the
     * output stream: the read thread may have observed the claim and
     * released the stream while the RPC was in flight — it records that
     * release under the state lock, so the rollback cannot miss it. After
     * such a rollback (the stream already released) a recorded failure is
     * what waitForCompletion() reports, so the kill never looks successful
     * when no signal was sent; retrying kill() remains possible and
     * terminates the process, but a result can no longer be collected from
     * this handle. Only one of N concurrent kill() calls returns true;
     * kill() returns true only when the signal was sent.
     *
     * @return true when the signal was sent; false when the command had
     *         already completed
     * @throws IllegalStateException if envd reports the process is gone
     *         (HTTP 404): no signal was sent and the completion claim is
     *         rolled back so kill() can be retried. When the output stream
     *         was released meanwhile, waitForCompletion() reports a failure
     *         instead of a result. Also thrown, before anything is claimed,
     *         when the handle was created through a public constructor
     *         without a kill action: no signal can be sent, so the command is
     *         not reported as killed. Callers that release the handle manually
     *         should prefer try-with-resources (or a finally block) so the
     *         stream is still closed when this throws.
     */
    public boolean kill() {
        if (killAction == null) {
            throw new IllegalStateException("kill() is not available: the handle was created without a kill action");
        }
        synchronized (stateLock) {
            if (completed.get()) {
                return false;
            }
            // Claim completion under the lock so the transition is atomic
            // with the end-event branch; killed first, so the read thread
            // can never observe the claim without the flag. The synthetic
            // code is written only when no end event has recorded the real
            // one; a concurrent early-return from waitForCompletion() may
            // observe the claim before this write, but exitCode's initial
            // value is already the synthetic -1, so it reads the same
            // value either way.
            killed = true;
            completed.set(true);
            if (!sawEndEvent) {
                exitCode.set(-1);
            }
        }
        try {
            killAction.run();
        } catch (RuntimeException | Error e) {
            // Roll the claim back so a failed kill can be retried. When
            // a real end event completed the handle meanwhile, its data
            // wins and the claim stays. (exitCode keeps the synthetic -1
            // on this path — identical to its initial value, so nothing
            // observable changes.) Errors roll back too: an Error
            // escaping the kill action must not strand the claim with no
            // kill delivered.
            boolean streamReleased;
            synchronized (stateLock) {
                if (!sawEndEvent) {
                    completed.set(false);
                    killed = false;
                }
                streamReleased = exitedOnKillClaim;
            }
            // The read thread released the stream on the claim: no end
            // event can arrive anymore, so a retried wait must not hang
            // on done nor answer with the synthetic result of a kill
            // that never reached the sandbox. The read thread leaves
            // the waiters to this path when it released the stream on
            // a claim whose RPC was still in flight.
            if (streamReleased && failure == null) {
                failure = new SandboxException(
                    "Command output stream was released during a failed kill;"
                        + " the process may still be running in the sandbox", e);
            }
            if (streamReleased) {
                done.countDown();
            }
            throw e;
        }
        // The claim is permanent now — nothing can roll it back anymore,
        // so the entry fast path of waitForCompletion() may close the
        // stream (see killConfirmed). Written under stateLock so a
        // concurrent waitForCompletion() entering the fast path after
        // completed.get() == true is guaranteed to observe the flag.
        synchronized (stateLock) {
            killConfirmed = true;
        }
        // Release the waiters that were blocked before the kill: a stream
        // that stays silent after it never releases them from the read
        // thread, and once the RPC settled the synthetic result is the
        // outcome whatever the stream does afterwards (the read thread
        // records no failure past a confirmed kill). Counting down again
        // when the read thread already did is harmless.
        done.countDown();
        return true;
    }

    @Override
    public void close() {
        if (closed.compareAndSet(false, true)) {
            if (streamReader != null) {
                try {
                    streamReader.close();
                } catch (Exception e) {
                    // Resource cleanup, ignore close exceptions
                }
            }
            if (streamingResponse != null) {
                try {
                    streamingResponse.close();
                } catch (Exception ignored) {
                    // Already closed by streamReader (ConnectResponseAdapter), ignore double-close
                }
            }
        }
    }
}
