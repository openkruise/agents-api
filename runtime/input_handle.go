package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/openkruise/agents-api/runtime/envd/process"
)

// errInputHandleClosed is returned by CommandInputHandle.Send once the handle
// can no longer take input.
var errInputHandleClosed = errors.New("cannot send input after the input handle is closed; open a new one with Commands.StreamInput or Pty.StreamInput")

// StreamInputOpts contains options for an input stream.
type StreamInputOpts struct {
	// Timeout is the maximum duration of the input stream, from the moment
	// it is opened. Once it expires the stream fails and the next Send or
	// Close returns the error. Zero uses the default of 60s, like the
	// official E2B SDK; a negative value disables the limit (the official
	// SDK's timeout of 0). The context passed to StreamInput also bounds
	// the stream: canceling it fails the stream.
	Timeout time.Duration
}

// inputChunk is one queued piece of input, or the marker ending the stream.
type inputChunk struct {
	data  []byte
	close bool
}

// CommandInputHandle is an ordered, long-lived input stream to a command's
// stdin or to a PTY. Input sent through it is delivered in Send order, unlike
// SendStdin and Pty.SendInput whose every call is a separate request. The
// stream is fed on a background goroutine and kept alive with keepalives
// while it is idle.
//
// Send only queues input: a failure of the stream is returned by the next
// Send, or by Close. Close ends the stream and waits for the runtime to
// acknowledge it.
type CommandInputHandle struct {
	commands *Commands
	// pty selects the PTY input channel instead of stdin.
	pty     bool
	overall *overallTimeout
	// keepalive is how long the stream may stay idle before a keepalive is
	// sent.
	keepalive time.Duration

	// done is closed when the stream ended.
	done chan struct{}
	// wake nudges the pump goroutine after input was queued. It is
	// buffered so the sender never waits for the pump.
	wake chan struct{}

	mu      sync.Mutex
	queue   []inputChunk
	closing bool
	// finished is set once the stream ended, whether or not Close was
	// called: the handle takes no more input afterwards.
	finished bool
	// failure is why the stream failed; nil once it ended cleanly. Close
	// reports it, and so does every Send after the failure.
	failure error
}

// newCommandInputHandle opens the input stream and starts feeding it.
func newCommandInputHandle(commands *Commands, pid uint32, pty bool, opt StreamInputOpts, ctx context.Context) *CommandInputHandle {
	return newCommandInputHandleWithKeepalive(commands, pid, pty, opt, ctx, keepalivePingInterval)
}

// newCommandInputHandleWithKeepalive is newCommandInputHandle with the
// keepalive interval made explicit, so tests can shorten it.
func newCommandInputHandleWithKeepalive(commands *Commands, pid uint32, pty bool, opt StreamInputOpts, ctx context.Context, keepalive time.Duration) *CommandInputHandle {
	timeout := opt.Timeout
	switch {
	case timeout == 0:
		timeout = defaultStreamTimeout
	case timeout < 0:
		timeout = 0
	}
	h := &CommandInputHandle{
		commands:  commands,
		pty:       pty,
		overall:   &overallTimeout{limit: timeout, source: "StreamInputOpts.Timeout"},
		keepalive: keepalive,
		done:      make(chan struct{}),
		wake:      make(chan struct{}, 1),
	}
	go h.run(ctx, pid)
	return h
}

// run pumps the stream and records how it ended.
func (h *CommandInputHandle) run(ctx context.Context, pid uint32) {
	err := h.pump(ctx, pid)

	h.mu.Lock()
	h.finished = true
	h.failure = err
	close(h.done)
	h.mu.Unlock()
}

// pump sends the start event, then the queued input and the keepalives, and
// finally ends the stream once Close queued the end marker. It returns why
// the stream failed, nil when it ended cleanly.
func (h *CommandInputHandle) pump(ctx context.Context, pid uint32) error {
	streamCtx, cancel := h.overall.arm(ctx)
	defer cancel()

	stream := h.commands.resolvedStreamRPC().StreamInput(streamCtx)
	h.commands.setStreamHeaders(stream.RequestHeader())

	err := stream.Send(&process.StreamInputRequest{
		Event: &process.StreamInputRequest_Start{
			Start: &process.StreamInputRequest_StartEvent{Process: pidSelector(pid)},
		},
	})
	for err == nil {
		chunk, queued, queueErr := h.next(streamCtx)
		if queueErr != nil {
			// The stream's context ended: the caller's or the overall
			// timeout, which streamError reports in its place.
			return h.streamError(stream, fmt.Errorf("input stream ended: %w", queueErr))
		}
		switch {
		case !queued:
			// Idle: keep the stream alive.
			err = stream.Send(&process.StreamInputRequest{
				Event: &process.StreamInputRequest_Keepalive{
					Keepalive: &process.StreamInputRequest_KeepAlive{},
				},
			})
		case chunk.close:
			_, err = stream.CloseAndReceive()
			return h.streamError(stream, err)
		default:
			err = stream.Send(&process.StreamInputRequest{
				Event: &process.StreamInputRequest_Data{
					Data: &process.StreamInputRequest_DataEvent{Input: h.input(chunk.data)},
				},
			})
		}
	}
	return h.streamError(stream, err)
}

// input wraps input bytes for the handle's channel, stdin or PTY.
func (h *CommandInputHandle) input(data []byte) *process.ProcessInput {
	if h.pty {
		return &process.ProcessInput{Input: &process.ProcessInput_Pty{Pty: data}}
	}
	return &process.ProcessInput{Input: &process.ProcessInput_Stdin{Stdin: data}}
}

// streamError turns a stream failure into the error the handle reports: the
// overall timeout when it cut the stream, else the runtime's own error.
// A rejected Send only reports EOF; CloseAndReceive fetches the real error.
func (h *CommandInputHandle) streamError(stream *connect.ClientStreamForClient[process.StreamInputRequest, process.StreamInputResponse], err error) error {
	if err == nil {
		return nil
	}
	if timeoutErr := h.overall.err(); timeoutErr != nil {
		return timeoutErr
	}
	if errors.Is(err, io.EOF) {
		if _, closeErr := stream.CloseAndReceive(); closeErr != nil {
			return closeErr
		}
	}
	return err
}

// next returns the next queued chunk, or that the stream is idle. It waits
// for input for at most the keepalive interval.
func (h *CommandInputHandle) next(ctx context.Context) (inputChunk, bool, error) {
	timer := time.NewTimer(h.keepalive)
	defer timer.Stop()

	for {
		h.mu.Lock()
		if len(h.queue) > 0 {
			chunk := h.queue[0]
			h.queue = h.queue[1:]
			h.mu.Unlock()
			return chunk, true, nil
		}
		h.mu.Unlock()

		select {
		case <-h.wake:
		case <-timer.C:
			return inputChunk{}, false, nil
		case <-ctx.Done():
			return inputChunk{}, false, ctx.Err()
		}
	}
}

// notify wakes the pump goroutine. The caller holds h.mu.
func (h *CommandInputHandle) notify() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// Send queues input for transmission, in call order. It returns without
// waiting for the input to reach the sandbox.
//
// It returns the stream's failure once the stream failed, and an error once
// the handle is closed or its stream has ended.
func (h *CommandInputHandle) Send(data []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.failure != nil {
		return h.failure
	}
	if h.closing || h.finished {
		return errInputHandleClosed
	}
	// Copy the input: the stream is fed later, and the caller may reuse or
	// change the slice before that.
	h.queue = append(h.queue, inputChunk{data: bytes.Clone(data)})
	h.notify()
	return nil
}

// Close ends the input stream and waits for the runtime to acknowledge it.
// It returns the stream's failure if the stream failed, and may be called
// more than once: the later calls wait for the same end and return the same
// result.
//
// Ending the stream does not signal EOF to the process. To do that, close the
// process's stdin with Commands.CloseStdin, or send Ctrl+D to a PTY.
func (h *CommandInputHandle) Close() error {
	h.mu.Lock()
	if !h.closing {
		h.closing = true
		h.queue = append(h.queue, inputChunk{close: true})
		h.notify()
	}
	h.mu.Unlock()

	<-h.done

	h.mu.Lock()
	defer h.mu.Unlock()
	return h.failure
}
