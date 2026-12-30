"""Logical device state -> raw report bytes. Pure code: no I/O, no clocks.

Each class holds the state of one device and offers:
  peek()     bytes of the report that describes the current state
  commit()   called once that report was delivered (consumes relative motion)
  reset()    everything released
  neutral()  the "nothing is pressed" report
  moving     True while relative motion is waiting; it must be reported even
             if the bytes equal the previous report
  active     True while something is held or moving
"""

from __future__ import annotations

import struct

from .usages import KEYS, MOUSE_BUTTONS, PAD_BUTTONS, PAD_DPAD

_HAT = {  # (x, y) with y down -> hat value
    (0, 0): 0, (0, -1): 1, (1, -1): 2, (1, 0): 3, (1, 1): 4,
    (0, 1): 5, (-1, 1): 6, (-1, 0): 7, (-1, -1): 8,
}


def clamp(v: float, lo: float, hi: float) -> float:
    return lo if v < lo else hi if v > hi else v


class KeyboardState:
    MAX_KEYS = 6
    moving = False

    def __init__(self) -> None:
        self.reset()

    def reset(self) -> None:
        self.modifiers = 0
        self.keys: list[int] = []

    def set_control(self, name: str, down: bool) -> bool:
        """Apply a key change. False means there was no free key slot."""
        usage = KEYS[name]
        if usage >= 0xE0:
            bit = 1 << (usage - 0xE0)
            self.modifiers = self.modifiers | bit if down else self.modifiers & ~bit
        elif down:
            if usage not in self.keys:
                # A real boot keyboard reports ErrorRollOver here, which makes
                # hosts discard the whole report. Refusing the seventh key
                # keeps the first six working.
                if len(self.keys) >= self.MAX_KEYS:
                    return False
                self.keys.append(usage)
        elif usage in self.keys:
            self.keys.remove(usage)
        return True

    @property
    def active(self) -> bool:
        return bool(self.modifiers or self.keys)

    def peek(self) -> bytes:
        slots = self.keys + [0] * (self.MAX_KEYS - len(self.keys))
        return struct.pack("<BB6B", self.modifiers, 0, *slots)

    def commit(self) -> None:
        pass

    def neutral(self) -> bytes:
        return bytes(8)


class _Buttons:
    buttons = 0

    def set_control(self, name: str, down: bool) -> bool:
        bit = 1 << MOUSE_BUTTONS[name]
        self.buttons = self.buttons | bit if down else self.buttons & ~bit
        return True


class MouseState(_Buttons):
    """Relative mouse. Fractions and overflow carry into later reports."""

    def __init__(self, max_counts_per_report: int = 1000) -> None:
        self.max_counts = int(clamp(max_counts_per_report, 1, 32767))
        self.reset()

    def reset(self) -> None:
        self.buttons = 0
        self.dx = self.dy = self.wheel = self.pan = 0.0
        self._sent = (0, 0, 0, 0)

    def move(self, dx: float, dy: float) -> None:
        self.dx += dx
        self.dy += dy

    def scroll(self, vertical: float, horizontal: float) -> None:
        self.wheel += vertical
        self.pan += horizontal

    @property
    def moving(self) -> bool:
        return any(self._next())

    @property
    def active(self) -> bool:
        return bool(self.buttons) or self.moving

    def _next(self) -> tuple[int, int, int, int]:
        # Scale both axes together so a capped move keeps its direction.
        x, y = self.dx, self.dy
        peak = max(abs(x), abs(y))
        if peak > self.max_counts:
            x, y = x * self.max_counts / peak, y * self.max_counts / peak
        # The epsilon stops 0.1 * 10 from landing one count short.
        return (_whole(x), _whole(y),
                int(clamp(_whole(self.wheel), -127, 127)),
                int(clamp(_whole(self.pan), -127, 127)))

    def peek(self) -> bytes:
        self._sent = self._next()
        return struct.pack("<Bhhbb", self.buttons, *self._sent)

    def commit(self) -> None:
        x, y, w, p = self._sent
        self.dx, self.dy = self.dx - x, self.dy - y
        self.wheel, self.pan = self.wheel - w, self.pan - p
        self._sent = (0, 0, 0, 0)

    def neutral(self) -> bytes:
        return bytes(7)


class AbsMouseState(_Buttons):
    """Absolute pointer. Neutral keeps the last position, so releasing the
    buttons never makes the cursor jump to a corner."""

    MAX = 32767

    def __init__(self) -> None:
        self.x = self.y = self.MAX // 2
        self.reset()

    def reset(self) -> None:
        self.buttons = 0
        self.wheel = 0.0
        self._sent = 0

    def move_to(self, x: float, y: float) -> None:
        self.x = round(clamp(x, 0.0, 1.0) * self.MAX)
        self.y = round(clamp(y, 0.0, 1.0) * self.MAX)

    def scroll(self, vertical: float, horizontal: float) -> None:
        self.wheel += vertical

    @property
    def moving(self) -> bool:
        return bool(_whole(self.wheel))

    @property
    def active(self) -> bool:
        return bool(self.buttons) or self.moving

    def peek(self) -> bytes:
        self._sent = int(clamp(_whole(self.wheel), -127, 127))
        return struct.pack("<BHHb", self.buttons, self.x, self.y, self._sent)

    def commit(self) -> None:
        self.wheel -= self._sent
        self._sent = 0

    def neutral(self) -> bytes:
        return struct.pack("<BHHb", 0, self.x, self.y, 0)


class GamepadState:
    AXIS = 32767
    moving = False

    def __init__(self) -> None:
        self.reset()

    def reset(self) -> None:
        self.buttons = 0
        self.dpad: set[str] = set()
        self.sticks = {"left": (0, 0), "right": (0, 0)}
        self.triggers = {"left": 0, "right": 0}

    def set_control(self, name: str, down: bool) -> bool:
        if name in PAD_DPAD:
            (self.dpad.add if down else self.dpad.discard)(name)
        elif name in ("lt", "rt"):  # digital press of an analog trigger
            self.set_trigger("left" if name == "lt" else "right", float(down))
        else:
            bit = 1 << PAD_BUTTONS[name]
            self.buttons = self.buttons | bit if down else self.buttons & ~bit
        return True

    def set_stick(self, side: str, x: float, y: float) -> None:
        """x: right positive, y: up positive, both -1..1."""
        self.sticks[side] = (round(clamp(x, -1, 1) * self.AXIS),
                             round(clamp(-y, -1, 1) * self.AXIS))

    def set_trigger(self, side: str, value: float) -> None:
        self.triggers[side] = level = round(clamp(value, 0, 1) * 255)
        # Real pads also close a digital switch partway through the pull.
        bit = 1 << PAD_BUTTONS["lt" if side == "left" else "rt"]
        self.buttons = self.buttons | bit if level >= 64 else self.buttons & ~bit

    @property
    def active(self) -> bool:
        return any(self.peek())

    def peek(self) -> bytes:
        # Opposite directions cancel, as they would on a physical d-pad.
        hx = ("right" in self.dpad) - ("left" in self.dpad)
        hy = ("down" in self.dpad) - ("up" in self.dpad)
        return struct.pack(
            "<HBhhhhBB", self.buttons, _HAT[hx, hy],
            *self.sticks["left"], *self.sticks["right"],
            self.triggers["left"], self.triggers["right"])

    def commit(self) -> None:
        pass

    def neutral(self) -> bytes:
        return bytes(13)


def _whole(v: float) -> int:
    return int(v + 1e-6) if v >= 0 else int(v - 1e-6)


def new_state(device: str, max_counts_per_report: int):
    if device == "mouse":
        return MouseState(max_counts_per_report)
    return {"keyboard": KeyboardState, "abs_mouse": AbsMouseState,
            "gamepad": GamepadState}[device]()
