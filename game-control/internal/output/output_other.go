//go:build !windows

package output

import "errors"

// ErrNoDriver means FakerInput is not installed.
var ErrNoDriver = errors.New("the FakerInput driver is not installed")

// HasDriver reports whether the virtual HID driver is installed.
func HasDriver() bool { return false }

// Open only knows the dry output away from Windows.
func Open(kind string) (Output, error) {
	if kind == Dry {
		return Recorder{}, nil
	}
	return nil, errors.New("only available on Windows")
}
