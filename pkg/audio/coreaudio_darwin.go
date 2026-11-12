//go:build darwin

package audio

/*
#cgo LDFLAGS: -framework CoreAudio -framework CoreFoundation
#include <stdlib.h>
#include <CoreAudio/CoreAudio.h>
#include <CoreFoundation/CoreFoundation.h>

// Returns a malloc'd UTF-8 string with the current system default output
// device name. Returns NULL on error. Caller must free().
static char* ux_default_output_device_name(void) {
    AudioDeviceID deviceID = 0;
    UInt32 size = sizeof(deviceID);
    AudioObjectPropertyAddress addr;
    addr.mSelector = kAudioHardwarePropertyDefaultOutputDevice;
    addr.mScope    = kAudioObjectPropertyScopeGlobal;
    addr.mElement  = kAudioObjectPropertyElementMain;

    OSStatus err = AudioObjectGetPropertyData(
        kAudioObjectSystemObject, &addr, 0, NULL, &size, &deviceID);
    if (err != noErr || deviceID == 0) {
        return NULL;
    }

    CFStringRef name = NULL;
    size = sizeof(name);
    AudioObjectPropertyAddress nameAddr;
    nameAddr.mSelector = kAudioObjectPropertyName;
    nameAddr.mScope    = kAudioObjectPropertyScopeGlobal;
    nameAddr.mElement  = kAudioObjectPropertyElementMain;

    err = AudioObjectGetPropertyData(deviceID, &nameAddr, 0, NULL, &size, &name);
    if (err != noErr || name == NULL) {
        return NULL;
    }

    CFIndex maxLen = CFStringGetMaximumSizeForEncoding(
        CFStringGetLength(name), kCFStringEncodingUTF8) + 1;
    char* buf = (char*)malloc((size_t)maxLen);
    if (buf == NULL) {
        CFRelease(name);
        return NULL;
    }
    if (!CFStringGetCString(name, buf, maxLen, kCFStringEncodingUTF8)) {
        free(buf);
        CFRelease(name);
        return NULL;
    }
    CFRelease(name);
    return buf;
}

// Returns a malloc'd UTF-8 copy of the device name, or NULL on error.
static char* ux_copy_device_name(AudioDeviceID deviceID) {
    CFStringRef name = NULL;
    UInt32 size = sizeof(name);
    AudioObjectPropertyAddress addr;
    addr.mSelector = kAudioObjectPropertyName;
    addr.mScope    = kAudioObjectPropertyScopeGlobal;
    addr.mElement  = kAudioObjectPropertyElementMain;
    if (AudioObjectGetPropertyData(deviceID, &addr, 0, NULL, &size, &name) != noErr || name == NULL) {
        return NULL;
    }
    CFIndex maxLen = CFStringGetMaximumSizeForEncoding(
        CFStringGetLength(name), kCFStringEncodingUTF8) + 1;
    char* buf = (char*)malloc((size_t)maxLen);
    if (buf != NULL && !CFStringGetCString(name, buf, maxLen, kCFStringEncodingUTF8)) {
        free(buf);
        buf = NULL;
    }
    CFRelease(name);
    return buf;
}

static int ux_has_output_streams(AudioDeviceID deviceID) {
    UInt32 size = 0;
    AudioObjectPropertyAddress addr;
    addr.mSelector = kAudioDevicePropertyStreams;
    addr.mScope    = kAudioObjectPropertyScopeOutput;
    addr.mElement  = kAudioObjectPropertyElementMain;
    if (AudioObjectGetPropertyDataSize(deviceID, &addr, 0, NULL, &size) != noErr) {
        return 0;
    }
    return size > 0;
}

// Returns a calloc'd array of malloc'd UTF-8 names for the output-capable devices,
// with *count set to the number of names. Returns NULL when the device list cannot
// be read; on success the array is never NULL, even when empty. The caller frees
// each name and the array.
static char** ux_output_device_names(int* count) {
    *count = 0;
    AudioObjectPropertyAddress devAddr;
    devAddr.mSelector = kAudioHardwarePropertyDevices;
    devAddr.mScope    = kAudioObjectPropertyScopeGlobal;
    devAddr.mElement  = kAudioObjectPropertyElementMain;

    UInt32 size = 0;
    if (AudioObjectGetPropertyDataSize(kAudioObjectSystemObject, &devAddr, 0, NULL, &size) != noErr) {
        return NULL;
    }
    UInt32 total = size / sizeof(AudioDeviceID);
    AudioDeviceID* ids = (AudioDeviceID*)malloc(size > 0 ? size : sizeof(AudioDeviceID));
    if (ids == NULL) {
        return NULL;
    }
    if (size > 0 && AudioObjectGetPropertyData(kAudioObjectSystemObject, &devAddr, 0, NULL, &size, ids) != noErr) {
        free(ids);
        return NULL;
    }
    char** names = (char**)calloc(total > 0 ? total : 1, sizeof(char*));
    if (names == NULL) {
        free(ids);
        return NULL;
    }
    int n = 0;
    for (UInt32 i = 0; i < total; i++) {
        if (!ux_has_output_streams(ids[i])) {
            continue;
        }
        char* name = ux_copy_device_name(ids[i]);
        if (name != NULL) {
            names[n++] = name;
        }
    }
    free(ids);
    *count = n;
    return names;
}
*/
import "C"

import (
	"sort"
	"unsafe"
)

// SystemDefaultOutputName returns the live system default output device name
// queried directly from CoreAudio, bypassing PortAudio's cached state.
// Returns "" if it cannot be obtained.
func SystemDefaultOutputName() string {
	cstr := C.ux_default_output_device_name()
	if cstr == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(cstr))
	return C.GoString(cstr)
}

// SystemOutputDeviceNames returns the sorted names of the output-capable devices
// currently known to CoreAudio. It never touches PortAudio, so it is cheap to poll.
// Returns nil if the device list cannot be read.
func SystemOutputDeviceNames() []string {
	var count C.int
	arr := C.ux_output_device_names(&count)
	if arr == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(arr))
	items := unsafe.Slice(arr, int(count))
	names := make([]string, 0, len(items))
	for _, cstr := range items {
		names = append(names, C.GoString(cstr))
		C.free(unsafe.Pointer(cstr))
	}
	sort.Strings(names)
	return names
}
