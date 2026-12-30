# fenr1r-hid

Lets Fenr1r play any game by sending raw HID reports. The machine running the
game sees a keyboard, a mouse, an absolute pointer and a gamepad, handled by its
ordinary HID drivers. Nothing touches the game: no hooks, no memory access, no
per-title code.

Python 3.10+, no dependencies.

    Fenr1r -> your adapter -> intents -> engine -> report bytes -> transport -> game machine

| Module | Job |
|---|---|
| `fenr1r_hid/hid/` | Descriptors, usage tables, state to report bytes |
| `fenr1r_hid/transport/` | Delivers bytes: `uhid`, `gadget`, `dryrun` |
| `fenr1r_hid/intents.py` | The input-intent vocabulary |
| `fenr1r_hid/engine.py` | Timing, simultaneity, releasing |
| `fenr1r_hid/safety.py`, `guardian.py` | Rate limiter, stop key, crash cover |
| `fenr1r_hid/controller.py`, `net.py` | The API, in-process or over TCP |
| `fenr1r_hid/adapter.py` | **Where Fenr1r plugs in** |
| `fenr1r_hid/cli.py` | Demo, server and tools |

## Which transport

| The game runs on | Use | Why |
|---|---|---|
| Linux, same machine | `uhid` | The kernel parses our descriptor as it would a USB device's. No hardware. |
| Windows, macOS, or any other machine | `gadget` | A Raspberry Pi becomes a real USB device. No driver on the game machine. |

`uhid` was chosen over `uinput` because `uinput` injects input events, not HID
reports. The gadget route exists because Windows and macOS both make you ship a
signed or Apple-approved component to create a virtual HID device (see
[Other systems](#other-systems)).

## Setup A: Linux game machine (uhid)

    pip install .                       # in a virtual environment
    sudo modprobe uhid
    echo uhid | sudo tee /etc/modules-load.d/uhid.conf
    sudo cp deploy/60-fenr1r-hid.rules /etc/udev/rules.d/
    sudo udevadm control --reload && sudo udevadm trigger
    sudo usermod -aG input $USER        # then log out and back in

Kernel modules: `uhid`, `hid-generic`. Membership of `input` allows creating
input devices and reading every keyboard on the machine, so give it only to an
account you trust with that.

    fenr1r-hid demo                     # then see the test plan below

## Setup B: USB board (gadget), for a Windows or any other game machine

Use a board whose USB port can act as a device: Pi Zero 2 W (the data port, not
PWR IN), or Pi 4 or 5 (the USB-C port; power the board another way if the game
PC's port cannot supply enough). On the board:

1. Add to `/boot/firmware/config.txt`, under `[all]`, and reboot:

       dtoverlay=dwc2,dr_mode=peripheral

2. Install, create a token, start the service:

       sudo python3 -m venv /opt/fenr1r-hid/venv
       sudo /opt/fenr1r-hid/venv/bin/pip install .
       sudo /opt/fenr1r-hid/venv/bin/fenr1r-hid token /etc/fenr1r-hid.token
       sudo cp deploy/fenr1r-hid.service /etc/systemd/system/
       sudo systemctl enable --now fenr1r-hid

3. Connect the board to the game PC with a data cable. Copy the token file to
   the machine running Fenr1r and check the link:

       fenr1r-hid status --host BOARD_ADDRESS --token-file fenr1r-hid.token

Kernel modules: `dwc2`, `libcomposite`, `usb_f_hid`. `gadget up` needs root. To
write reports without root, install the udev rule from setup A on the board.

If the Pi already uses another gadget (such as SSH over USB), turn that off:
a controller carries one gadget at a time.

To test by hand, stop the service first, then:

    sudo /opt/fenr1r-hid/venv/bin/fenr1r-hid gadget up
    sudo /opt/fenr1r-hid/venv/bin/fenr1r-hid demo --transport gadget

The token is never sent; it proves identity through a challenge. The traffic is
not encrypted, so on a network you do not trust, use an SSH tunnel or a VPN.

## Wiring in Fenr1r

Copy `examples/fenr1r_adapter_template.py` and implement one method:

```python
class MyFenr1rAdapter(Fenr1rAdapter):
    def next_intents(self, timeout):
        # Wait up to `timeout` seconds. Return a list of intents, [] if there
        # are none yet, or None to end the session.
        return [SetStick("left", 0, 1), Hold("pad:a", ms=80)]
```

`on_start`, `on_status` and `on_stop` are optional. The full contract is in
`adapter.py`. Run the HID side as its own process, on the same machine too:

    fenr1r-hid serve                    # terminal 1
    python my_fenr1r_adapter.py         # terminal 2, uses RemoteController

**Keep that separation.** Python threads share one lock. In our test, a single
busy Python thread in the engine's process delayed reports by 5 ms, and three
delayed them by about 50 ms. In its own process, 99% were within 0.1 ms. If
you still want everything in one process, swap `RemoteController(...)` for
`InputController("uhid")`; the adapter does not change.

If Fenr1r is not written in Python, speak the line-based JSON protocol described
at the top of `net.py`.

### Intents

| Intent | Meaning |
|---|---|
| `Press(control)` / `Release(control)` | Hold until released |
| `Hold(control, ms=60)` | Press now, release after `ms` |
| `MoveMouse(dx, dy, ms=0)` | Relative counts, right and down positive, optionally spread over `ms` |
| `PointTo(x, y)` | Absolute position, 0..1 from the top left |
| `Scroll(vertical, horizontal)` | Wheel notches |
| `SetStick(side, x, y)` | -1..1, right and **up** positive; stays until changed |
| `SetTrigger(side, value)` | 0..1 |
| `ReleaseAll()` | Let go and forget everything scheduled |

All take `delay_ms`. Intents in one `submit()` or one returned list act together
and are accepted or refused as a group. `type_text("hello")` returns the intents
to type in a chat box (US layout).

Controls: `key:w`, `key:space`, `key:leftshift`, `key:f5`, `key:kp0`, ...;
`mouse:left|right|middle|back|forward`;
`pad:a|b|x|y|lb|rb|lt|rt|back|start|guide|ls|rs|up|down|left|right`.
The full key list is `KEYS` in `hid/usages.py`.

## Report layouts

The annotated descriptors are in `hid/descriptors.py`. `fenr1r-hid describe`
prints them as bytes with sample reports. Multi-byte values are little-endian.

**Keyboard, 8 bytes, boot protocol**

| Byte | Content |
|---|---|
| 0 | Modifiers: bits 0-3 left Ctrl, Shift, Alt, Meta; bits 4-7 the right ones |
| 1 | Reserved, 0 |
| 2-7 | Up to six key usage codes |

**Relative mouse, 7 bytes**

| Byte | Content |
|---|---|
| 0 | Buttons: bit 0 left, 1 right, 2 middle, 3 back, 4 forward |
| 1-2, 3-4 | dx, dy, int16 |
| 5, 6 | Wheel, horizontal pan, int8 |

**Absolute pointer, 6 bytes**

| Byte | Content |
|---|---|
| 0 | Buttons, as above |
| 1-2, 3-4 | x, y, 0..32767 |
| 5 | Wheel, int8 |

**Gamepad, 13 bytes**

| Byte | Content |
|---|---|
| 0-1 | Buttons: bit 0 A, 1 B, 3 X, 4 Y, 6 LB, 7 RB, 8 LT, 9 RT, 10 back, 11 start, 12 guide, 13 L3, 14 R3 |
| 2 | D-pad in the low nibble: 0 released, 1 up, clockwise to 8 up-left |
| 3-10 | Left X, left Y, right X, right Y, int16, down positive |
| 11, 12 | Left and right trigger, 0..255 |

## Timing

- Report rate: `--rate`, 125 to 1000 Hz, default 500. Held state is repeated at
  that rate. Press and release times land on the nearest report.
- A press always reaches the host before its release, even if both arrive in the
  same tick or the host is briefly busy.
- Over USB, the host's polling sets the real ceiling: with the stock Linux
  gadget driver, 1 ms at high speed and 10 ms at full speed.
- Games sample input once per frame. Keep taps at 35 ms or more (60 is the
  default), or a 30 fps game can miss them.

## How inputs get released

| What happens | What releases the inputs |
|---|---|
| Emergency stop | Engine, within one tick; new input is refused until you rearm |
| Adapter ends or raises, normal exit, Ctrl-C, SIGTERM | Engine, before closing |
| Fenr1r hangs or its connection dies | Watchdog, after 1 s of silence |
| Input flood | Rate limiter refuses; a sustained flood latches the emergency stop |
| HID process killed (SIGKILL) or crashed | Guardian process, at once |
| HID process frozen | Guardian process, after 0.5 s |
| USB unplugged or board loses power | The host drops the device |

**Emergency stop:** press **Pause** on a real keyboard attached to the machine
running the HID process (`--estop-key` changes it; Fenr1r's own keyboard cannot
trigger it). From elsewhere, run `fenr1r-hid estop --host ... --token-file ...`.
With a USB board, keep that command ready, because the board cannot see the game
PC's keyboard. Pulling the cable also works.

**Rearm** on the HID machine only: `pkill -USR2 -f 'fenr1r-hid serve'`,
with `sudo` if it runs as the service. (`-USR1` triggers a stop.)

**Rate limits:** 1000 intents/s with bursts of 500; 2000 refusals within a second
trip the stop. Releases are never refused. Change these in `EngineConfig`.

A `Hold` or `SetStick` lasting over a second needs the source to keep checking
in. `run_adapter` does that for you; if you call `InputController` directly, call
`heartbeat()`.

## Test plan

Do these in order, before pointing Fenr1r at a game.

1. **No hardware.** `pip install '.[test]' && pytest`, then
   `fenr1r-hid demo --transport dryrun` and read the bytes.
2. **Linux input stack.** `sudo $(which python) -m pytest tests/test_kernel.py -v`
   checks presses, axes, hold times, SIGKILL and freeze through `/dev/input`.
   The gadget cases skip unless the `dummy_hcd` module is loaded.
3. **Each device in an input tester.** Focus the tester during the countdown:

   | Command | Watch with | Expect |
   |---|---|---|
   | `demo --only keyboard` | `sudo evtest`, or a text editor | WASD; a 500 ms chord; exactly ten f's; `Hi, Fenr1r!` |
   | `demo --only mouse` | `evtest`, or a paint program | Two squares, every button, scroll both ways, a drag |
   | `demo --only abs_mouse` | Your eyes | Pointer visits the quarter points |
   | `demo --only gamepad` | A gamepad test page, `jstest-gtk`, or `joy.cpl` on Windows | Every button once, two full stick circles, both triggers ramping |

   The mouse demo clicks wherever the pointer is, so move it somewhere harmless.
4. **Releasing.** While something is held, try each of these; the tester must
   show everything released: the stop key, `kill -9` on the HID process, closing
   the adapter, unplugging the board.
5. **A forgiving game.** Use an offline single-player game with
   `fenr1r-hid play examples/sample.jsonl`, then your adapter.

## Known limitations

- **Anti-cheat and terms of service.** Anti-cheat may block or flag virtual
  devices, unknown USB devices or automated play, and many online games ban bots
  whatever the input method. This project identifies itself as "Fenr1r" and does
  nothing to avoid detection. Use it in single-player games, on your own servers,
  or where the operator allows it.
- **Gamepads on Windows.** Many games only accept XInput (Xbox) controllers, and
  this is a generic HID gamepad. Map it once in Steam Input, or use keyboard and
  mouse. Consoles generally reject generic controllers.
- **Relative mouse.** The host's pointer acceleration and the game's sensitivity
  change how far a count moves. Turn acceleration off and calibrate per game.
- **Absolute pointer** suits menus and desktops. First-person games usually read
  only relative motion.
- **Six keys at once** plus modifiers, as boot protocol defines. A seventh is
  refused and counted in the status.
- **Text** assumes the game machine uses a US keyboard layout.
- **A Linux host polls a USB gamepad only while a program has it open.** Until
  then the status says `unavailable` and its input is refused.
- **Output only.** Fenr1r needs its own way to see the game. Rumble is not
  supported.
- **Python timing** is not hard real-time; a loaded machine adds jitter. The
  service file requests real-time scheduling. If you ever need tighter timing,
  reimplement `engine.py` in Rust and keep the rest.
- **USB identity.** The IDs (1209:0001 to 0005) come from pid.codes' test range,
  for private use. Get your own before distributing hardware.

## Other systems

**The game on Windows or macOS:** use the USB board. Nothing changes on the game
machine. Fenr1r itself can run there too, through `RemoteController`.

**Without a board**, you would write a new `Transport` subclass (`open`, `send`,
`close`). Descriptors, reports, engine and adapter stay as they are.

- *Windows:* Microsoft's Virtual HID Framework takes the same descriptors and
  reports, but needs a small signed driver. ViGEmBus, once the usual shortcut for
  gamepads, was retired in 2023.
- *macOS:* CoreHID's `HIDVirtualDevice` takes a descriptor and reports, but the
  app needs an entitlement that Apple grants on request.

The guardian and stop key use Linux facilities and would need local equivalents.
