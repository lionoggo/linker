//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework Security -framework ServiceManagement
#import <Foundation/Foundation.h>
#import <Security/Security.h>
#import <ServiceManagement/ServiceManagement.h>
#include <stdlib.h>
#include <string.h>

// SMAppService.daemon for the plist in Contents/Library/LaunchDaemons
// (macOS 13+). Status: 0 not registered, 1 enabled, 2 requires approval,
// 3 not found; -1 before macOS 13.
static int linker_sm_status(const char *plist) {
	if (@available(macOS 13.0, *)) {
		@autoreleasepool {
			SMAppService *s = [SMAppService daemonServiceWithPlistName:[NSString stringWithUTF8String:plist]];
			return (int)s.status;
		}
	}
	return -1;
}

// Registers it; NULL when done, else the error (the caller frees it).
static char *linker_sm_register(const char *plist) {
	if (@available(macOS 13.0, *)) {
		@autoreleasepool {
			SMAppService *s = [SMAppService daemonServiceWithPlistName:[NSString stringWithUTF8String:plist]];
			NSError *err = nil;
			if ([s registerAndReturnError:&err]) return NULL;
			NSString *m = err ? [NSString stringWithFormat:@"%@ (%@ %ld)", err.localizedDescription, err.domain, (long)err.code] : @"registering failed";
			return strdup(m.UTF8String);
		}
	}
	return strdup("SMAppService needs macOS 13 or later");
}

// Whether this app is signed by a team (Developer ID). Ad hoc builds are not.
static int linker_has_team(void) {
	SecCodeRef code = NULL;
	SecStaticCodeRef disk = NULL;
	CFDictionaryRef info = NULL;
	int has = 0;
	if (SecCodeCopySelf(kSecCSDefaultFlags, &code) == errSecSuccess &&
	    SecCodeCopyStaticCode(code, kSecCSDefaultFlags, &disk) == errSecSuccess &&
	    SecCodeCopySigningInformation(disk, kSecCSSigningInformation, &info) == errSecSuccess && info) {
		CFStringRef team = CFDictionaryGetValue(info, kSecCodeInfoTeamIdentifier);
		has = team != NULL && CFStringGetLength(team) > 0;
	}
	if (info) CFRelease(info);
	if (disk) CFRelease(disk);
	if (code) CFRelease(code);
	return has;
}

// System Settings › General › Login Items & Extensions.
static void linker_sm_open_settings(void) {
	if (@available(macOS 13.0, *)) {
		[SMAppService openSystemSettingsLoginItems];
	}
}
*/
import "C"

import (
	"errors"
	"sync"
	"unsafe"

	"github.com/chenhg5/linker/internal/appshell"
)

// smDaemon is the Linker Helper bundled in this app, as SMAppService sees it.
type smDaemon struct{ plist string }

func (d smDaemon) Status() string {
	p := C.CString(d.plist)
	defer C.free(unsafe.Pointer(p))
	switch C.linker_sm_status(p) {
	case 0:
		return appshell.HelperNotRegistered
	case 1:
		return appshell.HelperEnabled
	case 2:
		return appshell.HelperRequiresApproval
	case 3:
		return appshell.HelperNotFound
	}
	return appshell.HelperUnavailable
}

func (d smDaemon) Register() error {
	p := C.CString(d.plist)
	defer C.free(unsafe.Pointer(p))
	return cError(C.linker_sm_register(p))
}

// cError is an error from a C string the caller frees (nil: no error).
func cError(e *C.char) error {
	if e == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(e))
	return errors.New(C.GoString(e))
}

func (smDaemon) OpenSettings() { C.linker_sm_open_settings() }

// signedByTeam: the app has a Developer ID signature.
var signedByTeam = sync.OnceValue(func() bool { return C.linker_has_team() == 1 })

// bundledHelper is this app's SMAppService Helper, or nil before macOS 13
// and in an app without a Developer ID signature: macOS ties the approval
// to the signature, and an ad hoc one changes with every build, so each
// update could ask for approval again or refuse. Those builds install the
// Helper with the administrator password.
func bundledHelper(label string) *smDaemon {
	if !signedByTeam() {
		return nil
	}
	d := &smDaemon{plist: label + ".daemon.plist"}
	if d.Status() == appshell.HelperUnavailable {
		return nil
	}
	return d
}
