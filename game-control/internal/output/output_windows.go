package output

import (
	"encoding/binary"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/jmcd2765-ux/fenr1r/game-control/internal/hid"
)

// Open prepares an output on this PC.
func Open(kind string) (Output, error) {
	switch kind {
	case Driver:
		return openDriver()
	case Windows:
		return &sender{last: map[hid.Device][]byte{hid.Keyboard: hid.Neutral(hid.Keyboard), hid.Mouse: hid.Neutral(hid.Mouse)}}, nil
	case Dry:
		return Recorder{}, nil
	}
	return nil, fmt.Errorf("unknown output %q", kind)
}

// ---- the virtual HID driver ----

var (
	hidDLL       = windows.NewLazySystemDLL("hid.dll")
	getHidGUID   = hidDLL.NewProc("HidD_GetHidGuid")
	getAttrs     = hidDLL.NewProc("HidD_GetAttributes")
	getPreparsed = hidDLL.NewProc("HidD_GetPreparsedData")
	freePrepared = hidDLL.NewProc("HidD_FreePreparsedData")
	getCaps      = hidDLL.NewProc("HidP_GetCaps")
)

const (
	fakerVendor, fakerProduct = 0xFE0F, 0x00FF
	hidpSuccess               = 0x00110000
)

type driver struct{ h windows.Handle }

// ErrNoDriver means FakerInput is not installed.
var ErrNoDriver = errors.New("the FakerInput driver is not installed")

// HasDriver reports whether the virtual HID driver is installed.
func HasDriver() bool {
	d, err := openDriver()
	if err != nil {
		return false
	}
	d.Close()
	return true
}

func openDriver() (Output, error) {
	var guid windows.GUID
	getHidGUID.Call(uintptr(unsafe.Pointer(&guid)))
	paths, err := windows.CM_Get_Device_Interface_List("", &guid, windows.CM_GET_DEVICE_INTERFACE_LIST_PRESENT)
	if err != nil {
		return nil, ErrNoDriver
	}
	for _, p := range paths {
		if h, ok := openControl(p); ok {
			return &driver{h}, nil
		}
	}
	return nil, ErrNoDriver
}

// openControl opens a HID interface if it is FakerInput's control collection.
func openControl(path string) (windows.Handle, bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, false
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
	// Asking for no access first avoids disturbing other people's devices.
	h, err := windows.CreateFile(p, 0, share, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h)
	at := struct {
		size                     uint32
		vendor, product, version uint16
	}{size: 12}
	if r, _, _ := getAttrs.Call(uintptr(h), uintptr(unsafe.Pointer(&at))); byte(r) == 0 || at.vendor != fakerVendor || at.product != fakerProduct {
		return 0, false
	}
	var pre uintptr
	if r, _, _ := getPreparsed.Call(uintptr(h), uintptr(unsafe.Pointer(&pre))); byte(r) == 0 {
		return 0, false
	}
	defer freePrepared.Call(pre)
	var caps struct {
		usage, page      uint16
		in, out, feature uint16
		reserved         [17]uint16
		nodes            uint16
		counts           [9]uint16
	}
	if r, _, _ := getCaps.Call(pre, uintptr(unsafe.Pointer(&caps))); r != hidpSuccess || caps.page != 0xFF00 || caps.usage != 1 || caps.out != 65 {
		return 0, false
	}
	w, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, share, nil, windows.OPEN_EXISTING, 0, 0)
	return w, err == nil
}

func (d *driver) Send(dev hid.Device, report []byte) error {
	var n uint32
	err := windows.WriteFile(d.h, fakerFrame(dev, report), &n, nil)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, windows.ERROR_DEVICE_NOT_CONNECTED), errors.Is(err, windows.ERROR_INVALID_HANDLE), errors.Is(err, windows.ERROR_FILE_NOT_FOUND):
		return fmt.Errorf("the FakerInput driver went away: %w", err)
	}
	// The driver refuses a report while Windows is still reading the last one.
	return fmt.Errorf("%w: %v", ErrBusy, err)
}

func (d *driver) Resume(hid.Device, []byte) {}
func (d *driver) Close() error              { return windows.CloseHandle(d.h) }

// ---- SendInput ----

var sendInput = windows.NewLazySystemDLL("user32.dll").NewProc("SendInput")

// input matches the 64-bit INPUT structure.
type input struct {
	kind uint32
	_    uint32
	data [32]byte
}

// sender works out which events lie between two reports.
type sender struct{ last map[hid.Device][]byte }

func key(u byte, down bool) (input, bool) {
	s, ok := scan[u]
	in := input{kind: 1}
	flags := uint32(0x0008) // scan codes, which games read directly
	if s&0xFF00 != 0 {
		flags |= 0x0001
	}
	if !down {
		flags |= 0x0002
	}
	binary.LittleEndian.PutUint16(in.data[2:], s&0xFF)
	binary.LittleEndian.PutUint32(in.data[4:], flags)
	return in, ok
}

func mouse(x, y, data int32, flags uint32) input {
	var in input
	binary.LittleEndian.PutUint32(in.data[0:], uint32(x))
	binary.LittleEndian.PutUint32(in.data[4:], uint32(y))
	binary.LittleEndian.PutUint32(in.data[8:], uint32(data))
	binary.LittleEndian.PutUint32(in.data[12:], flags)
	return in
}

func (s *sender) events(d hid.Device, r []byte) []input {
	var out []input
	last := s.last[d]
	if d == hid.Keyboard {
		was, is := held(last), held(r)
		// Modifiers go down before other keys and come up after them.
		for _, pass := range []struct{ down, mod bool }{{false, false}, {true, true}, {true, false}, {false, true}} {
			from, to := was, is
			if pass.down {
				from, to = is, was
			}
			for u := range from {
				if !to[u] && (u >= 0xE0) == pass.mod {
					if in, ok := key(u, pass.down); ok {
						out = append(out, in)
					}
				}
			}
		}
		return out
	}
	if x, y := int32(int16(binary.LittleEndian.Uint16(r[1:]))), int32(int16(binary.LittleEndian.Uint16(r[3:]))); x != 0 || y != 0 {
		out = append(out, mouse(x, y, 0, 0x0001))
	}
	buttons := []struct {
		down uint32
		data int32
	}{{0x0002, 0}, {0x0008, 0}, {0x0020, 0}, {0x0080, 1}, {0x0080, 2}}
	for i, b := range buttons {
		if was, is := last[0]>>i&1, r[0]>>i&1; is > was {
			out = append(out, mouse(0, 0, b.data, b.down))
		} else if is < was {
			out = append(out, mouse(0, 0, b.data, b.down*2))
		}
	}
	if w := int32(int8(r[5])); w != 0 {
		out = append(out, mouse(0, 0, w*120, 0x0800))
	}
	if p := int32(int8(r[6])); p != 0 {
		out = append(out, mouse(0, 0, p*120, 0x1000))
	}
	return out
}

func (s *sender) Send(d hid.Device, r []byte) error {
	ev := s.events(d, r)
	if len(ev) > 0 {
		if n, _, err := sendInput.Call(uintptr(len(ev)), uintptr(unsafe.Pointer(&ev[0])), unsafe.Sizeof(ev[0])); int(n) != len(ev) {
			return fmt.Errorf("Windows blocked the input. If the game runs as administrator, start it normally (%v)", err)
		}
	}
	s.last[d] = append([]byte(nil), r...)
	return nil
}

func (s *sender) Resume(d hid.Device, last []byte) { s.last[d] = append([]byte(nil), last...) }
func (s *sender) Close() error                     { return nil }
