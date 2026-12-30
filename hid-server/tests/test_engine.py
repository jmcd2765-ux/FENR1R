"""Timing, simultaneity and every path that must release inputs."""

import threading
import time

import pytest

from fenr1r_hid import (EngineConfig, Fenr1rAdapter, Hold, InputController,
                        MoveMouse, PointTo, Press, Release, ReleaseAll,
                        SetStick, run_adapter)
from fenr1r_hid.safety import RateLimiter
from fenr1r_hid.transport.dryrun import DryRunTransport

W, D = 0x1A, 0x07


@pytest.fixture
def make():
    opened = []

    def _make(devices=("keyboard", "mouse", "gamepad"), **config):
        t = DryRunTransport(devices)
        c = InputController(t, config=EngineConfig(**config), estop_key=None).open()
        opened.append(c)
        time.sleep(0.02)
        return c, t
    yield _make
    for c in opened:
        c.close()


def wait_for(condition, timeout=2.0):
    end = time.monotonic() + timeout
    while not condition():
        assert time.monotonic() < end, "timed out"
        time.sleep(0.002)


def held_ms(t, usage):
    times = [at for at, d, r in t.sent if d == "keyboard" and usage in r[2:]]
    after = [at for at, d, r in t.sent
             if d == "keyboard" and at > times[-1] and usage not in r[2:]]
    return (after[0] - times[0]) * 1e3


def edges(t, usage):
    states = [usage in r[2:] for r in t.reports("keyboard")]
    return sum(b and not a for a, b in zip([False] + states, states))


@pytest.mark.parametrize("ms", [8, 50, 137])
def test_hold_duration(make, ms):
    c, t = make(rate_hz=1000)
    c.submit(Hold("key:w", ms))
    time.sleep(ms / 1e3 + 0.05)
    assert held_ms(t, W) == pytest.approx(ms, abs=4)


def test_group_lands_in_one_report(make):
    c, t = make()
    c.submit(Press("key:shift"), Press("key:w"), Press("key:d"))
    wait_for(lambda: t.reports("keyboard")[-1][0])
    first = next(r for r in t.reports("keyboard") if any(r))
    assert first[0] == 2 and set(first[2:4]) == {W, D}


def test_press_and_release_in_one_tick_still_reaches_the_host(make):
    c, t = make(rate_hz=125)
    for _ in range(5):
        c.submit(Press("key:w"), Release("key:w"))
    time.sleep(0.2)
    assert edges(t, W) == 5
    assert not any(t.reports("keyboard")[-1])


def test_taps_survive_a_busy_link(make):
    c, t = make()
    t.busy.add("keyboard")
    c.submit(Press("key:w"), Release("key:w"))
    time.sleep(0.05)
    t.busy.clear()
    time.sleep(0.05)
    assert edges(t, W) == 1 and not any(t.reports("keyboard")[-1])


def test_later_press_outlives_an_earlier_timed_release(make):
    c, t = make()
    c.submit(Hold("key:w", 50))
    time.sleep(0.02)
    c.submit(Press("key:w"))
    time.sleep(0.1)
    assert W in t.reports("keyboard")[-1]


def test_held_state_is_reported_at_the_configured_rate(make):
    c, t = make(rate_hz=500)
    c.submit(SetStick("left", 1, 0))
    time.sleep(0.5)
    n = sum(any(r) for r in t.reports("gamepad"))
    assert 225 <= n <= 255


def test_smooth_motion_adds_up(make):
    c, t = make(resend_held=False)
    c.submit(MoveMouse(333, -77, ms=150))
    time.sleep(0.25)
    total = [0, 0]
    for r in t.reports("mouse"):
        total[0] += int.from_bytes(r[1:3], "little", signed=True)
        total[1] += int.from_bytes(r[3:5], "little", signed=True)
    assert total == [333, -77]


def test_pointer_stays_silent_until_used(make):
    c, t = make(devices=("mouse", "abs_mouse"))
    c.submit(Hold("mouse:left", 10))
    time.sleep(0.05)
    c.estop()
    time.sleep(0.02)
    c.rearm()
    assert not t.reports("abs_mouse")
    c.submit(PointTo(0.5, 0.5))
    wait_for(lambda: t.reports("abs_mouse"))


def test_estop_releases_within_ticks_and_latches(make):
    c, t = make()
    c.submit(Press("key:w"), SetStick("left", 1, 1), Press("mouse:left"),
             Press("key:d", delay_ms=100), MoveMouse(5000, 0, ms=1000))
    time.sleep(0.05)
    at = time.perf_counter()
    c.estop("test")
    time.sleep(0.15)
    for d in ("keyboard", "mouse", "gamepad"):
        late = [(s, r) for s, dev, r in t.sent if dev == d and s > at + 0.006]
        assert not any(any(r) for _, r in late), d
        assert not any(t.reports(d)[-1])
    assert not c.submit(Press("key:w"))
    assert c.status()["refused_estop"] == 1
    c.rearm()
    assert c.submit(Hold("key:w", 10))


def test_rearm_right_after_estop_still_releases(make):
    c, t = make()
    c.submit(Press("key:w"))
    wait_for(lambda: any(t.reports("keyboard")[-1]))
    c.estop()
    c.rearm()
    wait_for(lambda: not any(t.reports("keyboard")[-1]))


def test_watchdog_releases_when_the_source_goes_quiet(make):
    c, t = make(watchdog_ms=100)
    c.submit(Press("key:w"))
    for _ in range(4):
        time.sleep(0.05)
        c.heartbeat()
    assert any(t.reports("keyboard")[-1])
    wait_for(lambda: not any(t.reports("keyboard")[-1]), 0.3)
    assert c.status()["released_by_watchdog"] == 1


def test_limiter_never_blocks_releases_and_trips_on_a_flood(make):
    c, t = make(intents_per_second=10, intent_burst=5, flood_trip=50)
    assert c.submit(Press("key:w"))
    refused = [c.submit(MoveMouse(1, 0)) for _ in range(20)].count(False)
    assert refused >= 15
    assert c.submit(Release("key:w"))
    wait_for(lambda: not any(t.reports("keyboard")[-1]))
    for _ in range(100):
        c.submit(MoveMouse(1, 0))
    assert c.status()["estop"] == "input flood"


def test_refused_group_still_honours_its_releases(make):
    c, t = make(intents_per_second=1, intent_burst=1, flood_trip=0)
    assert c.submit(Press("key:w"))
    assert not c.submit(Release("key:w"), Press("key:d"), Press("key:a"))
    wait_for(lambda: not any(t.reports("keyboard")[-1]))
    assert edges(t, D) == 0


def test_rate_limiter_refills():
    now = [0.0]
    r = RateLimiter(10, 5, 0, clock=lambda: now[0])
    assert r.allow(5) and not r.allow()
    now[0] = 0.2
    assert r.allow(2) and not r.allow()


@pytest.mark.parametrize("fault", ["busy", "unavailable"])
def test_lost_host_releases_only_that_device_and_recovers(make, fault):
    c, t = make(link_timeout_ms=50)
    c.submit(Press("key:w"), SetStick("left", 1, 0))
    time.sleep(0.03)
    getattr(t, fault).add("keyboard")
    wait_for(lambda: c.status()["devices"]["keyboard"] == "unavailable")
    assert not c.submit(Press("key:d"))
    c.heartbeat()
    assert any(t.reports("gamepad")[-1])
    count = len(t.reports("keyboard"))
    getattr(t, fault).clear()
    wait_for(lambda: c.status()["devices"]["keyboard"] == "ready")
    assert not any(t.reports("keyboard")[count])  # neutral comes first
    assert c.submit(Hold("key:d", 10))


def test_close_and_engine_failure_release(make):
    c, t = make()
    c.submit(Press("key:w"))
    time.sleep(0.02)
    c.close()
    assert not any(t.reports("keyboard")[-1]) and not t.is_open

    c, t = make()
    c.submit(Press("key:w"))
    time.sleep(0.02)
    t.poll = lambda: 1 / 0
    wait_for(lambda: not c.engine.running)
    assert not any(t.reports("keyboard")[-1])
    assert isinstance(c.engine.failure, ZeroDivisionError)
    assert not c.submit(Press("key:w"))


def test_release_all_then_press_in_one_group(make):
    c, t = make()
    c.submit(Press("key:w"))
    time.sleep(0.02)
    c.submit(ReleaseAll(), Press("key:w"))
    time.sleep(0.02)
    assert edges(t, W) == 2 and W in t.reports("keyboard")[-1]


class Scripted(Fenr1rAdapter):
    def __init__(self, *steps):
        self.steps, self.log = list(steps), []

    def next_intents(self, timeout):
        step = self.steps.pop(0)
        if isinstance(step, Exception):
            raise step
        return step

    def on_status(self, accepted, status):
        self.log.append(accepted)

    def on_stop(self):
        self.log.append("stop")


def test_adapter_runs_and_releases_even_when_it_crashes(make):
    c, t = make()
    a = Scripted([Press("key:w")], [], [], RuntimeError("fenr1r died"))
    with pytest.raises(RuntimeError):
        run_adapter(a, c)
    wait_for(lambda: not any(t.reports("keyboard")[-1]))
    assert a.log == [True, "stop"]


def test_submit_is_thread_safe(make):
    c, t = make(intents_per_second=1e6, intent_burst=100000)
    ts = [threading.Thread(target=lambda: [c.submit(MoveMouse(1, 0)) for _ in range(500)])
          for _ in range(4)]
    [x.start() for x in ts], [x.join() for x in ts]
    time.sleep(0.05)
    assert sum(int.from_bytes(r[1:3], "little") for r in t.reports("mouse")) == 2000
