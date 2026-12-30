"""Records reports instead of sending them. Runs on any OS, needs no rights."""

from __future__ import annotations

import time
from typing import Callable

from .base import DeviceUnavailable, Transport


class DryRunTransport(Transport):
    def __init__(self, devices, on_report: Callable[[str, bytes], None] | None = None):
        super().__init__(devices)
        self.on_report = on_report
        self.sent: list[tuple[float, str, bytes]] = []
        self.busy: set[str] = set()         # tests: pretend the host is slow
        self.unavailable: set[str] = set()  # tests: pretend it is unplugged
        self.is_open = False

    def open(self) -> None:
        self.is_open = True

    def send(self, device: str, report: bytes) -> bool:
        if device in self.unavailable:
            raise DeviceUnavailable(device)
        if device in self.busy:
            return False
        assert len(report) == self.specs[device].report_length
        if self.on_report:
            self.on_report(device, report)
        else:
            self.sent.append((time.perf_counter(), device, report))
        return True

    def close(self) -> None:
        self.is_open = False

    def reports(self, device: str) -> list[bytes]:
        return [r for _, d, r in self.sent if d == device]
