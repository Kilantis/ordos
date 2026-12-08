//go:build native

// Package native owns the synchronous Rust handles used by entry search.
package native

/*
#cgo linux,amd64 LDFLAGS: ${SRCDIR}/../../../native/corpus/lib/linux_amd64/libordos_corpus.a -ldl -lpthread -lm -lgcc_s -lrt -lutil -lstdc++
#cgo linux,arm64 LDFLAGS: ${SRCDIR}/../../../native/corpus/lib/linux_arm64/libordos_corpus.a -ldl -lpthread -lm -lgcc_s -lrt -lutil -lstdc++
#cgo darwin,arm64 LDFLAGS: ${SRCDIR}/../../../native/corpus/lib/darwin_arm64/libordos_corpus.a -framework Security -framework CoreFoundation -framework IOKit -liconv -lc++
#include <stdlib.h>
#include <string.h>
void *ordos_corpus_open(unsigned int kind, const char *config, char **error);
char *ordos_corpus_call(const void *engine, const char *request);
char *ordos_corpus_close(void *engine);
void ordos_corpus_free(char *value);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"
)

type Handle struct {
	mu  sync.RWMutex
	ptr unsafe.Pointer
}

func Open(kind uint32, config any) (*Handle, error) {
	data, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	data = append(data, 0)
	input := (*C.char)(unsafe.Pointer(&data[0]))
	var failure *C.char
	ptr := C.ordos_corpus_open(C.uint(kind), input, &failure)
	runtime.KeepAlive(data)
	if ptr == nil {
		if failure == nil {
			return nil, errors.New("native engine did not open")
		}
		return nil, decode(failure, nil)
	}
	return &Handle{ptr: ptr}, nil
}

func (h *Handle) Call(request, result any) error {
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	data = append(data, 0)
	input := (*C.char)(unsafe.Pointer(&data[0]))
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.ptr == nil {
		return errors.New("native engine is closed")
	}
	reply := C.ordos_corpus_call(h.ptr, input)
	runtime.KeepAlive(data)
	return decode(reply, result)
}

func (h *Handle) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ptr == nil {
		return nil
	}
	ptr := h.ptr
	h.ptr = nil
	return decode(C.ordos_corpus_close(ptr), nil)
}

func decode(value *C.char, result any) error {
	if value == nil {
		return errors.New("native engine returned no response")
	}
	defer C.ordos_corpus_free(value)
	var reply struct {
		Error  string          `json:"error"`
		Result json.RawMessage `json:"result"`
	}
	size := C.strlen(value)
	if size > 32*1024*1024 {
		return errors.New("native response exceeds 32 MiB")
	}
	if err := json.Unmarshal(C.GoBytes(unsafe.Pointer(value), C.int(size)), &reply); err != nil {
		return fmt.Errorf("native response: %w", err)
	}
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(reply.Result, result)
}
