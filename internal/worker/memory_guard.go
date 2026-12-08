package worker

import (
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

// guardOutput attaches asynchronous diagnostics to the command currently
// executing. The recorder applies the same secret masking as ordinary stderr.
type guardOutput struct {
	log       *recorder
	stream    io.Writer
	index     atomic.Int32
	queue     chan guardMessage
	done      chan struct{}
	dropped   atomic.Uint64
	closeOnce sync.Once
}

type guardMessage struct {
	index int
	data  []byte
}

func newGuardOutput(log *recorder, stream io.Writer) *guardOutput {
	if stream == nil {
		stream = io.Discard
	}
	w := &guardOutput{log: log, stream: stream, queue: make(chan guardMessage, 64), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		for message := range w.queue {
			output := w.log.streamFor(w.stream, message.index, protocol.Err)
			if dropped := w.dropped.Swap(0); dropped != 0 {
				fmt.Fprintf(output, "memory-guard: %d diagnostic records dropped during log backpressure\n", dropped)
			}
			_, _ = output.Write(message.data)
		}
	}()
	return w
}

// Logging must never stall monitoring or keep workload processes suspended
// while ordos is unreachable. A bounded queue keeps memory predictable.
func (w *guardOutput) Write(data []byte) (int, error) {
	message := guardMessage{index: int(w.index.Load()), data: append([]byte(nil), data...)}
	select {
	case w.queue <- message:
	default:
		w.dropped.Add(1)
	}
	return len(data), nil
}

func (w *guardOutput) Close() {
	w.closeOnce.Do(func() { close(w.queue); <-w.done })
}
