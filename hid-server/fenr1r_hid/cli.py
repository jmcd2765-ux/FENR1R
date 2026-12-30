"""Command line: exercise every input type without Fenr1r, and run the server."""

from __future__ import annotations

import argparse
import json
import logging
import math
import os
import secrets
import signal
import sys
import threading
import time
from pathlib import Path

from .controller import InputController
from .engine import EngineConfig
from .hid.descriptors import DEVICES, VENDOR_ID, VERSION
from .hid.reports import new_state
from .hid.usages import PAD_BUTTONS, PAD_DPAD
from .intents import (Hold, MoveMouse, PointTo, Press, Release, ReleaseAll,
                      Scroll, SetStick, SetTrigger, intent_from_dict, type_text)
from .net import DEFAULT_PORT, IntentServer, RemoteController
from .safety import ESTOP_KEYS
from .transport import TRANSPORTS, TransportError, make_transport

log = logging.getLogger("fenr1r_hid")


class Stopped(Exception):
    """The emergency stop latched during a demo or script."""


# --- helpers -------------------------------------------------------------------
def pause(ctl, ms: float) -> None:
    """Sleep while keeping the watchdog informed."""
    end = time.monotonic() + ms / 1e3
    while True:
        ctl.heartbeat()
        if reason := ctl.status()["estop"]:
            raise Stopped(reason)
        left = end - time.monotonic()
        if left <= 0:
            return
        time.sleep(min(left, 0.1))


def do(ctl, *intents, wait: float = 0) -> None:
    print("  ", " + ".join(_show(i) for i in intents))
    if not ctl.submit(*intents):
        print("   ^ refused:", ctl.status())
    pause(ctl, wait)


def _show(i) -> str:
    d = i.to_dict()
    return f"{d.pop('type')}({', '.join(f'{k}={v}' for k, v in d.items())})"


def countdown(ctl, seconds: int) -> None:
    for left in range(seconds, 0, -1):
        print(f"\rFocus the game or input tester now: {left} ", end="", flush=True)
        pause(ctl, 1000)
    print("\r" + " " * 50 + "\r", end="")


def build_controller(args) -> InputController:
    config = EngineConfig(rate_hz=args.rate, watchdog_ms=args.watchdog_ms)
    if args.transport == "dryrun":
        start = time.perf_counter()
        last = {}

        def show(device, report):
            if last.get(device) != report:  # hide repeats of held state
                last[device] = report
                print(f"      {1e3 * (time.perf_counter() - start):9.1f} ms  "
                      f"{device:<9} {report.hex(' ')}")
        transport = make_transport("dryrun", args.devices, on_report=show)
    else:
        transport = make_transport(args.transport, args.devices)
    key = None if args.estop_key == "none" or args.transport == "dryrun" else args.estop_key
    ctl = InputController(transport, config=config, estop_key=key)
    if hasattr(signal, "SIGUSR1"):
        signal.signal(signal.SIGUSR1, lambda *_: ctl.estop("SIGUSR1"))
        signal.signal(signal.SIGUSR2, lambda *_: threading.Thread(target=ctl.rearm).start())
    return ctl


# --- demo ----------------------------------------------------------------------
def demo_keyboard(ctl) -> None:
    print("Keyboard: W A S D taps")
    for k in "wasd":
        do(ctl, Hold(f"key:{k}"), wait=150)
    print("Keyboard: Shift+W+Space held together for 500 ms")
    do(ctl, *(Hold(f"key:{k}", 500) for k in ("shift", "w", "space")), wait=700)
    print("Keyboard: press, hold, release as separate intents")
    do(ctl, Press("key:e"), wait=300)
    do(ctl, Release("key:e"), wait=200)
    print("Keyboard: ten quick taps, 20 ms down and 20 ms up")
    do(ctl, *(Hold("key:f", 20, delay_ms=40 * n) for n in range(10)), wait=600)
    print("Keyboard: text")
    do(ctl, *type_text("Hi, Fenr1r!"), wait=1200)


def demo_mouse(ctl) -> None:
    print("Mouse: a square, instant then smooth")
    for dx, dy in ((200, 0), (0, 200), (-200, 0), (0, -200)):
        do(ctl, MoveMouse(dx, dy), wait=150)
    for dx, dy in ((200, 0), (0, 200), (-200, 0), (0, -200)):
        do(ctl, MoveMouse(dx, dy, ms=250), wait=300)
    print("Mouse: every button, then the wheel both ways")
    for b in ("left", "right", "middle", "back", "forward"):
        do(ctl, Hold(f"mouse:{b}"), wait=250)
    do(ctl, Scroll(3), wait=200)
    do(ctl, Scroll(-3), wait=200)
    print("Mouse: drag, moving while a button is held")
    do(ctl, Hold("mouse:left", 450), MoveMouse(150, 0, ms=400), wait=600)


def demo_abs_mouse(ctl) -> None:
    print("Pointer: quarter points of the desktop, then the centre")
    for x, y in ((.25, .25), (.75, .25), (.75, .75), (.25, .75), (.5, .5)):
        do(ctl, PointTo(x, y), wait=350)


def demo_gamepad(ctl) -> None:
    print("Gamepad: every button")
    for b in (b for b in PAD_BUTTONS if b not in ("lt", "rt", "guide")):
        do(ctl, Hold(f"pad:{b}", 100), wait=200)
    print("Gamepad: d-pad, then a diagonal")
    for d in PAD_DPAD:
        do(ctl, Hold(f"pad:{d}", 100), wait=200)
    do(ctl, Hold("pad:up", 200), Hold("pad:right", 200), wait=300)
    print("Gamepad: each stick in a full circle")
    for side in ("left", "right"):
        do(ctl, *(SetStick(side, math.sin(n * math.pi / 30), math.cos(n * math.pi / 30),
                           delay_ms=n * 16) for n in range(61)),
           SetStick(side, 0, 0, delay_ms=1000), wait=1100)
    print("Gamepad: triggers ramp up")
    for side in ("left", "right"):
        do(ctl, *(SetTrigger(side, n / 20, delay_ms=n * 25) for n in range(21)),
           SetTrigger(side, 0, delay_ms=600), wait=700)
    print("Gamepad: run, aim and jump at once")
    do(ctl, SetStick("left", 0, 1), SetStick("right", .4, 0), SetTrigger("right", 1),
       Hold("pad:a", 150), wait=500)
    do(ctl, ReleaseAll(), wait=100)


DEMOS = {"keyboard": demo_keyboard, "mouse": demo_mouse,
         "abs_mouse": demo_abs_mouse, "gamepad": demo_gamepad}


def cmd_demo(args) -> int:
    args.devices = args.only or args.devices
    with build_controller(args) as ctl:
        if args.transport != "dryrun":
            countdown(ctl, args.countdown)
        for name in args.devices:
            DEMOS[name](ctl)
        print(json.dumps(ctl.status(), indent=2))
    return 0


# --- the other commands ----------------------------------------------------------
def cmd_describe(args) -> int:
    samples = {
        "keyboard": ("Shift+W", lambda s: (s.set_control("leftshift", True),
                                           s.set_control("w", True))),
        "mouse": ("left button, 300 right, 5 up",
                  lambda s: (s.set_control("left", True), s.move(300, -5))),
        "abs_mouse": ("pointer at 25%, 75%", lambda s: s.move_to(.25, .75)),
        "gamepad": ("A, d-pad up, left stick forward, right trigger full",
                    lambda s: (s.set_control("a", True), s.set_control("up", True),
                               s.set_stick("left", 0, 1), s.set_trigger("right", 1))),
    }
    for name in args.devices:
        spec, state = DEVICES[name], new_state(name, 1000)
        print(f"{name}: {spec.report_length}-byte input report, "
              f"{len(spec.descriptor)}-byte descriptor, "
              f"virtual device ID {VENDOR_ID:04x}:{spec.product_id:04x}")
        for i in range(0, len(spec.descriptor), 16):
            print("   ", spec.descriptor[i:i + 16].hex(" "))
        label, apply = samples[name]
        apply(state)
        print(f"    neutral report: {new_state(name, 1000).neutral().hex(' ')}")
        print(f"    {label}: {state.peek().hex(' ')}\n")
    return 0


def cmd_play(args) -> int:
    """Lines are intents, or {"type": "Wait", "ms": 500}."""
    source = sys.stdin if args.script == "-" else open(args.script)
    with source, build_controller(args) as ctl:
        if args.transport != "dryrun" and args.script != "-":
            countdown(ctl, args.countdown)
        for number, line in enumerate(source, 1):
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            try:
                data = json.loads(line)
                if isinstance(data, dict) and data.get("type") == "Wait":
                    pause(ctl, float(data["ms"]))
                    continue
                intents = [intent_from_dict(d)
                           for d in (data if isinstance(data, list) else [data])]
            except (ValueError, KeyError, TypeError) as e:
                raise SystemExit(f"{args.script}, line {number}: {e}")
            do(ctl, *intents)
    return 0


def _read_token(path: str | None) -> str:
    return Path(path).read_text().strip() if path else ""


def cmd_serve(args) -> int:
    stop = threading.Event()
    with build_controller(args) as ctl:
        server = IntentServer(ctl, args.host, args.port, _read_token(args.token_file))
        signal.signal(signal.SIGTERM, lambda *_: stop.set())
        log.info("listening on %s:%d", args.host, server.port)
        server.serve(stop)
    return 0


def cmd_token(args) -> int:
    path = Path(args.path)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w") as f:
        f.write(secrets.token_hex(32) + "\n")
    print(f"wrote {path}; copy it to the other machine")
    return 0


def _control(args) -> RemoteController:
    return RemoteController(args.host, args.port, _read_token(args.token_file),
                            role="control")


def cmd_estop(args) -> int:
    with _control(args) as remote:
        remote.estop("fenr1r-hid estop")
        for _ in range(20):
            if remote.fetch_status()["estop"]:
                print("stopped; rearm on the HID machine with SIGUSR2")
                return 0
    return 1


def cmd_status(args) -> int:
    with _control(args) as remote:
        print(json.dumps(remote.fetch_status(), indent=2))
    return 0


def cmd_gadget(args) -> int:
    from .transport import gadget
    if args.action == "up":
        print("bound to", gadget.setup(args.devices, args.udc))
    elif args.action == "down":
        gadget.teardown()
    for name, node in gadget.device_nodes().items():
        print(f"{name:<10}{node}")
    return 0


def cmd_release(args) -> int:
    """Write neutral reports once. For systemd's ExecStopPost, and for you."""
    transport = make_transport("gadget", [d for d in args.devices if d != "abs_mouse"])
    transport.open()
    deadline = time.monotonic() + 1
    waiting = {n: new_state(n, 1).neutral() for n in transport.specs}
    while waiting and time.monotonic() < deadline:
        for name, report in list(waiting.items()):
            try:
                done = transport.send(name, report)
            except Exception:
                done = True  # unplugged, so nothing is held
            if done:
                del waiting[name]
        time.sleep(0.002)
    transport.close()
    return 0


def sdl_mapping() -> str:
    """How SDL games on Linux should read the uhid gamepad."""
    guid = b"".join(v.to_bytes(2, "little") + b"\0\0" for v in
                    (0x03, VENDOR_ID, DEVICES["gamepad"].product_id, VERSION))
    names = {"a": "a", "b": "b", "x": "x", "y": "y", "lb": "leftshoulder",
             "rb": "rightshoulder", "back": "back", "start": "start",
             "guide": "guide", "ls": "leftstick", "rs": "rightstick"}
    parts = [guid.hex(), DEVICES["gamepad"].product]
    parts += [f"{sdl}:b{PAD_BUTTONS[ours]}" for ours, sdl in names.items()]
    # Axes in evdev order: X, Y, Z, RZ, GAS (right trigger), BRAKE (left).
    parts += ["leftx:a0", "lefty:a1", "rightx:a2", "righty:a3",
              "righttrigger:a4", "lefttrigger:a5",
              "dpup:h0.1", "dpright:h0.2", "dpdown:h0.4", "dpleft:h0.8",
              "platform:Linux"]
    return ",".join(parts) + ","


def cmd_sdl_mapping(args) -> int:
    print(sdl_mapping())
    return 0


# --- arguments ---------------------------------------------------------------------
def _device_list(text: str) -> list[str]:
    names = [n for n in text.split(",") if n]
    if not names or any(n not in DEVICES for n in names):
        raise argparse.ArgumentTypeError(f"pick from {','.join(DEVICES)}")
    return names


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(prog="fenr1r-hid", description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)

    devices = argparse.ArgumentParser(add_help=False)
    devices.add_argument("--devices", type=_device_list, default=list(DEVICES),
                         metavar="A,B", help=f"default: {','.join(DEVICES)}")
    engine = argparse.ArgumentParser(add_help=False, parents=[devices])
    engine.add_argument("--transport", choices=TRANSPORTS, default="uhid")
    engine.add_argument("--rate", type=int, default=500, help="reports/s, 125-1000")
    engine.add_argument("--watchdog-ms", type=float, default=1000)
    engine.add_argument("--estop-key", choices=[*ESTOP_KEYS, "none"], default="pause")
    engine.add_argument("--countdown", type=int, default=5)
    address = argparse.ArgumentParser(add_help=False)
    address.add_argument("--host", default="127.0.0.1")
    address.add_argument("--port", type=int, default=DEFAULT_PORT)
    address.add_argument("--token-file")

    def command(name, func, text, *parents):
        p = sub.add_parser(name, help=text, parents=parents)
        p.set_defaults(func=func)
        return p

    command("describe", cmd_describe, "show descriptors and sample reports", devices)
    command("demo", cmd_demo, "exercise every input type", engine).add_argument(
        "--only", type=_device_list, metavar="A,B", help="limit to these devices")
    command("play", cmd_play, "run intents from a JSONL file or stdin", engine
            ).add_argument("script", help="file name, or - for stdin")
    command("serve", cmd_serve, "accept intents over TCP", engine, address)
    command("token", cmd_token, "create a token file for serve").add_argument("path")
    command("estop", cmd_estop, "emergency-stop a running server", address)
    command("status", cmd_status, "show the status of a running server", address)
    g = command("gadget", cmd_gadget, "manage the USB gadget (needs root)", devices)
    g.add_argument("action", choices=["up", "down", "nodes"])
    g.add_argument("--udc", help="USB device controller, if there are several")
    command("release", cmd_release, "write neutral reports to the gadget", devices)
    command("sdl-mapping", cmd_sdl_mapping, "print an SDL_GAMECONTROLLERCONFIG line")

    args = parser.parse_args(argv)
    logging.basicConfig(level=logging.INFO, stream=sys.stderr,
                        format="%(levelname)s %(message)s")
    # SIGTERM unwinds the `with` blocks just like Ctrl-C does.
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(143))
    try:
        return args.func(args)
    except KeyboardInterrupt:
        print("\ninterrupted; inputs released", file=sys.stderr)
        return 130
    except Stopped as e:
        print(f"emergency stop: {e}", file=sys.stderr)
        return 2
    except (TransportError, OSError, RuntimeError, ValueError) as e:
        print(f"error: {e}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
