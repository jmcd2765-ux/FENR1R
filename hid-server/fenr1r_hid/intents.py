"""The input-intent vocabulary. This is all Fenr1r has to speak.

An intent says what should happen to a control, never how it is encoded:

    Press("key:w")                    hold W until released
    Hold("mouse:left", ms=120)        press now, release 120 ms later
    MoveMouse(40, -12)                relative motion in mouse counts
    SetStick("left", 0.0, 1.0)        full forward

Every intent accepts delay_ms to schedule it relative to when it is submitted.
Bad values raise ValueError as the intent is built, before anything is sent.
"""

from __future__ import annotations

import math
from dataclasses import asdict, dataclass

from .hid.usages import normalize_control

MAX_MS = 600_000


def _number(label: str, value, lo: float, hi: float) -> float:
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        raise ValueError(f"{label} must be a number, got {value!r}")
    if not math.isfinite(value) or not lo <= value <= hi:
        raise ValueError(f"{label} must be between {lo:g} and {hi:g}, got {value!r}")
    return float(value)


@dataclass(frozen=True, kw_only=True)
class Intent:
    delay_ms: float = 0.0

    def __post_init__(self) -> None:
        self._set("delay_ms", _number("delay_ms", self.delay_ms, 0, MAX_MS))

    def _set(self, name: str, value) -> None:
        object.__setattr__(self, name, value)  # the class is frozen

    def to_dict(self) -> dict:
        d = {"type": type(self).__name__, **asdict(self)}
        if not d["delay_ms"]:
            del d["delay_ms"]
        return d


@dataclass(frozen=True)
class Press(Intent):
    """Press a control and keep it held until Release or ReleaseAll."""
    control: str

    def __post_init__(self) -> None:
        super().__post_init__()
        self._set("control", normalize_control(self.control))


@dataclass(frozen=True)
class Release(Press):
    """Release a control. Harmless if it is not held."""


@dataclass(frozen=True)
class Hold(Press):
    """Press a control, then release it after ms milliseconds.

    The default suits a tap: long enough for a 30 fps game to sample it.
    """
    ms: float = 60.0

    def __post_init__(self) -> None:
        super().__post_init__()
        self._set("ms", _number("ms", self.ms, 1, MAX_MS))


@dataclass(frozen=True)
class MoveMouse(Intent):
    """Relative motion in counts, right and down positive. With ms set, the
    motion is spread evenly over that time instead of landing at once."""
    dx: float
    dy: float
    ms: float = 0.0

    def __post_init__(self) -> None:
        super().__post_init__()
        self._set("dx", _number("dx", self.dx, -100_000, 100_000))
        self._set("dy", _number("dy", self.dy, -100_000, 100_000))
        self._set("ms", _number("ms", self.ms, 0, MAX_MS))


@dataclass(frozen=True)
class PointTo(Intent):
    """Absolute pointer position, 0..1 across the desktop from the top left."""
    x: float
    y: float

    def __post_init__(self) -> None:
        super().__post_init__()
        self._set("x", _number("x", self.x, 0, 1))
        self._set("y", _number("y", self.y, 0, 1))


@dataclass(frozen=True)
class Scroll(Intent):
    """Wheel notches. Up and right are positive."""
    vertical: float = 0.0
    horizontal: float = 0.0

    def __post_init__(self) -> None:
        super().__post_init__()
        self._set("vertical", _number("vertical", self.vertical, -1000, 1000))
        self._set("horizontal", _number("horizontal", self.horizontal, -1000, 1000))


def _side(value) -> str:
    if value not in ("left", "right"):
        raise ValueError(f"side must be 'left' or 'right', got {value!r}")
    return value


@dataclass(frozen=True)
class SetStick(Intent):
    """Stick position, -1..1 per axis, right and up positive. It stays there
    until changed; send (0, 0) to let go."""
    side: str
    x: float
    y: float

    def __post_init__(self) -> None:
        super().__post_init__()
        _side(self.side)
        self._set("x", _number("x", self.x, -1, 1))
        self._set("y", _number("y", self.y, -1, 1))


@dataclass(frozen=True)
class SetTrigger(Intent):
    """Analog trigger, 0 released to 1 fully pulled."""
    side: str
    value: float

    def __post_init__(self) -> None:
        super().__post_init__()
        _side(self.side)
        self._set("value", _number("value", self.value, 0, 1))


@dataclass(frozen=True)
class ReleaseAll(Intent):
    """Let go of everything and forget all scheduled input."""


INTENTS = {c.__name__: c for c in (
    Press, Release, Hold, MoveMouse, PointTo, Scroll, SetStick, SetTrigger,
    ReleaseAll)}


def intent_from_dict(data: dict) -> Intent:
    """Inverse of Intent.to_dict(). Raises ValueError on anything malformed."""
    if not isinstance(data, dict):
        raise ValueError(f"intent must be an object, got {data!r}")
    fields = dict(data)
    kind = fields.pop("type", None)
    cls = INTENTS.get(kind) if isinstance(kind, str) else None
    if cls is None:
        raise ValueError(f"unknown intent type {kind!r}")
    try:
        return cls(**fields)
    except TypeError as e:
        raise ValueError(f"{kind}: {e}") from None


def type_text(text: str, key_ms: float = 35, gap_ms: float = 35) -> list[Intent]:
    """Intents that type text on a US keyboard layout (for in-game chat)."""
    from .hid.usages import char_to_key

    out: list[Intent] = []
    at = 0.0
    for ch in text:
        key, shift = char_to_key(ch)
        if shift:
            # Shift goes down first and up last, as a person would type it.
            out.append(Hold("key:leftshift", key_ms + gap_ms * 0.8, delay_ms=at))
            at += gap_ms * 0.4
        out.append(Hold(f"key:{key}", key_ms, delay_ms=at))
        at += key_ms + gap_ms
    return out
