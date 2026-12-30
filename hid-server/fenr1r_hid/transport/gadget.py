"""Real USB HID through Linux gadget mode (Raspberry Pi Zero 2 W, 4, 5, ...).

The board becomes a USB device. Plug it into any host, whether that runs
Windows, macOS, Linux or a console-like OS, and the host's own HID driver
enumerates it like any other keyboard, mouse or gamepad.

setup() builds the gadget once, as root. GadgetTransport then writes reports to
the resulting /dev/hidgN nodes and does not need root.
"""

from __future__ import annotations

import logging
import os
import time
from pathlib import Path

from ..hid.descriptors import (COMPOSITE_PRODUCT_ID, DEVICES, MANUFACTURER,
                               VENDOR_ID, VERSION)
from .base import DeviceUnavailable, Transport, TransportError

log = logging.getLogger(__name__)

CONFIGFS = Path("/sys/kernel/config/usb_gadget")
GADGET = CONFIGFS / "fenr1r"


def setup(devices=tuple(DEVICES), udc: str | None = None) -> str:
    """Create and bind the composite gadget. Returns the controller used."""
    if not CONFIGFS.is_dir():
        raise TransportError(
            f"{CONFIGFS} is missing; run: sudo modprobe libcomposite "
            "(and mount configfs on /sys/kernel/config if it is not mounted)")
    controllers = sorted(p.name for p in Path("/sys/class/udc").glob("*"))
    udc = udc or (controllers[0] if controllers else None)
    if udc not in controllers:
        raise TransportError(
            "no USB device controller found; on a Raspberry Pi enable the dwc2 "
            f"overlay in peripheral mode (available: {controllers or 'none'})")
    if GADGET.exists():
        teardown()

    try:
        _write(GADGET / "idVendor", f"{VENDOR_ID:#06x}")
        _write(GADGET / "idProduct", f"{COMPOSITE_PRODUCT_ID:#06x}")
        _write(GADGET / "bcdDevice", f"{VERSION:#06x}")
        _write(GADGET / "bcdUSB", "0x0200")
        strings = GADGET / "strings/0x409"
        _write(strings / "manufacturer", MANUFACTURER)
        _write(strings / "product", "Fenr1r HID")
        _write(strings / "serialnumber", "0001")
        config = GADGET / "configs/c.1"
        _write(config / "MaxPower", "250")
        _write(config / "strings/0x409/configuration", "HID")

        for name in devices:
            spec = DEVICES[name]
            func = GADGET / f"functions/hid.{name}"
            func.mkdir(parents=True)
            _write(func / "subclass", str(spec.usb_subclass))
            _write(func / "protocol", str(spec.usb_protocol))
            _write(func / "report_length", str(spec.report_length))
            # Small controllers have few endpoints. Only the keyboard has an
            # output report, and hosts can send that over the control pipe.
            if (func / "no_out_endpoint").exists():
                _write(func / "no_out_endpoint", "1")
            (func / "report_desc").write_bytes(spec.descriptor)
            (config / func.name).symlink_to(func)
        _write(GADGET / "UDC", udc)
    except OSError as e:
        teardown()
        raise TransportError(f"gadget setup failed: {e} (setup needs root)") from e
    return udc


def teardown() -> None:
    """Unbind and remove the gadget. The host sees an unplug."""
    if not GADGET.exists():
        return
    try:
        _write(GADGET / "UDC", "\n")
    except OSError:
        pass  # it was not bound
    for link in GADGET.glob("configs/*/*"):
        if link.is_symlink():
            link.unlink()
    # configfs directories are removed child-first, with rmdir.
    for pattern in ("configs/*/strings/*", "configs/*", "functions/*", "strings/*"):
        for d in GADGET.glob(pattern):
            if d.is_dir():
                d.rmdir()
    GADGET.rmdir()


def device_nodes() -> dict[str, str]:
    """Map device names to /dev/hidgN for the functions that exist."""
    nodes = {}
    for func in sorted(GADGET.glob("functions/hid.*")):
        numbers = (func / "dev").read_text().strip()
        link = Path("/sys/dev/char") / numbers
        nodes[func.name.removeprefix("hid.")] = f"/dev/{link.resolve().name}"
    return nodes


def _write(path: Path, value: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(value)


class GadgetTransport(Transport):
    def __init__(self, devices) -> None:
        super().__init__(devices)
        self._fds: dict[str, int] = {}

    def open(self) -> None:
        nodes = device_nodes()
        missing = [n for n in self.specs if n not in nodes]
        if missing:
            raise TransportError(
                f"gadget has no {', '.join(missing)}; run: sudo fenr1r-hid gadget up")
        try:
            for name in self.specs:
                self._fds[name] = _open_node(nodes[name])
        except OSError as e:
            self.close()
            raise TransportError(
                f"cannot open {e.filename}: {e.strerror}; install "
                "deploy/60-fenr1r-hid.rules, or run as root") from e

    def send(self, device: str, report: bytes) -> bool:
        try:
            os.write(self._fds[device], report)
            return True
        except BlockingIOError:
            return False  # the host has not collected the previous report yet
        except (OSError, KeyError) as e:
            raise DeviceUnavailable(str(e)) from e  # ESHUTDOWN when unplugged

    def fds(self) -> dict[str, int]:
        return dict(self._fds)

    def close(self) -> None:
        while self._fds:
            os.close(self._fds.popitem()[1])


def _open_node(path: str, timeout: float = 2.0) -> int:
    """udev may need a moment to create the node and set its permissions."""
    deadline = time.monotonic() + timeout
    while True:
        try:
            return os.open(path, os.O_RDWR | os.O_NONBLOCK | os.O_CLOEXEC)
        except (FileNotFoundError, PermissionError):
            if time.monotonic() > deadline:
                raise
            time.sleep(0.05)
