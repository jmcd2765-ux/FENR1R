"""A tiny second process that releases every input if the main one cannot.

The main process may be killed with SIGKILL, crash in native code, or freeze.
None of those run Python cleanup, and a USB host keeps the last report it saw,
so a held key would stay held. The guardian shares the device file descriptors
and a page of memory with the main process:

  * the memory holds a heartbeat and, per device, the ready-made neutral report
  * a pipe closes by itself when the main process dies, however it dies

On a dead pipe or a stale heartbeat it writes the neutral reports. It knows
nothing about HID and imports nothing from this package.
"""

from __future__ import annotations

import mmap
import os
import select
import struct
import subprocess
import sys
import time

_HEARTBEAT = struct.Struct("<Q")
_SLOT = 64  # bytes per device: u16 length, then the frame


class Guardian:
    """Main-process side."""

    def __init__(self, neutral_frames: dict[int, bytes], stall_ms: float) -> None:
        self._offsets = {fd: _SLOT * (i + 1) for i, fd in enumerate(neutral_frames)}
        self._last = dict(neutral_frames)
        size = _SLOT * (len(neutral_frames) + 1)
        mem_fd = os.memfd_create("fenr1r-guardian")
        os.ftruncate(mem_fd, size)
        self._mem = mmap.mmap(mem_fd, size)
        for fd, frame in neutral_frames.items():
            self._store(fd, frame)
        self.beat()
        slots = [f"{fd}:{off}" for fd, off in self._offsets.items()]
        self._proc = subprocess.Popen(
            [sys.executable, "-I", os.path.abspath(__file__), str(mem_fd),
             str(size), str(stall_ms), *slots],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE,
            pass_fds=(mem_fd, *neutral_frames),
            start_new_session=True)  # Ctrl-C must not reach it
        os.close(mem_fd)
        if self._proc.stdout.read(1) != b"R":
            raise RuntimeError("the guardian process did not start")

    def beat(self) -> None:
        _HEARTBEAT.pack_into(self._mem, 0, time.monotonic_ns())

    def set_neutral(self, fd: int, frame: bytes) -> None:
        if self._last[fd] != frame:
            self._last[fd] = frame
            self._store(fd, frame)

    def _store(self, fd: int, frame: bytes) -> None:
        blob = struct.pack("<H", len(frame)) + frame
        assert len(blob) <= _SLOT
        off = self._offsets[fd]
        self._mem[off:off + len(blob)] = blob

    @property
    def alive(self) -> bool:
        return self._proc.poll() is None

    def close(self) -> None:
        try:
            self._proc.stdin.close()
        except OSError:
            pass
        try:
            self._proc.wait(2)
        except subprocess.TimeoutExpired:
            self._proc.kill()
            self._proc.wait()
        self._proc.stdout.close()


def _write_neutrals(mem: mmap.mmap, slots: list[tuple[int, int]], retry_s: float) -> None:
    deadline = time.monotonic() + retry_s
    pending = list(slots)
    while pending:
        busy = []
        for fd, off in pending:
            (length,) = struct.unpack_from("<H", mem, off)
            if not length:
                continue  # this device was never used
            try:
                os.write(fd, mem[off + 2:off + 2 + length])
            except BlockingIOError:
                busy.append((fd, off))  # previous report not collected yet
            except OSError:
                pass  # device already gone, so nothing is held
        pending = busy
        if not pending or time.monotonic() > deadline:
            return
        time.sleep(0.001)


def _main(argv: list[str]) -> None:
    mem = mmap.mmap(int(argv[0]), int(argv[1]))
    stall_ns = float(argv[2]) * 1e6
    slots = [tuple(map(int, s.split(":"))) for s in argv[3:]]
    os.write(1, b"R")
    poller = select.poll()
    poller.register(0, select.POLLIN | select.POLLHUP)
    wait_ms = max(5, int(stall_ns / 1e6 / 5))
    while not poller.poll(wait_ms):
        if time.monotonic_ns() - _HEARTBEAT.unpack_from(mem, 0)[0] > stall_ns:
            _write_neutrals(mem, slots, 0.05)
    _write_neutrals(mem, slots, 2.0)


if __name__ == "__main__":
    _main(sys.argv[1:])
