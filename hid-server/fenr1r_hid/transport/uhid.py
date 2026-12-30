"""Virtual HID devices on this machine through /dev/uhid.

The kernel parses our report descriptor and binds its ordinary HID drivers, so
applications see normal evdev, hidraw and joystick nodes. Struct layouts follow
<linux/uhid.h>; every struct there is packed.
"""

from __future__ import annotations

import errno
import logging
import os
import select
import struct
import time

from ..hid.descriptors import VENDOR_ID, VERSION
from .base import DeviceUnavailable, Transport, TransportError

log = logging.getLogger(__name__)

_DESTROY, _START, _OUTPUT = 1, 2, 6
_GET_REPORT, _GET_REPORT_REPLY = 9, 10
_CREATE2, _INPUT2 = 11, 12
_SET_REPORT, _SET_REPORT_REPLY = 13, 14
_BUS_USB = 0x03
_EVENT_SIZE = 4 + 4372  # u32 type + the largest union member (create2)


class UhidTransport(Transport):
    PATH = "/dev/uhid"

    def __init__(self, devices) -> None:
        super().__init__(devices)
        self._fds: dict[str, int] = {}
        self._last: dict[str, bytes] = {}
        self._poller = None
        self.leds = 0  # keyboard LED bits last set by the host

    def open(self) -> None:
        try:
            for name, spec in self.specs.items():
                fd = os.open(self.PATH, os.O_RDWR | os.O_NONBLOCK | os.O_CLOEXEC)
                self._fds[name] = fd
                self._last[name] = bytes(spec.report_length)
                os.write(fd, struct.pack(
                    "<I128s64s64sHHIIII4096s", _CREATE2,
                    spec.product.encode(), b"fenr1r-hid/" + name.encode(),
                    b"", len(spec.descriptor), _BUS_USB, VENDOR_ID,
                    spec.product_id, VERSION, 0, spec.descriptor))
            self._wait_started()
        except OSError as e:
            self.close()
            hint = {
                errno.ENOENT: "load the module with: sudo modprobe uhid",
                errno.ENODEV: "load the module with: sudo modprobe uhid",
                errno.EACCES: "install deploy/60-fenr1r-hid.rules, or run as root",
                errno.EPERM: "install deploy/60-fenr1r-hid.rules, or run as root",
            }.get(e.errno, "see the README")
            raise TransportError(f"cannot use {self.PATH}: {e.strerror}; {hint}") from e
        except TransportError:
            self.close()
            raise
        self._poller = select.poll()
        self._by_fd = {fd: n for n, fd in self._fds.items()}
        for fd in self._by_fd:
            self._poller.register(fd, select.POLLIN)

    def _wait_started(self, timeout: float = 3.0) -> None:
        """The kernel refuses input until it has probed the device."""
        waiting = {fd: n for n, fd in self._fds.items()}
        deadline = time.monotonic() + timeout
        while waiting:
            left = deadline - time.monotonic()
            if left <= 0:
                raise TransportError(
                    f"the kernel never started: {', '.join(waiting.values())} "
                    "(is the hid-generic module available?)")
            for fd in select.select(list(waiting), [], [], left)[0]:
                if self._handle_event(waiting[fd], fd) == _START:
                    del waiting[fd]

    def send(self, device: str, report: bytes) -> bool:
        try:
            os.write(self._fds[device], self.frame(report))
        except BlockingIOError:
            return False
        except (OSError, KeyError) as e:
            raise DeviceUnavailable(str(e)) from e
        self._last[device] = report
        return True

    def frame(self, report: bytes) -> bytes:
        return struct.pack("<IH", _INPUT2, len(report)) + report

    def poll(self) -> None:
        if self._poller:
            for fd, _ in self._poller.poll(0):
                self._handle_event(self._by_fd[fd], fd)

    def _handle_event(self, name: str, fd: int) -> int | None:
        try:
            data = os.read(fd, _EVENT_SIZE)
        except (BlockingIOError, InterruptedError):
            return None
        kind = struct.unpack_from("<I", data)[0]
        if kind == _GET_REPORT:
            # Unanswered requests stall the asking program for five seconds.
            req_id, _num, rtype = struct.unpack_from("<IBB", data, 4)
            body = self._last[name] if rtype == 2 else b""  # 2 = input report
            err = 0 if body else errno.EIO
            os.write(fd, struct.pack("<IIHH", _GET_REPORT_REPLY, req_id,
                                     err, len(body)) + body)
        elif kind == _SET_REPORT:
            req_id = struct.unpack_from("<I", data, 4)[0]
            os.write(fd, struct.pack("<IIH", _SET_REPORT_REPLY, req_id, 0))
        elif kind == _OUTPUT and name == "keyboard":
            self.leds = data[4]
        return kind

    def fds(self) -> dict[str, int]:
        return dict(self._fds)

    def close(self) -> None:
        self._poller = None
        while self._fds:
            _, fd = self._fds.popitem()
            try:
                os.write(fd, struct.pack("<I", _DESTROY))
            except OSError:
                pass
            os.close(fd)
