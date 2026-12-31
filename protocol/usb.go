package protocol

/*
#cgo linux pkg-config: hidapi-hidraw
#cgo !linux pkg-config: hidapi

#include <hidapi.h>
#include <stdlib.h>
#include <wchar.h>

static char* wstr_to_utf8(const wchar_t* wstr) {
	if (!wstr) return NULL;
	size_t len = wcslen(wstr);
	size_t mb_len = len * 6 + 1;
	char* buf = (char*)malloc(mb_len);
	if (!buf) return NULL;
	wcstombs(buf, wstr, mb_len);
	return buf;
}

static wchar_t* utf8_to_wstr(const char* utf8) {
	if (!utf8) return NULL;
	size_t len = mbstowcs(NULL, utf8, 0);
	if (len == (size_t)-1) return NULL;
	wchar_t* buf = (wchar_t*)malloc((len + 1) * sizeof(wchar_t));
	if (!buf) return NULL;
	mbstowcs(buf, utf8, len + 1);
	return buf;
}
*/
import "C"

import (
	"fmt"
	"log"
	"sync"
	"unsafe"
)

const usbReportSize = 65
const errorRetries = 4

type USBTransport struct {
	dev    *C.hid_device
	closed bool
	mu     sync.Mutex
}

type DeviceInfo struct {
	Path         string
	Product      string
	SerialNumber string
	VendorID     int
	ProductID    int
}

func wstrToGo(wstr *C.wchar_t) string {
	if wstr == nil {
		return ""
	}
	cstr := C.wstr_to_utf8(wstr)
	if cstr == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(cstr))
	return C.GoString(cstr)
}

func EnumerateUSB() []DeviceInfo {
	var info []DeviceInfo
	log.Printf("enumerating USB devices (VID=0x%04x PID=0x%04x)", VENDOR_ID, PRODUCT_ID)
	devs := C.hid_enumerate(C.ushort(VENDOR_ID), C.ushort(PRODUCT_ID))
	if devs == nil {
		log.Printf("hid_enumerate returned nil (no devices)")
		return info
	}
	defer C.hid_free_enumeration(devs)

	for cur := devs; cur != nil; cur = cur.next {
		d := DeviceInfo{
			Path:         C.GoString(cur.path),
			Product:      wstrToGo(cur.product_string),
			SerialNumber: wstrToGo(cur.serial_number),
			VendorID:     int(cur.vendor_id),
			ProductID:    int(cur.product_id),
		}
		log.Printf("enum: %s path=%s vid=0x%04x pid=0x%04x", d.Product, d.Path, d.VendorID, d.ProductID)
		info = append(info, d)
	}
	return info
}

func OpenUSB(index int) (*USBTransport, error) {
	devices := EnumerateUSB()
	if len(devices) == 0 {
		return nil, fmt.Errorf("no PARCP USB device found")
	}
	if index < 0 || index >= len(devices) {
		return nil, fmt.Errorf("device index %d out of range (0-%d)", index, len(devices)-1)
	}
	log.Printf("opening device %d: %s", index, devices[index].Path)
	cpath := C.CString(devices[index].Path)
	defer C.free(unsafe.Pointer(cpath))

	dev := C.hid_open_path(cpath)
	if dev == nil {
		return nil, fmt.Errorf("failed to open USB device")
	}
	log.Printf("device opened OK")
	return &USBTransport{dev: dev}, nil
}

// usb_send — matches C's usb_transmit_block:
// retries up to ERROR_RETRIES times if usb_send returns fewer bytes than expected
func (t *USBTransport) sendRaw(data []byte) error {
	var buf [usbReportSize]byte
	buf[0] = 0
	n := copy(buf[1:], data)
	for attempt := 0; attempt < errorRetries; attempt++ {
		ret, err := C.hid_send_feature_report(t.dev, (*C.uchar)(unsafe.Pointer(&buf[0])), usbReportSize)
		if err == nil && int(ret)-1 >= n {
			return nil
		}
		if attempt > 0 {
			log.Printf("%d. error sending block(%d) = %v", attempt, len(data), err)
		}
	}
	return fmt.Errorf("usb_send failed after %d attempts", errorRetries)
}

// GetBusy — matches C's get_busy: sends command 0x07, reads 6-byte info packet, returns BUSY (buf[3])
func (t *USBTransport) GetBusy() (bool, error) {
	hdr := []byte{0x07, 0x00}
	if err := t.sendRaw(hdr); err != nil {
		return false, err
	}
	raw, err := t.recvRaw()
	if err != nil {
		return false, err
	}
	if len(raw) < 6 {
		return false, fmt.Errorf("short response: %d bytes", len(raw))
	}
	busy := raw[3] != 0
	log.Printf("getBusy: proto=%d fw=%d.%d busy=%v err=%d", raw[0], raw[1], raw[2], busy, raw[5])
	return busy, nil
}

// set_mode(0) — matches C's SET_INPUT: command 0x05 with param 0 = INPUT
func (t *USBTransport) SetModeInput() {
	t.sendRaw([]byte{0x05, 0x00}) // ignore error
}

// set_strobe(1) — matches C's STROBE_HIGH: command 0x06 with param 1 = HIGH
func (t *USBTransport) SetStrobeHigh() {
	t.sendRaw([]byte{0x06, 0x01}) // ignore error
}

// set_strobe(0) — matches C's STROBE_LOW inside wait_before_read for client before a read
func (t *USBTransport) SetStrobeLow() {
	t.sendRaw([]byte{0x06, 0x00}) // ignore error
}

// usb_receive — matches C's usb_receive: single call, returns data after report ID
func (t *USBTransport) recvRaw() ([]byte, error) {
	var buf [usbReportSize]byte
	buf[0] = 0
	ret, err := C.hid_get_feature_report(t.dev, (*C.uchar)(unsafe.Pointer(&buf[0])), usbReportSize)
	if err != nil {
		return nil, fmt.Errorf("usb_receive: %w", err)
	}
	if ret <= 1 {
		return nil, nil
	}
	n := int(ret) - 1
	out := make([]byte, n)
	copy(out, buf[1:1+n])
	return out, nil
}

func (t *USBTransport) sendWriteSetup(totalSize int, firstChunk []byte) error {
	hdr := []byte{0x03, byte(totalSize >> 16), byte(totalSize >> 8), byte(totalSize)}
	frame := append(hdr, firstChunk...)
	return t.sendRaw(frame)
}

func (t *USBTransport) sendDataBlock(offset int, data []byte) error {
	hdr := []byte{0x08, byte(offset >> 16), byte(offset >> 8), byte(offset)}
	frame := append(hdr, data...)
	return t.sendRaw(frame)
}

func (t *USBTransport) sendReadSetup(totalSize int) error {
	hdr := []byte{0x01, byte(totalSize >> 16), byte(totalSize >> 8), byte(totalSize)}
	return t.sendRaw(hdr)
}

func (t *USBTransport) Write(data []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.dev == nil {
		return 0, ErrDisconnected
	}

	n := len(data)
	if n == 0 {
		return 0, nil
	}
	offset := 0
	remaining := n

	// Match C exactly (USB build):
	//   parcplow.c, client_write_block(): lbl = USB_BLOCK_SIZE-1;
	//     usb_set_client_write_size(n, block); offset += lbl; n -= lbl
	//   parcplow.c, server_write_block(): identical first-lbl pattern
	//   parcp-usb.c, usb_set_client_write_size(): to_send = MIN(n, 60);
	//     memcpy(buffer+4, block, to_send)
	//   parcp-usb.c, usb_set_server_write_size(): same
	// The first report carries min(n, 60) bytes (fills the 64-byte HID report),
	// but the firmware consumes at most 59 from the initial 0x03/0x04 and
	// advances by 59 (see the even-size correction in C usb_read_block()).
	// So sendLen (60) and lbl (59) differ on purpose, and the last byte of a
	// full first report is sent again at the start of the next one.
	lbl := USB_BLOCK_SIZE - 1
	if lbl > remaining {
		lbl = remaining
	}
	sendLen := USB_BLOCK_SIZE
	if sendLen > remaining {
		sendLen = remaining
	}
	if err := t.sendWriteSetup(n, data[offset:offset+sendLen]); err != nil {
		return 0, err
	}
	offset += lbl
	remaining -= lbl

	for remaining > 0 {
		lbl = USB_BLOCK_SIZE
		if lbl > remaining {
			lbl = remaining
		}
		if err := t.sendDataBlock(offset, data[offset:offset+lbl]); err != nil {
			return 0, err
		}
		offset += lbl
		remaining -= lbl
	}

	return n, nil
}

// readLocked — matches C's client_read_block exactly:
//
//	usb_set_client_read_size(n)
//	loop: usb_read_block for each chunk (59 first, 60 subsequent)
//	NO retry (C code exits on error via errexit)
func (t *USBTransport) readLocked(data []byte) (int, error) {
	n := len(data)
	if n == 0 {
		return 0, nil
	}

	if err := t.sendReadSetup(n); err != nil {
		return 0, err
	}

	total := 0
	for total < n {
		raw, err := t.recvRaw()
		if err != nil {
			return total, fmt.Errorf("%w (%v)", ErrNoResponse, err)
		}
		if len(raw) < 4 {
			return total, fmt.Errorf("%w (short response: %d bytes)", ErrNoResponse, len(raw))
		}

		dataCount := int(raw[0])
		if dataCount <= 0 {
			return total, fmt.Errorf("%w (%d of %d bytes received)", ErrNoResponse, total, n)
		}
		avail := len(raw) - 4
		if avail < 0 {
			return total, fmt.Errorf("short response: %d bytes", len(raw))
		}
		chunk := dataCount
		if chunk > avail {
			chunk = avail
		}
		if total+chunk > n {
			chunk = n - total
		}
		copy(data[total:], raw[4:4+chunk])
		total += chunk
		if total >= n {
			break
		}
	}

	return total, nil
}

func (t *USBTransport) Read(data []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.dev == nil {
		return 0, ErrDisconnected
	}
	return t.readLocked(data)
}

func (t *USBTransport) ReadAll(data []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.dev == nil {
		return ErrDisconnected
	}
	_, err := t.readLocked(data)
	return err
}

func (t *USBTransport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.dev == nil {
		return nil
	}
	t.closed = true
	C.hid_close(t.dev)
	t.dev = nil
	return nil
}

func init() {
	C.hid_init()
}
