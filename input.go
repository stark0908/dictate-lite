package main

/*
#cgo pkg-config: libsystemd
#include <stdlib.h>
#include <systemd/sd-bus.h>

static int call_input_bridge(sd_bus *bus, const char *method,
                             const char *target, const char *text,
                             sd_bus_error *error, sd_bus_message **reply) {
	sd_bus_message *message = NULL;
	int result = sd_bus_message_new_method_call(
		bus, &message, "org.fcitx.Fcitx5", "/groq_dictate",
		"local.GroqDictate.Input1", method);
	if (result >= 0)
		result = sd_bus_message_set_auto_start(message, 0);
	if (result >= 0 && target)
		result = sd_bus_message_append(message, "ss", target, text);
	if (result >= 0)
		result = sd_bus_call(bus, message, 2000000, error, reply);
	sd_bus_message_unref(message);
	return result;
}

static int read_input_reply(sd_bus_message *reply, const char **text) {
	return sd_bus_message_read(reply, "s", text);
}
*/
import "C"

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"
)

const lostInputTargetReply = "input-target-lost"

var errInputTargetLost = errors.New("The original text field lost focus during dictation")

func captureInputTarget() (string, error) {
	target, err := callInputBridge("CaptureTarget", "", "")
	if err != nil {
		return "", err
	}
	if target == "" {
		return "", errors.New("Focus a text field supported by Fcitx 5 before starting dictation")
	}
	return target, nil
}

func commitTranscript(target, text string) error {
	if target == "" || !utf8.ValidString(text) || strings.IndexByte(text, 0) >= 0 {
		return errors.New("The transcript or its input target is invalid")
	}
	message, err := callInputBridge("CommitText", target, text)
	if err != nil {
		return err
	}
	if message == lostInputTargetReply {
		return errInputTargetLost
	}
	if message != "" {
		return errors.New(message)
	}
	return nil
}

func callInputBridge(method, target, text string) (string, error) {
	var bus *C.sd_bus
	if result := C.sd_bus_open_user(&bus); result < 0 {
		return "", fmt.Errorf("Could not open the desktop session bus: %w", syscall.Errno(-result))
	}
	defer C.sd_bus_unref(bus)

	methodName := C.CString(method)
	defer C.free(unsafe.Pointer(methodName))
	var inputTarget, transcript *C.char
	if target != "" {
		inputTarget = C.CString(target)
		transcript = C.CString(text)
		defer C.free(unsafe.Pointer(inputTarget))
		defer C.free(unsafe.Pointer(transcript))
	}

	var busError C.sd_bus_error
	defer C.sd_bus_error_free(&busError)
	var reply *C.sd_bus_message
	result := C.call_input_bridge(bus, methodName, inputTarget, transcript, &busError, &reply)
	if result < 0 {
		switch C.GoString(busError.name) {
		case "org.freedesktop.DBus.Error.NameHasNoOwner",
			"org.freedesktop.DBus.Error.ServiceUnknown",
			"org.freedesktop.DBus.Error.UnknownObject",
			"org.freedesktop.DBus.Error.UnknownMethod":
			return "", errors.New("The Fcitx 5 dictation add-on is unavailable")
		default:
			return "", fmt.Errorf("The direct-input request failed: %w", syscall.Errno(-result))
		}
	}
	defer C.sd_bus_message_unref(reply)
	var value *C.char
	if C.read_input_reply(reply, &value) <= 0 {
		return "", errors.New("The Fcitx 5 dictation add-on returned an invalid reply")
	}
	return C.GoString(value), nil
}
