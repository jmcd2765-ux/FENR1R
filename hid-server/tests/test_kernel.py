"""End to end through the real Linux input stack: our reports go in, the events
a game would read come out of /dev/input. Needs root (or the udev rule).

uhid:   sudo modprobe uhid
gadget: needs the dummy_hcd module, which loops a gadget back to the same
        machine. Most distributions do not ship it; skipped without it.
"""

import dataclasses
import errno
import fcntl
import os
import select
import signal
import struct
import subprocess
import sys
import textwrap
import time
from pathlib import Path

import pytest

from fenr1r_hid import (EngineConfig, Hold, InputController, MoveMouse,
                        PointTo, Press, Scroll, SetStick, SetTrigger)
from fenr1r_hid.transport import gadget
from fenr1r_hid.transport.uhid import UhidTransport

EVENT = struct.Struct("llHHi")
EV_KEY, EV_REL, EV_ABS = 1, 2, 3
KEY_W, KEY_LEFTSHIFT, BTN_LEFT, BTN_SOUTH = 17, 42, 272, 304
SUFFIX = {"keyboard": "Keyboard", "mouse": "Mouse", "abs_mouse": "Pointer",
          "gamepad": "Gamepad"}
SLOW = float(os.environ.get("FENR1R_TEST_SLOWDOWN", 1))  # for emulated machines


def has_dummy_udc():
    return any(p.name.startswith("dummy") for p in Path("/sys/class/udc").glob("*"))


@pytest.fixture(params=["uhid", "gadget"])
def kind(request):
    if request.param == "uhid":
        if not os.access("/dev/uhid", os.R_OK | os.W_OK):
            pytest.skip("/dev/uhid is not accessible")
        yield "uhid"
    else:
        if not has_dummy_udc() or os.geteuid():
            pytest.skip("needs dummy_hcd and root")
        gadget.setup()
        yield "gadget"
        gadget.teardown()


class Node:
    """An evdev node, read the way a game or compositor reads it."""

    def __init__(self, kind, device):
        self.fd = None
        end = time.monotonic() + 5 * SLOW
        while self.fd is None:
            for p in Path("/sys/class/input").glob("event*"):
                try:
                    name = (p / "device/name").read_text().strip()
                    # A composite gadget's nodes all carry the product name.
                    if kind == "uhid" and name == f"Fenr1r {SUFFIX[device]}" \
                            or kind == "gadget" and self._interface(p) == device:
                        self.fd = os.open(f"/dev/input/{p.name}", os.O_RDONLY | os.O_NONBLOCK)
                except OSError:
                    pass
            assert time.monotonic() < end, f"no input node for {device}"
            time.sleep(0.05)
        self.events = []

    @staticmethod
    def _interface(p):
        if "dummy" not in str(p.resolve()):
            return None
        for parent in p.resolve().parents:
            number = parent / "bInterfaceNumber"
            if number.exists():
                return list(SUFFIX)[int(number.read_text(), 16)]

    def read(self, seconds):
        end = time.monotonic() + seconds * SLOW
        fresh = []
        while (left := end - time.monotonic()) > 0:
            if select.select([self.fd], [], [], left)[0]:
                try:
                    data = os.read(self.fd, EVENT.size * 64)
                except OSError as e:
                    assert e.errno == errno.ENODEV
                    break
                fresh += [(s + us / 1e6, t, c, v)
                          for s, us, t, c, v in EVENT.iter_unpack(data) if t]
        self.events += fresh
        return fresh

    def keys_down(self):
        bits = fcntl.ioctl(self.fd, 0x80004518 | 96 << 16, bytes(96))  # EVIOCGKEY
        return {i for i in range(768) if bits[i // 8] >> (i % 8) & 1}

    def axis(self, code):
        return struct.unpack("6i", fcntl.ioctl(self.fd, 0x80184540 + code, bytes(24)))[0]


def controller(kind, **kw):
    kw.setdefault("watchdog_ms", 0)
    kind, _, only = kind.partition("-")
    return InputController(kind, devices=(only,) if only else tuple(SUFFIX),
                           config=EngineConfig(stall_ms=2000 * SLOW, **kw),
                           estop_key=None)


def test_every_device_reaches_evdev(kind):
    with controller(kind, link_timeout_ms=250 * SLOW) as c:
        kb, mouse, ptr, pad = (Node(kind, d) for d in SUFFIX)
        time.sleep(0.3 * SLOW)

        assert c.submit(Press("key:shift"), Press("key:w"))
        kb.read(0.2)
        assert kb.keys_down() == {KEY_LEFTSHIFT, KEY_W}

        # The host polls a gadget's node only once something opened it.
        assert c.submit(MoveMouse(300, -7), Scroll(2, -1), Press("mouse:left"))
        ev = mouse.read(0.2)
        total = lambda code: sum(v for _, t, k, v in ev if t == EV_REL and k == code)
        assert (total(0), total(1), total(8), total(6)) == (300, -7, 2, -1)
        assert mouse.keys_down() == {BTN_LEFT}

        assert c.submit(PointTo(1, 0.25))
        ptr.read(0.2)
        assert (ptr.axis(0), ptr.axis(1)) == (32767, 8192)

        names = {"a": 304, "b": 305, "x": 307, "y": 308, "lb": 310, "rb": 311,
                 "back": 314, "start": 315, "guide": 316, "ls": 317, "rs": 318}
        for name, code in names.items():
            assert c.submit(Press(f"pad:{name}"))
            pad.read(0.05)
            assert code in pad.keys_down(), name
        assert c.submit(SetStick("left", -1, 1), SetStick("right", 0.5, 0),
                        SetTrigger("right", 1), SetTrigger("left", 0.5),
                        Press("pad:up"), Press("pad:right"))
        pad.read(0.2)
        assert [pad.axis(a) for a in (0, 1, 2, 5)] == [-32767, -32767, 16384, 0]
        assert (pad.axis(9), pad.axis(10)) == (255, 128)   # gas, brake
        assert (pad.axis(16), pad.axis(17)) == (1, -1)     # hat

        c.estop("test")
        for n in (kb, mouse, ptr, pad):
            n.read(0.1)
            assert not n.keys_down()
        assert [pad.axis(a) for a in (0, 1, 2, 5, 9, 10, 16, 17)] == [0] * 8
        assert (ptr.axis(0), ptr.axis(1)) == (32767, 8192)  # cursor stayed put


def test_hold_length_seen_by_the_kernel(kind):
    with controller(kind) as c:
        kb = Node(kind, "keyboard")
        time.sleep(0.3 * SLOW)
        c.submit(Hold("key:w", 200))
        ev = [(at, v) for at, t, k, v in kb.read(0.5) if t == EV_KEY and k == KEY_W and v < 2]
        assert [v for _, v in ev] == [1, 0]
        held = (ev[1][0] - ev[0][0]) * 1e3
        print(f"\n{kind}: asked 200 ms, kernel saw {held:.1f} ms")
        assert held == pytest.approx(200, abs=10 * SLOW)


def wait_for(condition, seconds=3.0):
    end = time.monotonic() + seconds * SLOW
    while not condition():
        assert time.monotonic() < end, "timed out"
        time.sleep(0.02)


def test_stop_key_works_on_real_keyboards_only():
    if not os.access("/dev/uhid", os.R_OK | os.W_OK):
        pytest.skip("/dev/uhid is not accessible")
    other = UhidTransport(["keyboard"])  # stands in for a physical keyboard
    other.specs["keyboard"] = dataclasses.replace(
        other.specs["keyboard"], product="Desk Keyboard")
    pause_key = bytes([0, 0, 0x48, 0, 0, 0, 0, 0])
    other.open()
    try:
        time.sleep(0.5 * SLOW)
        with InputController("uhid", devices=("keyboard",), estop_key="pause",
                             config=EngineConfig(watchdog_ms=0)) as c:
            time.sleep(2.5 * SLOW)  # long enough to rescan for new keyboards
            c.submit(Hold("key:pause"))
            time.sleep(0.5 * SLOW)
            assert c.status()["estop"] is None, "Fenr1r pressed its own stop key"
            other.send("keyboard", pause_key)
            wait_for(lambda: c.status()["estop"] == "pause key")
    finally:
        other.close()


def test_unplugging_the_cable_releases_and_recovers():
    if not has_dummy_udc() or os.geteuid():
        pytest.skip("needs dummy_hcd and root")
    gadget.setup(("keyboard",))
    # Deauthorising the device on the host side ends its configuration, which
    # is what the gadget sees when the cable goes.
    def plug(state):
        for p in Path("/sys/bus/usb/devices").glob("*/idVendor"):
            if p.read_text().strip() == "1209":
                (p.parent / "authorized").write_text(state)
    try:
        with controller("gadget-keyboard") as c:
            kb = Node("gadget", "keyboard")
            time.sleep(0.3 * SLOW)
            assert c.submit(Press("key:w"))
            kb.read(0.2)
            assert kb.keys_down() == {KEY_W}
            plug("0")
            # The host removes the whole keyboard, and with it the held key.
            kb.read(1)
            with pytest.raises(OSError):
                kb.keys_down()
            wait_for(lambda: c.status()["devices"]["keyboard"] == "unavailable")
            assert not c.submit(Press("key:w"))
            plug("1")
            kb = Node("gadget", "keyboard")
            wait_for(lambda: c.status()["devices"]["keyboard"] == "ready")
            assert not kb.keys_down()
            assert c.submit(Press("key:w"))
            kb.read(0.3)
            assert kb.keys_down() == {KEY_W}
    finally:
        gadget.teardown()


CHILD = """
    import sys, time
    from fenr1r_hid import EngineConfig, InputController, Press, SetStick
    c = InputController(sys.argv[1], estop_key=None,
                        config=EngineConfig(watchdog_ms=0, stall_ms=float(sys.argv[2])))
    c.open()
    print("open", flush=True)
    sys.stdin.readline()
    assert c.submit(Press("key:w"), SetStick("left", 1, 0))
    print("held", flush=True)
    time.sleep(600)
"""


@pytest.mark.parametrize("sig", [signal.SIGKILL, signal.SIGSTOP])
def test_killed_or_frozen_process_leaves_nothing_held(kind, sig):
    stall = 500 * SLOW
    p = subprocess.Popen([sys.executable, "-c", textwrap.dedent(CHILD), kind, str(stall)],
                         stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
    try:
        assert p.stdout.readline() == "open\n"
        kb, pad = Node(kind, "keyboard"), Node(kind, "gamepad")
        time.sleep(0.3 * SLOW)
        p.stdin.write("\n")
        p.stdin.flush()
        assert p.stdout.readline() == "held\n"
        kb.read(0.2)
        pad.read(0.1)
        assert kb.keys_down() == {KEY_W} and pad.axis(0) == 32767
        p.send_signal(sig)
        ups = [v for _, t, k, v in kb.read(1.5) if t == EV_KEY and k == KEY_W]
        assert ups and ups[-1] == 0
        assert [v for _, t, k, v in pad.read(0.1) if t == EV_ABS and k == 0][-1:] == [0] \
            or (kind == "uhid" and sig == signal.SIGKILL)  # the device is gone
    finally:
        p.kill()
        p.wait()
