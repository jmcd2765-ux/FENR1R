"""Where Fenr1r plugs in. Implement one method; the HID code stays untouched.

    class MyFenr1r(Fenr1rAdapter):
        def next_intents(self, timeout):
            ...ask Fenr1r what it wants to do...
            return [Hold("pad:a", ms=80), SetStick("left", 0, 1)]

This file assumes nothing about Fenr1r itself. See examples/ for a template.
"""

from __future__ import annotations

import logging
import threading
import time
from abc import ABC, abstractmethod
from collections.abc import Sequence

from .controller import IntentSink
from .intents import Intent, ReleaseAll

log = logging.getLogger(__name__)


class Fenr1rAdapter(ABC):
    """The contract:

    * run_adapter() makes every call from one thread, in this order: on_start,
      then next_intents and on_status alternating, then on_stop.
    * Each return from next_intents counts as a heartbeat. If it stays away
      longer than the watchdog (1 s by default), all inputs are released. So do
      slow thinking in Fenr1r's own thread and hand results over in a queue.
    * If any method raises, all inputs are released and the exception goes to
      the caller of run_adapter.
    """

    @abstractmethod
    def next_intents(self, timeout: float) -> Sequence[Intent] | None:
        """Return the intents to carry out now.

        Wait up to `timeout` seconds for some. Return an empty list if there
        are none, or None to end the session. Intents returned together act
        together, in the same report where they share a device.
        """

    def on_start(self) -> None:
        """Connect to Fenr1r. Optional."""

    def on_status(self, accepted: bool, status: dict) -> None:
        """Feedback after each non-empty batch, and whenever the emergency stop
        changes. status["estop"] is None or the reason for the stop. Optional."""

    def on_stop(self) -> None:
        """Disconnect from Fenr1r. Always called after on_start. Optional."""


def run_adapter(adapter: Fenr1rAdapter, sink: IntentSink,
                stop: threading.Event | None = None, poll: float = 0.05) -> None:
    """Pump intents from the adapter into a controller until either ends."""
    stop = stop or threading.Event()
    was_stopped = None
    try:
        adapter.on_start()
        while not stop.is_set():
            asked = time.monotonic()
            intents = adapter.next_intents(poll)
            if intents is None:
                return
            sink.heartbeat()
            accepted = sink.submit(*intents) if intents else True
            status = sink.status()
            if intents or status.get("estop") != was_stopped:
                was_stopped = status.get("estop")
                adapter.on_status(accepted, status)
            if not intents and time.monotonic() - asked < 0.001:
                time.sleep(0.001)  # an adapter that never waits must not spin
    finally:
        try:
            sink.submit(ReleaseAll())
        finally:
            adapter.on_stop()
