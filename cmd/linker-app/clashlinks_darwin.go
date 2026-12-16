//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -Wno-deprecated-declarations
#cgo LDFLAGS: -framework CoreServices -framework CoreFoundation
#include <CoreServices/CoreServices.h>
#include <stdlib.h>

static CFStringRef cfstr(const char *s) { return CFStringCreateWithCString(NULL, s, kCFStringEncodingUTF8); }

// The bundle id handling scheme now, or NULL; the caller frees it.
static char *linker_default_handler(const char *scheme) {
	CFStringRef s = cfstr(scheme);
	if (s == NULL) return NULL;
	CFStringRef h = LSCopyDefaultHandlerForURLScheme(s);
	CFRelease(s);
	if (h == NULL) return NULL;
	CFIndex n = CFStringGetMaximumSizeForEncoding(CFStringGetLength(h), kCFStringEncodingUTF8) + 1;
	char *out = malloc(n);
	if (out != NULL && !CFStringGetCString(h, out, n, kCFStringEncodingUTF8)) { free(out); out = NULL; }
	CFRelease(h);
	return out;
}

static int linker_set_handler(const char *scheme, const char *bundle) {
	CFStringRef s = cfstr(scheme), b = cfstr(bundle);
	OSStatus st = -50; // paramErr
	if (s != NULL && b != NULL) st = LSSetDefaultHandlerForURLScheme(s, b);
	if (s != NULL) CFRelease(s);
	if (b != NULL) CFRelease(b);
	return (int)st;
}

static char *linker_bundle_id(void) {
	CFBundleRef main = CFBundleGetMainBundle();
	if (main == NULL) return NULL;
	CFStringRef id = CFBundleGetIdentifier(main);
	if (id == NULL) return NULL;
	CFIndex n = CFStringGetMaximumSizeForEncoding(CFStringGetLength(id), kCFStringEncodingUTF8) + 1;
	char *out = malloc(n);
	if (out != NULL && !CFStringGetCString(id, out, n, kCFStringEncodingUTF8)) { free(out); return NULL; }
	return out;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"
)

// clashSystem is clash:// in Launch Services. Linker's Info.plist does
// not declare clash (that would offer it for clash:// links with the
// switch off); turning it on asks Launch Services to make this bundle the
// handler, which macOS may confirm later. A snapshot is the previous
// handler's bundle id. Whether macOS accepts a scheme the bundle does not
// declare is checked on a Mac (docs/links.md).
type clashSystem struct{}

// clashOnMac stays false until the switch has been checked on a Mac
// (whether Launch Services accepts a scheme the bundle does not declare):
// the code is built, the switch is not offered.
const clashOnMac = false

func (clashSystem) Supported() bool { return clashOnMac && bundleID() != "" }

func (clashSystem) ID() string { return bundleID() }

func (clashSystem) Current() (string, error) { return clashHandler(), nil }

func (clashSystem) Snapshot() (string, error) {
	if cur := clashHandler(); cur != bundleID() {
		return cur, nil
	}
	return "", nil
}

// TakeOver fails only when Launch Services refuses; the Manager checks
// whether the change took.
func (clashSystem) TakeOver() error { return setClashHandler(bundleID()) }

// Restore puts back the previous app. With none before, or when it was
// uninstalled, Launch Services keeps Linker: the error is logged and
// Linker ignores clash:// links with the switch off.
func (clashSystem) Restore(prev string) error {
	if prev == "" {
		return errors.New("no previous app to put back; Launch Services cannot unset a handler")
	}
	if err := setClashHandler(prev); err != nil {
		return err
	}
	if got := clashHandler(); got != prev {
		return fmt.Errorf("macOS kept %q as the clash:// handler", got)
	}
	return nil
}

func bundleID() string {
	p := C.linker_bundle_id()
	if p == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}

func clashHandler() string {
	cs := C.CString("clash")
	defer C.free(unsafe.Pointer(cs))
	p := C.linker_default_handler(cs)
	if p == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}

func setClashHandler(bundle string) error {
	cs, cb := C.CString("clash"), C.CString(bundle)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(cb))
	if st := C.linker_set_handler(cs, cb); st != 0 {
		return fmt.Errorf("macOS refused to change the clash:// handler (%d)", int(st))
	}
	return nil
}
