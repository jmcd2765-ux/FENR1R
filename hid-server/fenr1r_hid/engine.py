"""The real-time core: one thread that turns scheduled actions into reports.

Every 1/rate_hz seconds the engine applies the actions that are due, builds one
report per device from the resulting state, and hands the reports over. Because
a report describes a whole device, inputs applied in one tick are simultaneous.

Rules that keep input reliable:
  * An edge is never lost. If a control changed and the report has not reached
    the host yet, the next change to that control waits for it.
  * Every way of stopping (stop key, watchdog, limiter, lost link, exception,
    shutdown) goes through _clear(), which releases everything and drops
    whatever was scheduled.
  * After a _clear() a device must accept a neutral report before it takes new
    input.
"""

from __future__ import annotations

import heapq
import itertools
import logging
import threading
import time
from collections import Counter, deque
from dataclasses import dataclass

from .guardian import Guardian
from .hid.reports import new_state
from .intents import (Hold, Intent, MoveMouse, PointTo, Press, Release,
                      ReleaseAll, Scroll, SetStick, SetTrigger)
from .safety import RateLimiter
from .transport.base import DeviceUnavailable, Transport

log = logging.getLogger(__name__)
_now = time.monotonic


@dataclass(frozen=True)
class EngineConfig:
    rate_hz: int = 500             # 125..1000 reports per second
    resend_held: bool = True       # repeat the report while something is held
    watchdog_ms: float = 1000      # no word from the source -> release; 0 = off
    stall_ms: float = 500          # engine frozen this long -> guardian releases
    link_timeout_ms: float = 250   # host not collecting reports -> release
    intents_per_second: float = 1000
    intent_burst: int = 500
    flood_trip: int = 2000         # refusals within 1 s that latch a stop; 0 = off
    max_scheduled: int = 5000      # actions waiting in the schedule
    max_counts_per_report: int = 1000  # caps mouse speed at this * rate_hz

    def __post_init__(self) -> None:
        if not 125 <= self.rate_hz <= 1000:
            raise ValueError("rate_hz must be between 125 and 1000")


class _Action:
    """One state change on one device at one time."""
    __slots__ = ("device", "lane", "op", "args", "owner")

    def __init__(self, device, lane, op, args=(), owner=None):
        self.device, self.op, self.args, self.owner = device, op, args, owner
        self.lane = lane  # changes in the same lane keep their order


class _Glide:
    """Mouse motion spread over time."""
    __slots__ = ("dx", "dy", "start", "duration", "done")

    def __init__(self, dx, dy, start, duration):
        self.dx, self.dy, self.start, self.duration = dx, dy, start, duration
        self.done = 0.0


class _Device:
    def __init__(self, name: str, max_counts: int) -> None:
        self.name = name
        self.state = new_state(name, max_counts)
        self.last: bytes | None = None  # the report the host has
        self.unsent: set[str] = set()   # lanes changed since the last delivery
        self.force_neutral = True       # start by telling the host "nothing held"
        self.busy_since: float | None = None
        self.ready = True
        # Any report from the absolute pointer moves the cursor, even a neutral
        # one, so that device stays silent until it is first used.
        self.used = name != "abs_mouse"

    def neutral(self) -> bytes | None:
        return self.state.neutral() if self.used else None


class Engine:
    def __init__(self, transport: Transport, config: EngineConfig | None = None) -> None:
        self.config = config or EngineConfig()
        self.transport = transport
        self.stats: Counter[str] = Counter()
        self._devices = {n: _Device(n, self.config.max_counts_per_report)
                         for n in transport.specs}
        self._limiter = RateLimiter(self.config.intents_per_second,
                                    self.config.intent_burst, self.config.flood_trip)
        self._lock = threading.Lock()
        self._heap: list[tuple[float, int, _Action]] = []
        self._deferred: list[_Action] = []
        self._glides: list[_Glide] = []
        self._owners: dict[str, object] = {}
        self._order = itertools.count()
        self._last_beat = _now()
        self._estop_reason: str | None = None  # written without the lock
        self._estop_done = False
        self._guardian: Guardian | None = None
        self._fds: dict[str, int] = {}
        self._thread: threading.Thread | None = None
        self._stopping = False
        self._late: deque[float] = deque(maxlen=5000)
        self.failure: BaseException | None = None

    # --- lifecycle ---------------------------------------------------------
    def start(self) -> None:
        self.transport.open()
        try:
            fds = self._fds = self.transport.fds()
            if fds:
                self._guardian = Guardian(
                    {fd: self._neutral_frame(self._devices[n]) for n, fd in fds.items()},
                    self.config.stall_ms)
            self._thread = threading.Thread(target=self._run, name="hid-engine",
                                            daemon=True)
            self._last_beat = _now()
            self._thread.start()
        except BaseException:
            self.transport.close()
            raise

    def stop(self) -> None:
        """Release everything, then disconnect."""
        self._stopping = True
        if self._thread:
            self._thread.join(3)
            self._thread = None
        self.transport.close()
        if self._guardian:
            self._guardian.close()
            self._guardian = None

    @property
    def running(self) -> bool:
        return bool(self._thread and self._thread.is_alive() and not self._stopping)

    # --- called from any thread --------------------------------------------
    def submit(self, intents: tuple[Intent, ...]) -> bool:
        """Schedule a group of intents as one unit: all accepted or none."""
        now = _now()
        with self._lock:
            self._last_beat = now
            paid = sum(not isinstance(i, (Release, ReleaseAll)) for i in intents)
            if paid and (refusal := self._refusal(paid)):
                self.stats[f"refused_{refusal}"] += len(intents)
                # Letting go is always allowed, whatever happens to the rest.
                for i in intents:
                    if isinstance(i, (Release, ReleaseAll)):
                        self._schedule(i, now)
                return False
            if any(self._cannot(i) for i in intents):
                self.stats["refused_no_device"] += len(intents)
                return False
            for i in intents:
                self._schedule(i, now)
        return True

    def heartbeat(self) -> None:
        self._last_beat = _now()

    def estop(self, reason: str) -> None:
        """Latch the emergency stop. Takes no lock, so it is safe to call from
        a signal handler. The engine releases everything within one tick."""
        if self._estop_reason is None:
            self._estop_done = False
            self._estop_reason = reason

    def rearm(self) -> None:
        with self._lock:
            self._clear(self._devices.values())  # in case no tick has run yet
            self._limiter.reset()
            self._last_beat = _now()
            self._estop_reason = None
        log.warning("rearmed")

    @property
    def estop_reason(self) -> str | None:
        return self._estop_reason

    def status(self) -> dict:
        with self._lock:
            late = sorted(self._late)
            return {
                "running": self.running,
                "estop": self._estop_reason,
                "devices": {d.name: "ready" if d.ready else "unavailable"
                            for d in self._devices.values()},
                "held": sorted(self._owners),
                "scheduled": len(self._heap) + len(self._deferred),
                "late_ms_p50": round(late[len(late) // 2] * 1e3, 3) if late else None,
                "late_ms_p99": round(late[int(len(late) * .99)] * 1e3, 3) if late else None,
                "late_ms_max": round(late[-1] * 1e3, 3) if late else None,
                **self.stats,
            }

    # --- intents -> actions (lock held) --------------------------------------
    def _refusal(self, count: int) -> str | None:
        if not self.running:
            return "stopped"
        if self._estop_reason is not None:
            return "estop"
        if len(self._heap) + len(self._deferred) + 2 * count > self.config.max_scheduled:
            return "queue_full"
        if not self._limiter.allow(count):
            if self._limiter.tripped:
                self.estop("input flood")
            return "rate_limit"
        return None

    def _device_for(self, i: Intent) -> str | None:
        """Which device carries this intent, or None if it is not enabled."""
        if isinstance(i, Press):  # also Release and Hold
            kind = i.control.partition(":")[0]
            names = {"key": ("keyboard",), "pad": ("gamepad",),
                     "mouse": ("mouse", "abs_mouse")}[kind]
        else:
            names = {MoveMouse: ("mouse",), PointTo: ("abs_mouse",),
                     Scroll: ("mouse", "abs_mouse"), SetStick: ("gamepad",),
                     SetTrigger: ("gamepad",)}[type(i)]
        return next((n for n in names if n in self._devices), None)

    def _cannot(self, i: Intent) -> bool:
        """True if no device can carry out this intent at the moment."""
        if isinstance(i, (Release, ReleaseAll)):
            return False
        name = self._device_for(i)
        return name is None or not self._devices[name].ready

    def _schedule(self, i: Intent, now: float) -> None:
        at = now + i.delay_ms / 1e3
        if isinstance(i, ReleaseAll):
            if i.delay_ms:
                self._push(at, _Action(None, None, "clear"))
            else:
                self._clear(self._devices.values())
            return
        dev = self._device_for(i)
        if dev is None:
            return  # releasing something on a device that is not enabled
        if isinstance(i, Press):
            name = i.control.partition(":")[2]
            owner = object()
            if not isinstance(i, Release):
                self._push(at, _Action(dev, i.control, "down", (name,), owner))
            if isinstance(i, Hold):
                self._push(at + i.ms / 1e3, _Action(dev, i.control, "up", (name,), owner))
            elif isinstance(i, Release):
                self._push(at, _Action(dev, i.control, "up", (name,)))
        elif isinstance(i, MoveMouse):
            self._push(at, _Action(dev, None, "move", (i.dx, i.dy, i.ms / 1e3)))
        elif isinstance(i, PointTo):
            self._push(at, _Action(dev, None, "move_to", (i.x, i.y)))
        elif isinstance(i, Scroll):
            self._push(at, _Action(dev, None, "scroll", (i.vertical, i.horizontal)))
        elif isinstance(i, SetStick):
            self._push(at, _Action(dev, None, "set_stick", (i.side, i.x, i.y)))
        elif isinstance(i, SetTrigger):
            self._push(at, _Action(dev, None, "set_trigger", (i.side, i.value)))

    def _push(self, at: float, action: _Action) -> None:
        heapq.heappush(self._heap, (at, next(self._order), action))

    # --- the engine thread ---------------------------------------------------
    def _run(self) -> None:
        period = 1.0 / self.config.rate_hz
        due = last = _now()
        try:
            while not self._stopping:
                now = _now()
                if now - last > self.config.stall_ms / 1e3:
                    # We were frozen, and the guardian has let go of everything.
                    with self._lock:
                        busy = self._anything_going_on()
                        self._clear(self._devices.values(), "stall" if busy else None)
                last = now
                self._late.append(max(0.0, now - due))
                self._tick(now, period)
                due += period
                pause = due - _now()
                if pause > 0:
                    time.sleep(pause)
                elif pause < -period:
                    self.stats["ticks_skipped"] += int(-pause / period)
                    due = _now()  # never burst to catch up
        except Exception as e:
            self.failure = e
            log.exception("engine failed; releasing all inputs")
        finally:
            self._final_release()

    def _tick(self, now: float, period: float) -> None:
        with self._lock:
            self.stats["ticks"] += 1
            if self._guardian:
                self._guardian.beat()
            self.transport.poll()
            if self._estop_reason is not None:
                if not self._estop_done:
                    self._clear(self._devices.values())
                    self._estop_done = True
                    log.warning("EMERGENCY STOP: %s", self._estop_reason)
            elif (self.config.watchdog_ms
                  and now - self._last_beat > self.config.watchdog_ms / 1e3
                  and self._anything_going_on()):
                self._clear(self._devices.values(), "watchdog")

            # Half a period of lookahead lands each action on its nearest tick.
            self._apply_due(now + period / 2)
            self._advance_glides(now)
            for dev in self._devices.values():
                self._deliver(dev, now)

    def _anything_going_on(self) -> bool:
        return bool(self._heap or self._deferred or self._glides
                    or any(d.state.active for d in self._devices.values()))

    def _apply_due(self, until: float) -> None:
        todo, self._deferred = self._deferred, []
        while self._heap and self._heap[0][0] <= until:
            todo.append(heapq.heappop(self._heap)[2])
        blocked = set()
        for n, a in enumerate(todo):
            if a.op == "clear":
                rest = todo[n + 1:]
                self._clear(self._devices.values())
                self._deferred = rest
                return
            dev = self._devices[a.device]
            if not dev.ready:
                self.stats["dropped_unavailable"] += 1
            elif dev.force_neutral or (a.lane and (a.lane in dev.unsent
                                                   or a.lane in blocked)):
                blocked.add(a.lane)
                self._deferred.append(a)
            else:
                self._apply(dev, a)

    def _apply(self, dev: _Device, a: _Action) -> None:
        state = dev.state
        dev.used = True
        if a.op == "down":
            if state.set_control(*a.args, True):
                if a.lane not in self._owners:
                    dev.unsent.add(a.lane)
                self._owners[a.lane] = a.owner
            else:
                self.stats["refused_key_rollover"] += 1
        elif a.op == "up":
            # A timed release belongs to one press. If the control has been
            # pressed again since, that later press decides.
            held = self._owners.get(a.lane)
            if held is not None and a.owner in (None, held):
                del self._owners[a.lane]
                state.set_control(*a.args, False)
                dev.unsent.add(a.lane)
        elif a.op == "move" and a.args[2]:
            self._glides.append(_Glide(*a.args[:2], _now(), a.args[2]))
        elif a.op == "move":
            state.move(*a.args[:2])
        else:
            getattr(state, a.op)(*a.args)

    def _advance_glides(self, now: float) -> None:
        for g in self._glides:
            done = min(1.0, max(0.0, (now - g.start) / g.duration))
            self._devices["mouse"].state.move(g.dx * (done - g.done),
                                              g.dy * (done - g.done))
            g.done = done
        self._glides = [g for g in self._glides if g.done < 1.0]

    def _deliver(self, dev: _Device, now: float) -> None:
        if not dev.used:
            dev.force_neutral = False
            return
        if dev.force_neutral:
            report = dev.state.neutral()
        else:
            report = dev.state.peek()
            repeat = dev.state.moving or (dev.state.active and self.config.resend_held)
            if report == dev.last and not repeat:
                dev.unsent.clear()
                return
        if self._guardian:
            self._guardian.set_neutral(self._fds[dev.name], self._neutral_frame(dev))
        try:
            sent = self.transport.send(dev.name, report)
        except DeviceUnavailable:
            self._lost(dev)
            return
        if sent:
            if dev.force_neutral:
                dev.force_neutral = False
            else:
                dev.state.commit()
            dev.last = report
            dev.unsent.clear()
            dev.busy_since = None
            self.stats[f"reports_{dev.name}"] += 1
            if not dev.ready:
                dev.ready = True
                log.info("%s: host is listening again", dev.name)
        elif dev.busy_since is None:
            dev.busy_since = now
        elif now - dev.busy_since > self.config.link_timeout_ms / 1e3:
            self._lost(dev)

    def _lost(self, dev: _Device) -> None:
        if dev.ready:
            dev.ready = False
            log.warning("%s: host is not listening; its inputs are released", dev.name)
            self._clear([dev], "link")

    # --- releasing -----------------------------------------------------------
    def _clear(self, devices, why: str | None = None) -> None:
        """Release everything on these devices and cancel their schedule."""
        devices = list(devices)
        names = {d.name for d in devices} | {None}
        for dev in devices:
            dev.state.reset()
            dev.unsent.clear()
            dev.force_neutral = True
        self._heap = [e for e in self._heap if e[2].device not in names]
        heapq.heapify(self._heap)
        self._deferred = [a for a in self._deferred if a.device not in names]
        if "mouse" in names:
            self._glides = []
        self._owners = {c: o for c, o in self._owners.items()
                        if self._device_of_control(c) not in names}
        if why:
            self.stats[f"released_by_{why}"] += 1
            if why != "link":
                log.warning("released all inputs (%s)", why)

    def _device_of_control(self, control: str) -> str | None:
        return self._device_for(Press(control))

    def _final_release(self) -> None:
        with self._lock:
            self._stopping = True
            self._clear(self._devices.values())
            deadline = _now() + 0.5
            waiting = [d for d in self._devices.values() if d.ready and d.used]
            while waiting and _now() < deadline:
                if self._guardian:
                    self._guardian.beat()
                for dev in list(waiting):
                    try:
                        if self.transport.send(dev.name, dev.state.neutral()):
                            waiting.remove(dev)
                    except Exception:
                        waiting.remove(dev)
                time.sleep(0.001)

    def _neutral_frame(self, dev: _Device) -> bytes:
        report = dev.neutral()
        return self.transport.frame(report) if report else b""
