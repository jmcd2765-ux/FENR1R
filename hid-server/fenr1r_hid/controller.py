"""InputController: the object everything above the HID layer talks to."""

from __future__ import annotations

import atexit
import logging
from typing import Protocol

from .engine import Engine, EngineConfig
from .hid.descriptors import DEVICES
from .intents import Intent
from .safety import HotkeyMonitor
from .transport import Transport, make_transport

log = logging.getLogger(__name__)


class IntentSink(Protocol):
    """What an adapter can do. InputController and RemoteController both fit."""

    def submit(self, *intents: Intent) -> bool: ...
    def heartbeat(self) -> None: ...
    def estop(self, reason: str = ...) -> None: ...
    def status(self) -> dict: ...


class InputController:
    """Owns the transport, the engine and the stop key.

        with InputController("uhid") as pad:
            pad.submit(Hold("key:space", ms=100))

    Leaving the block, a normal exit and an unhandled exception all release
    every input. The guardian process covers the exits Python never sees.
    """

    def __init__(self, transport: str | Transport = "uhid", devices=tuple(DEVICES),
                 config: EngineConfig | None = None,
                 estop_key: str | None = "pause") -> None:
        if isinstance(transport, str):
            transport = make_transport(transport, devices)
        self.engine = Engine(transport, config)
        self._estop_key = estop_key
        self._hotkey: HotkeyMonitor | None = None

    def open(self) -> "InputController":
        self.engine.start()
        atexit.register(self.close)
        if self._estop_key:
            self._hotkey = HotkeyMonitor(
                self._estop_key, lambda: self.estop(f"{self._estop_key} key"))
            self._hotkey.start()
            if self._hotkey.available:
                log.info("emergency stop: press %s", self._estop_key.upper())
            else:
                log.warning("no readable keyboard here, so the %s stop key is "
                            "inactive for now; use SIGUSR1 or `fenr1r-hid estop`",
                            self._estop_key.upper())
        return self

    def close(self) -> None:
        atexit.unregister(self.close)
        if self._hotkey:
            self._hotkey.stop()
            self._hotkey = None
        self.engine.stop()

    __enter__ = open

    def __exit__(self, *exc) -> None:
        self.close()

    def submit(self, *intents: Intent) -> bool:
        """Submit intents to act together. False means the group was refused
        (stop latched, rate limit, device missing); status() counts why."""
        return self.engine.submit(intents)

    def heartbeat(self) -> None:
        """Tell the watchdog the source is alive although it has no input."""
        self.engine.heartbeat()

    def estop(self, reason: str = "requested") -> None:
        """Release everything now and refuse input until rearm()."""
        self.engine.estop(reason)

    def rearm(self) -> None:
        """Clear an emergency stop. Meant for a person, never for Fenr1r."""
        self.engine.rearm()

    def status(self) -> dict:
        return self.engine.status()
