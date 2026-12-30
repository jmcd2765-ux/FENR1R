"""HID report descriptors. These bytes are what the host reads at plug-in time.

Each device is its own HID interface with one input report and no report ID, so
the bytes in reports.py go on the wire exactly as laid out here.
"""

from __future__ import annotations

from dataclasses import dataclass

# ---------------------------------------------------------------------------
# Keyboard: the boot-protocol layout from the HID 1.11 spec, appendix B.1.
#   byte 0    modifiers   bit0 LCtrl .. bit3 LGUI, bit4 RCtrl .. bit7 RGUI
#   byte 1    reserved    always 0
#   byte 2-7  key slots   up to six usage codes, 0 = empty
# Output report (host -> device), 1 byte: Num, Caps, Scroll, Compose, Kana LEDs
# ---------------------------------------------------------------------------
KEYBOARD_DESCRIPTOR = bytes([
    0x05, 0x01,        # Usage Page (Generic Desktop)
    0x09, 0x06,        # Usage (Keyboard)
    0xA1, 0x01,        # Collection (Application)
    0x05, 0x07,        #   Usage Page (Keyboard/Keypad)
    0x19, 0xE0,        #   Usage Minimum (Left Control)
    0x29, 0xE7,        #   Usage Maximum (Right GUI)
    0x15, 0x00,        #   Logical Minimum (0)
    0x25, 0x01,        #   Logical Maximum (1)
    0x75, 0x01,        #   Report Size (1)
    0x95, 0x08,        #   Report Count (8)
    0x81, 0x02,        #   Input (Data, Variable, Absolute)   modifiers
    0x95, 0x01,        #   Report Count (1)
    0x75, 0x08,        #   Report Size (8)
    0x81, 0x01,        #   Input (Constant)                   reserved
    0x95, 0x05,        #   Report Count (5)
    0x75, 0x01,        #   Report Size (1)
    0x05, 0x08,        #   Usage Page (LEDs)
    0x19, 0x01,        #   Usage Minimum (Num Lock)
    0x29, 0x05,        #   Usage Maximum (Kana)
    0x91, 0x02,        #   Output (Data, Variable, Absolute)  LEDs
    0x95, 0x01,        #   Report Count (1)
    0x75, 0x03,        #   Report Size (3)
    0x91, 0x01,        #   Output (Constant)                  LED padding
    0x95, 0x06,        #   Report Count (6)
    0x75, 0x08,        #   Report Size (8)
    0x15, 0x00,        #   Logical Minimum (0)
    0x25, 0x65,        #   Logical Maximum (101)
    0x05, 0x07,        #   Usage Page (Keyboard/Keypad)
    0x19, 0x00,        #   Usage Minimum (0)
    0x29, 0x65,        #   Usage Maximum (101)
    0x81, 0x00,        #   Input (Data, Array)                key slots
    0xC0,              # End Collection
])

# ---------------------------------------------------------------------------
# Relative mouse. 16-bit X/Y so a fast turn is not clipped at 127 counts.
#   byte 0    buttons   bit0 left, 1 right, 2 middle, 3 back, 4 forward
#   byte 1-2  dx        int16 little-endian, right is positive
#   byte 3-4  dy        int16 little-endian, down is positive
#   byte 5    wheel     int8, away from the user is positive
#   byte 6    pan       int8, right is positive
# ---------------------------------------------------------------------------
_MOUSE_BUTTONS = [
    0x05, 0x01,        # Usage Page (Generic Desktop)
    0x09, 0x02,        # Usage (Mouse)
    0xA1, 0x01,        # Collection (Application)
    0x09, 0x01,        #   Usage (Pointer)
    0xA1, 0x00,        #   Collection (Physical)
    0x05, 0x09,        #     Usage Page (Button)
    0x19, 0x01,        #     Usage Minimum (1)
    0x29, 0x05,        #     Usage Maximum (5)
    0x15, 0x00,        #     Logical Minimum (0)
    0x25, 0x01,        #     Logical Maximum (1)
    0x95, 0x05,        #     Report Count (5)
    0x75, 0x01,        #     Report Size (1)
    0x81, 0x02,        #     Input (Data, Variable, Absolute) buttons
    0x95, 0x01,        #     Report Count (1)
    0x75, 0x03,        #     Report Size (3)
    0x81, 0x01,        #     Input (Constant)                 padding
]
_WHEEL = [
    0x05, 0x01,        #     Usage Page (Generic Desktop)
    0x09, 0x38,        #     Usage (Wheel)
    0x15, 0x81,        #     Logical Minimum (-127)
    0x25, 0x7F,        #     Logical Maximum (127)
    0x75, 0x08,        #     Report Size (8)
    0x95, 0x01,        #     Report Count (1)
    0x81, 0x06,        #     Input (Data, Variable, Relative) wheel
]
MOUSE_DESCRIPTOR = bytes(_MOUSE_BUTTONS + [
    0x05, 0x01,        #     Usage Page (Generic Desktop)
    0x09, 0x30,        #     Usage (X)
    0x09, 0x31,        #     Usage (Y)
    0x16, 0x01, 0x80,  #     Logical Minimum (-32767)
    0x26, 0xFF, 0x7F,  #     Logical Maximum (32767)
    0x75, 0x10,        #     Report Size (16)
    0x95, 0x02,        #     Report Count (2)
    0x81, 0x06,        #     Input (Data, Variable, Relative) dx, dy
] + _WHEEL + [
    0x05, 0x0C,        #     Usage Page (Consumer)
    0x0A, 0x38, 0x02,  #     Usage (AC Pan)
    0x95, 0x01,        #     Report Count (1)
    0x81, 0x06,        #     Input (Data, Variable, Relative) pan
    0xC0,              #   End Collection
    0xC0,              # End Collection
])

# ---------------------------------------------------------------------------
# Absolute pointer, the way a VM "USB tablet" works.
#   byte 0    buttons   same bits as the relative mouse
#   byte 1-2  x         uint16 little-endian, 0 = left edge, 32767 = right
#   byte 3-4  y         uint16 little-endian, 0 = top edge, 32767 = bottom
#   byte 5    wheel     int8
# ---------------------------------------------------------------------------
ABS_MOUSE_DESCRIPTOR = bytes(_MOUSE_BUTTONS + [
    0x05, 0x01,        #     Usage Page (Generic Desktop)
    0x09, 0x30,        #     Usage (X)
    0x09, 0x31,        #     Usage (Y)
    0x15, 0x00,        #     Logical Minimum (0)
    0x26, 0xFF, 0x7F,  #     Logical Maximum (32767)
    0x75, 0x10,        #     Report Size (16)
    0x95, 0x02,        #     Report Count (2)
    0x81, 0x02,        #     Input (Data, Variable, Absolute) x, y
] + _WHEEL + [
    0xC0,              #   End Collection
    0xC0,              # End Collection
])

# ---------------------------------------------------------------------------
# Gamepad. An all-zero report is fully neutral.
#   byte 0-1   buttons   bits listed in usages.PAD_BUTTONS
#   byte 2     hat       low nibble: 0 released, 1 up, 2 up-right .. 8 up-left
#   byte 3-4   left X    int16 little-endian, right is positive
#   byte 5-6   left Y    int16 little-endian, down is positive (HID convention)
#   byte 7-8   right X   int16 little-endian
#   byte 9-10  right Y   int16 little-endian
#   byte 11    left trigger   uint8, 0 released, 255 full
#   byte 12    right trigger  uint8
# ---------------------------------------------------------------------------
GAMEPAD_DESCRIPTOR = bytes([
    0x05, 0x01,        # Usage Page (Generic Desktop)
    0x09, 0x05,        # Usage (Game Pad)
    0xA1, 0x01,        # Collection (Application)
    0x05, 0x09,        #   Usage Page (Button)
    0x19, 0x01,        #   Usage Minimum (1)
    0x29, 0x10,        #   Usage Maximum (16)
    0x15, 0x00,        #   Logical Minimum (0)
    0x25, 0x01,        #   Logical Maximum (1)
    0x75, 0x01,        #   Report Size (1)
    0x95, 0x10,        #   Report Count (16)
    0x81, 0x02,        #   Input (Data, Variable, Absolute)   buttons
    0x05, 0x01,        #   Usage Page (Generic Desktop)
    0x09, 0x39,        #   Usage (Hat Switch)
    0x15, 0x01,        #   Logical Minimum (1)
    0x25, 0x08,        #   Logical Maximum (8)
    0x35, 0x00,        #   Physical Minimum (0)
    0x46, 0x3B, 0x01,  #   Physical Maximum (315)
    0x65, 0x14,        #   Unit (Degrees)
    0x75, 0x04,        #   Report Size (4)
    0x95, 0x01,        #   Report Count (1)
    0x81, 0x42,        #   Input (Data, Variable, Absolute, Null State) hat
    0x65, 0x00,        #   Unit (None)
    0x45, 0x00,        #   Physical Maximum (0)  -> same as logical
    0x75, 0x04,        #   Report Size (4)
    0x95, 0x01,        #   Report Count (1)
    0x81, 0x01,        #   Input (Constant)                   padding
    0x09, 0x30,        #   Usage (X)    left stick X
    0x09, 0x31,        #   Usage (Y)    left stick Y
    0x09, 0x32,        #   Usage (Z)    right stick X
    0x09, 0x35,        #   Usage (Rz)   right stick Y
    0x16, 0x00, 0x80,  #   Logical Minimum (-32768), so SDL centres on exactly 0
    0x26, 0xFF, 0x7F,  #   Logical Maximum (32767)
    0x75, 0x10,        #   Report Size (16)
    0x95, 0x04,        #   Report Count (4)
    0x81, 0x02,        #   Input (Data, Variable, Absolute)   sticks
    0x05, 0x02,        #   Usage Page (Simulation Controls)
    0x09, 0xC5,        #   Usage (Brake)        left trigger
    0x09, 0xC4,        #   Usage (Accelerator)  right trigger
    0x15, 0x00,        #   Logical Minimum (0)
    0x26, 0xFF, 0x00,  #   Logical Maximum (255)
    0x75, 0x08,        #   Report Size (8)
    0x95, 0x02,        #   Report Count (2)
    0x81, 0x02,        #   Input (Data, Variable, Absolute)   triggers
    0xC0,              # End Collection
])


@dataclass(frozen=True)
class DeviceSpec:
    """Everything a transport needs to know to present one HID device."""

    name: str
    product: str
    descriptor: bytes
    report_length: int
    product_id: int
    usb_subclass: int = 0  # 1 = boot interface
    usb_protocol: int = 0  # 1 = keyboard, 2 = mouse (boot interfaces only)


# 0x1209 is the open-source vendor ID run by pid.codes, whose first PIDs are
# set aside for testing. Get your own PID before distributing hardware.
VENDOR_ID = 0x1209
COMPOSITE_PRODUCT_ID = 0x0001
VERSION = 0x0100
MANUFACTURER = "Fenr1r"

DEVICES: dict[str, DeviceSpec] = {
    d.name: d for d in (
        DeviceSpec("keyboard", "Fenr1r Keyboard", KEYBOARD_DESCRIPTOR, 8,
                   0x0002, usb_subclass=1, usb_protocol=1),
        # 16-bit axes do not match the 3-byte boot mouse, so this interface
        # must not claim boot support.
        DeviceSpec("mouse", "Fenr1r Mouse", MOUSE_DESCRIPTOR, 7, 0x0003),
        DeviceSpec("abs_mouse", "Fenr1r Pointer", ABS_MOUSE_DESCRIPTOR, 6, 0x0004),
        DeviceSpec("gamepad", "Fenr1r Gamepad", GAMEPAD_DESCRIPTOR, 13, 0x0005),
    )
}
