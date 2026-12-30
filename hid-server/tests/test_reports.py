"""Report bytes and intent validation. No devices or timing involved."""

import math

import pytest

from fenr1r_hid.hid.descriptors import DEVICES
from fenr1r_hid.hid.reports import (AbsMouseState, GamepadState, KeyboardState,
                                    MouseState, new_state)
from fenr1r_hid.intents import (Hold, MoveMouse, Press, Release, SetStick,
                                intent_from_dict, type_text)


def input_bits(desc: bytes) -> int:
    """Total input report size according to the descriptor itself."""
    size = count = total = i = 0
    while i < len(desc):
        prefix = desc[i]
        n = (0, 1, 2, 4)[prefix & 3]
        value = int.from_bytes(desc[i + 1:i + 1 + n], "little")
        tag = prefix & 0xFC
        if tag == 0x74:
            size = value
        elif tag == 0x94:
            count = value
        elif tag == 0x80:
            total += size * count
        i += 1 + n
    return total


@pytest.mark.parametrize("name", DEVICES)
def test_descriptor_matches_report_length(name):
    spec, state = DEVICES[name], new_state(name, 1000)
    assert input_bits(spec.descriptor) == spec.report_length * 8
    assert len(state.peek()) == len(state.neutral()) == spec.report_length


def test_keyboard_modifiers_slots_and_rollover():
    s = KeyboardState()
    for k in ("leftshift", "a", "b", "c", "d", "e", "f"):
        assert s.set_control(k, True)
    assert not s.set_control("g", True)
    assert s.peek() == bytes([2, 0, 4, 5, 6, 7, 8, 9])
    s.set_control("c", False)
    assert s.set_control("g", True)
    assert s.peek() == bytes([2, 0, 4, 5, 7, 8, 9, 10])


def test_mouse_carries_fractions_and_caps_speed_without_changing_direction():
    s = MouseState(max_counts_per_report=100)
    s.move(250, -125)
    seen = []
    while s.moving:
        r = s.peek()
        seen.append((int.from_bytes(r[1:3], "little", signed=True),
                     int.from_bytes(r[3:5], "little", signed=True)))
        s.commit()
    assert seen[0] == (100, -50)
    assert (sum(x for x, _ in seen), sum(y for _, y in seen)) == (250, -125)
    for _ in range(10):
        s.move(0.1, 0)
    assert s.peek()[1] == 1


def test_undelivered_motion_is_kept():
    s = MouseState()
    s.move(10, 0)
    assert s.peek() == s.peek()


def test_abs_mouse_neutral_keeps_position():
    s = AbsMouseState()
    s.move_to(1, 0)
    s.set_control("left", True)
    assert s.peek() == bytes([1, 0xFF, 0x7F, 0, 0, 0])
    s.reset()
    assert s.neutral() == bytes([0, 0xFF, 0x7F, 0, 0, 0])


def test_gamepad_layout():
    s = GamepadState()
    s.set_control("start", True)
    s.set_control("up", True)
    s.set_control("right", True)
    s.set_stick("right", 1, 1)
    s.set_trigger("left", 0.5)
    r = s.peek()
    assert int.from_bytes(r[0:2], "little") == 1 << 11 | 1 << 8
    assert r[2] == 2  # up-right
    assert r[7:11] == bytes([0xFF, 0x7F, 0x01, 0x80])
    assert r[11:] == bytes([128, 0])
    s.set_control("down", True)
    assert s.peek()[2] == 3  # up and down cancel, right remains


@pytest.mark.parametrize("bad", [
    lambda: Press("key:nope"), lambda: Press("w"), lambda: Press(5),
    lambda: Hold("key:w", ms=0), lambda: MoveMouse(math.nan, 0),
    lambda: MoveMouse("1", 0), lambda: SetStick("left", 2, 0),
    lambda: SetStick("middle", 0, 0), lambda: Press("key:w", delay_ms=-1),
    lambda: intent_from_dict({"type": "Explode"}),
    lambda: intent_from_dict({"type": "Press"}),
    lambda: intent_from_dict({"type": "Press", "control": "key:w", "x": 1}),
    lambda: intent_from_dict([1]), lambda: type_text("é"),
])
def test_bad_intents_raise_value_error(bad):
    with pytest.raises(ValueError):
        bad()


def test_intents_round_trip():
    for i in (Hold("KEY:Shift", 80, delay_ms=5), Release("pad:a"),
              MoveMouse(1, 2, ms=3), SetStick("left", 0, -1)):
        assert intent_from_dict(i.to_dict()) == i
