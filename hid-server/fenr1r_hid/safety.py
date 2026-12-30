"""Rate limiting and the physical emergency-stop key."""

from __future__ import annotations

import logging
import os
import select
import struct
import threading
import time
from collections import deque
from pathlib import Path
from typing import Callable

log = logging.getLogger(__name__)


class RateLimiter:
    """Token bucket with a tripwire.

    allow(n) spends n tokens or refuses. When refusals inside one second reach
    trip_after, `tripped` turns True and the engine latches an emergency stop:
    a source that far over the limit is broken, not busy.
    """

    def __init__(self, per_second: float, burst: int, trip_after: int,
                 clock: Callable[[], float] = time.monotonic) -> None:
        self.per_second, self.burst, self.trip_after = per_second, burst, trip_after
        self._clock = clock
        self._refused: deque[tuple[float, int]] = deque()
        self.reset()

    def reset(self) -> None:
        self._tokens = float(self.burst)
        self._at = self._clock()
        self._refused.clear()
        self._refused_total = 0
        self.tripped = False

    def allow(self, n: int = 1) -> bool:
        now = self._clock()
        self._tokens = min(self.burst, self._tokens + (now - self._at) * self.per_second)
        self._at = now
        if n <= self._tokens:
            self._tokens -= n
            return True
        self._refused.append((now, n))
        self._refused_total += n
        while self._refused[0][0] < now - 1.0:
            self._refused_total -= self._refused.popleft()[1]
        if self.trip_after and self._refused_total >= self.trip_after:
            self.tripped = True
        return False


ESTOP_KEYS = {"pause": 119, "scrolllock": 70, "f12": 88, "f11": 87, "f10": 68}


class HotkeyMonitor(threading.Thread):
    """Calls on_press when a real keyboard on this machine sends the stop key.

    Reads evdev directly, so it works whichever window has focus. Our own
    virtual devices are skipped: Fenr1r cannot trigger or mask the stop.
    """

    _EVENT = struct.Struct("llHHi")

    def __init__(self, key: str, on_press: Callable[[], None]) -> None:
        super().__init__(name="estop-hotkey", daemon=True)
        self.key, self._code, self._on_press = key, ESTOP_KEYS[key], on_press
        self._stop_event = threading.Event()
        self._fds: dict[str, int] = {}
        self._scan()

    @property
    def available(self) -> bool:
        return bool(self._fds)

    def _scan(self) -> None:
        """Open keyboards that have the stop key, including hot-plugged ones."""
        for sysdir in Path("/sys/class/input").glob("event*"):
            path = f"/dev/input/{sysdir.name}"
            if path in self._fds:
                continue
            try:
                if (sysdir / "device/name").read_text().startswith("Fenr1r"):
                    continue
                words = (sysdir / "device/capabilities/key").read_text().split()
                bits = 0
                for w in words:
                    bits = bits << (struct.calcsize("l") * 8) | int(w, 16)
                if bits >> self._code & 1:
                    self._fds[path] = os.open(path, os.O_RDONLY | os.O_NONBLOCK)
            except OSError:
                continue

    def run(self) -> None:
        next_scan = time.monotonic() + 2
        while not self._stop_event.is_set():
            if time.monotonic() >= next_scan:
                self._scan()
                next_scan = time.monotonic() + 2
            if not self._fds:
                self._stop_event.wait(0.5)
                continue
            for fd in select.select(list(self._fds.values()), [], [], 0.25)[0]:
                self._read(fd)
        for fd in self._fds.values():
            os.close(fd)

    def _read(self, fd: int) -> None:
        try:
            data = os.read(fd, self._EVENT.size * 64)
        except BlockingIOError:
            return
        except OSError:  # unplugged
            os.close(fd)
            self._fds = {p: f for p, f in self._fds.items() if f != fd}
            return
        for *_, kind, code, value in self._EVENT.iter_unpack(data):
            if kind == 1 and code == self._code and value == 1:
                self._on_press()

    def stop(self) -> None:
        self._stop_event.set()
