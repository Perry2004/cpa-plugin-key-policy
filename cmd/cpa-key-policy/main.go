//go:build cshared

package main

/*
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

typedef struct {
	void* ptr;
	size_t len;
} cliproxy_buffer;

typedef int (*cliproxy_host_call_fn)(void*, const char*, const uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_host_free_fn)(void*, size_t);

typedef struct {
	uint32_t abi_version;
	void* host_ctx;
	cliproxy_host_call_fn call;
	cliproxy_host_free_fn free_buffer;
} cliproxy_host_api;

typedef int (*cliproxy_plugin_call_fn)(char*, uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_plugin_free_fn)(void*, size_t);
typedef void (*cliproxy_plugin_shutdown_fn)(void);

typedef struct {
	uint32_t abi_version;
	cliproxy_plugin_call_fn call;
	cliproxy_plugin_free_fn free_buffer;
	cliproxy_plugin_shutdown_fn shutdown;
} cliproxy_plugin_api;

// The API table supplied to init can be stack allocated. Retain its
// fields by value, and use the host allocator for every returned buffer.
static int read_models(cliproxy_host_api host, cliproxy_buffer *out) {
 return host.call(host.host_ctx, "host.auth.models", (const uint8_t *)"{}", 2, out);
}
static void release_models(cliproxy_host_api host, cliproxy_buffer out) {
 host.free_buffer(out.ptr, out.len);
}

extern int cliproxyPluginCall(char*, uint8_t*, size_t, cliproxy_buffer*);
extern void cliproxyPluginFree(void*, size_t);
extern void cliproxyPluginShutdown(void);
*/
import "C"

import (
	"math"
	"sync"
	"unsafe"

	"cpa-key-policy/internal/plugin"
)

// C.GoBytes takes a C.int length, so cap buffer copies at math.MaxInt32 to avoid overflow.
const maxGoBytesLen = math.MaxInt32

// Calls take an instance lease under mu. Unpublish before waiting so that
// neither lifecycle nor application locks are held across host callbacks.
type instance struct {
	app   *plugin.App
	calls sync.WaitGroup
}

var mu sync.Mutex
var current *instance

func replace(next *instance) {
	mu.Lock()
	old := current
	current = next
	mu.Unlock()
	if old != nil {
		old.calls.Wait()
		old.app.Shutdown()
	}
}

func modelsCallback(host *C.cliproxy_host_api) plugin.HostModels {
	if host == nil || uint32(host.abi_version) != plugin.ABIVersion || host.host_ctx == nil ||
		host.call == nil || host.free_buffer == nil {
		return nil
	}
	table := *host
	return func() []byte {
		var out C.cliproxy_buffer
		rc := C.read_models(table, &out)
		if out.ptr == nil {
			return nil
		}
		defer C.release_models(table, out)
		if rc != 0 || out.len == 0 || out.len > maxGoBytesLen {
			return nil
		}
		return C.GoBytes(out.ptr, C.int(out.len))
	}
}

func main() {}

//export cliproxy_plugin_init
func cliproxy_plugin_init(host *C.cliproxy_host_api, api *C.cliproxy_plugin_api) C.int {
	if api == nil {
		return 1
	}
	replace(&instance{app: plugin.NewAppWithHost(modelsCallback(host))})
	api.abi_version = C.uint32_t(plugin.ABIVersion)
	api.call = C.cliproxy_plugin_call_fn(C.cliproxyPluginCall)
	api.free_buffer = C.cliproxy_plugin_free_fn(C.cliproxyPluginFree)
	api.shutdown = C.cliproxy_plugin_shutdown_fn(C.cliproxyPluginShutdown)
	return 0
}

//export cliproxyPluginCall
func cliproxyPluginCall(method *C.char, request *C.uint8_t, requestLen C.size_t, response *C.cliproxy_buffer) C.int {
	if response != nil {
		response.ptr = nil
		response.len = 0
	}
	if method == nil || C.strnlen(method, 256) == 256 {
		writeResponse(response, plugin.ErrorEnvelope("invalid_method", "invalid method", 400))
		return 1
	}
	if response == nil || requestLen > maxGoBytesLen || (requestLen > 0 && request == nil) {
		writeResponse(response, plugin.ErrorEnvelope("invalid_request", "invalid request buffer", 400))
		return 1
	}
	mu.Lock()
	active := current
	if active != nil {
		active.calls.Add(1)
	}
	mu.Unlock()
	if active == nil {
		return 1
	}
	defer active.calls.Done()
	var requestBytes []byte
	if request != nil && requestLen > 0 {
		requestBytes = C.GoBytes(unsafe.Pointer(request), C.int(requestLen))
	}
	raw, err := active.app.HandleMethod(C.GoString(method), requestBytes)
	if err != nil {
		writeResponse(response, plugin.ErrorEnvelope("plugin_error", err.Error(), 500))
		return 1
	}
	writeResponse(response, raw)
	return 0
}

//export cliproxyPluginFree
func cliproxyPluginFree(ptr unsafe.Pointer, _ C.size_t) {
	if ptr != nil {
		C.free(ptr)
	}
}

//export cliproxyPluginShutdown
func cliproxyPluginShutdown() {
	replace(nil)
}

func writeResponse(response *C.cliproxy_buffer, raw []byte) {
	if response == nil || len(raw) == 0 {
		return
	}
	ptr := C.CBytes(raw)
	if ptr == nil {
		return
	}
	response.ptr = ptr
	response.len = C.size_t(len(raw))
}
