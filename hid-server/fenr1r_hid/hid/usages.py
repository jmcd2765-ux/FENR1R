"""Names for every control, mapped to HID usage numbers.

Control names look like "key:w", "mouse:left" and "pad:a". They are the only
vocabulary Fenr1r needs; nothing above this layer deals in usage numbers.
"""

from __future__ import annotations

# --- Keyboard: HID Usage Page 0x07 -------------------------------------------
KEYS: dict[str, int] = {}
KEYS.update({chr(ord("a") + i): 0x04 + i for i in range(26)})
KEYS.update({str((i + 1) % 10): 0x1E + i for i in range(10)})
KEYS.update({f"f{i + 1}": 0x3A + i for i in range(12)})
KEYS.update({f"kp{(i + 1) % 10}": 0x59 + i for i in range(10)})
KEYS.update({
    "enter": 0x28, "esc": 0x29, "backspace": 0x2A, "tab": 0x2B, "space": 0x2C,
    "minus": 0x2D, "equal": 0x2E, "leftbrace": 0x2F, "rightbrace": 0x30,
    "backslash": 0x31, "semicolon": 0x33, "apostrophe": 0x34, "grave": 0x35,
    "comma": 0x36, "dot": 0x37, "slash": 0x38, "capslock": 0x39,
    "printscreen": 0x46, "scrolllock": 0x47, "pause": 0x48, "insert": 0x49,
    "home": 0x4A, "pageup": 0x4B, "delete": 0x4C, "end": 0x4D,
    "pagedown": 0x4E, "right": 0x4F, "left": 0x50, "down": 0x51, "up": 0x52,
    "numlock": 0x53, "kpslash": 0x54, "kpasterisk": 0x55, "kpminus": 0x56,
    "kpplus": 0x57, "kpenter": 0x58, "kpdot": 0x63,
    # Modifiers travel in byte 0 of the report, one bit each.
    "leftctrl": 0xE0, "leftshift": 0xE1, "leftalt": 0xE2, "leftmeta": 0xE3,
    "rightctrl": 0xE4, "rightshift": 0xE5, "rightalt": 0xE6, "rightmeta": 0xE7,
})
KEY_ALIASES = {
    "ctrl": "leftctrl", "shift": "leftshift", "alt": "leftalt",
    "meta": "leftmeta", "win": "leftmeta", "escape": "esc", "return": "enter",
}

# --- Mouse: Button page, bit index -------------------------------------------
MOUSE_BUTTONS = {"left": 0, "right": 1, "middle": 2, "back": 3, "forward": 4}

# --- Gamepad: Button page, bit index -----------------------------------------
# HID button N becomes evdev code BTN_GAMEPAD + (N - 1) on Linux, so the bit
# positions follow the kernel's gamepad layout. Bits 2 and 5 (BTN_C, BTN_Z) and
# bit 15 are unused on a modern pad. Bits 8 and 9 mirror the analog triggers.
PAD_BUTTONS = {
    "a": 0, "b": 1, "x": 3, "y": 4, "lb": 6, "rb": 7, "lt": 8, "rt": 9,
    "back": 10, "start": 11, "guide": 12, "ls": 13, "rs": 14,
}
PAD_DPAD = ("up", "right", "down", "left")

# --- US-layout text entry ----------------------------------------------------
_PLAIN = {
    " ": "space", "\n": "enter", "\t": "tab", "-": "minus", "=": "equal",
    "[": "leftbrace", "]": "rightbrace", "\\": "backslash", ";": "semicolon",
    "'": "apostrophe", "`": "grave", ",": "comma", ".": "dot", "/": "slash",
}
_SHIFTED = {
    "!": "1", "@": "2", "#": "3", "$": "4", "%": "5", "^": "6", "&": "7",
    "*": "8", "(": "9", ")": "0", "_": "minus", "+": "equal",
    "{": "leftbrace", "}": "rightbrace", "|": "backslash", ":": "semicolon",
    '"': "apostrophe", "~": "grave", "<": "comma", ">": "dot", "?": "slash",
}


def char_to_key(ch: str) -> tuple[str, bool]:
    """Return (key name, needs shift) for one character on a US layout."""
    if ch in _PLAIN:
        return _PLAIN[ch], False
    if ch in _SHIFTED:
        return _SHIFTED[ch], True
    if ch.isascii() and ch.isalnum():
        return ch.lower(), ch.isupper()
    raise ValueError(f"no US-layout key for {ch!r}")


def normalize_control(name: str) -> str:
    """Validate a control name and return its canonical form."""
    if not isinstance(name, str) or ":" not in name:
        raise ValueError(f"control must look like 'key:w', got {name!r}")
    kind, _, key = name.lower().partition(":")
    if kind == "key":
        key = KEY_ALIASES.get(key, key)
        ok = key in KEYS
    elif kind == "mouse":
        ok = key in MOUSE_BUTTONS
    elif kind == "pad":
        ok = key in PAD_BUTTONS or key in PAD_DPAD
    else:
        ok = False
    if not ok:
        raise ValueError(f"unknown control {name!r}")
    return f"{kind}:{key}"
