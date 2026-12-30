"""The contract between the engine and whatever carries reports to a host."""

from __future__ import annotations

from abc import ABC, abstractmethod
from typing import Iterable

from ..hid.descriptors import DEVICES, DeviceSpec


class TransportError(RuntimeError):
    """The transport could not be opened. The message says how to fix it."""


class DeviceUnavailable(Exception):
    """The host is not listening to this device right now (unplugged, asleep)."""


class Transport(ABC):
    def __init__(self, devices: Iterable[str]) -> None:
        self.specs: dict[str, DeviceSpec] = {n: DEVICES[n] for n in devices}
        if not self.specs:
            raise ValueError("select at least one device")

    @abstractmethod
    def open(self) -> None:
        """Make the devices visible to the host."""

    @abstractmethod
    def send(self, device: str, report: bytes) -> bool:
        """Deliver one report without blocking.

        True: delivered. False: the previous report is still in flight, try
        again. Raises DeviceUnavailable when the host is gone.
        """

    @abstractmethod
    def close(self) -> None:
        """Remove the devices or let go of them. Safe to call twice."""

    def poll(self) -> None:
        """Handle host-to-device traffic. Called once per engine tick."""

    def fds(self) -> dict[str, int]:
        """Raw file descriptors, so the guardian can write if we die."""
        return {}

    def frame(self, report: bytes) -> bytes:
        """The exact bytes to write to a device fd to deliver a report."""
        return report
