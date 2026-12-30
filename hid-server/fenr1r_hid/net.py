"""Run Fenr1r and the HID engine in separate processes or on separate machines.

    PC with Fenr1r --TCP--> board running `fenr1r-hid serve` --USB--> game PC

Even on one machine this is the better setup: Python threads share one
interpreter lock, so a busy Fenr1r in the engine's process delays its reports.

Newline-delimited JSON over TCP. After connecting:

    server: {"nonce": "<hex>"}
    client: {"auth": "<HMAC-SHA256(token, nonce) in hex>", "role": "driver"}
    server: {"ok": true}
    client: {"intents": [{"type": "Hold", "control": "key:w", "ms": 200}, ...]}
            {"heartbeat": true}          server answers {"status": {...}}
            {"estop": "reason"}

One driver at a time. Any number of "control" connections may send estop and
heartbeat (to read the status). If the driver disconnects or goes quiet, every
input is released. Rearming is deliberately not possible over the network.
"""

from __future__ import annotations

import hashlib
import hmac
import ipaddress
import json
import logging
import secrets
import socket
import threading
import time

from .controller import InputController
from .intents import Intent, ReleaseAll, intent_from_dict

log = logging.getLogger(__name__)

DEFAULT_PORT = 47805
_MAX_LINE = 1 << 20
_MIN_TOKEN = 16
_ANSWER_TIMEOUT = 2.0  # a heartbeat unanswered this long means a dead link


def _proof(token: str, nonce: str) -> str:
    return hmac.new(token.encode(), nonce.encode(), hashlib.sha256).hexdigest()


def _is_loopback(host: str) -> bool:
    if host == "localhost":
        return True
    try:
        return ipaddress.ip_address(host).is_loopback
    except ValueError:
        return False


def _connection(sock: socket.socket, timeout: float):
    sock.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
    sock.settimeout(timeout)
    return sock.makefile("rb")


def _send(sock: socket.socket, message: dict) -> None:
    sock.sendall(json.dumps(message, separators=(",", ":")).encode() + b"\n")


def _receive(reader) -> dict | None:
    line = reader.readline(_MAX_LINE)
    if not line:
        return None
    if not line.endswith(b"\n"):
        raise ValueError("message is too long or was cut off")
    message = json.loads(line)
    if not isinstance(message, dict):
        raise ValueError("message must be an object")
    return message


class IntentServer:
    def __init__(self, controller: InputController, host: str = "127.0.0.1",
                 port: int = DEFAULT_PORT, token: str = "",
                 idle_timeout: float = 3.0) -> None:
        if not _is_loopback(host) and len(token) < _MIN_TOKEN:
            raise ValueError(f"listening on {host} needs a token of at least "
                             f"{_MIN_TOKEN} characters")
        self._controller, self._token, self._idle = controller, token, idle_timeout
        self._driver = threading.Lock()
        self._slots = threading.BoundedSemaphore(16)
        family = socket.AF_INET6 if ":" in host else socket.AF_INET
        self._listener = socket.create_server((host, port), family=family)
        self._listener.settimeout(0.25)
        self.port = self._listener.getsockname()[1]

    def serve(self, stop: threading.Event) -> None:
        with self._listener:
            while not stop.is_set():
                if not self._controller.engine.running:
                    raise RuntimeError("the HID engine stopped") \
                        from self._controller.engine.failure
                try:
                    sock, peer = self._listener.accept()
                except TimeoutError:
                    continue
                if not self._slots.acquire(blocking=False):
                    sock.close()
                    continue
                threading.Thread(target=self._client, args=(sock, peer[0]),
                                 daemon=True).start()

    def _client(self, sock: socket.socket, peer: str) -> None:
        driving = False
        try:
            with sock, _connection(sock, self._idle) as reader:
                nonce = secrets.token_hex(16)
                _send(sock, {"nonce": nonce})
                hello = _receive(reader) or {}
                if not hmac.compare_digest(str(hello.get("auth")).encode(),
                                           _proof(self._token, nonce).encode()):
                    log.warning("%s: wrong token", peer)
                    _send(sock, {"error": "wrong token"})
                    return
                if hello.get("role") == "driver":
                    driving = self._driver.acquire(blocking=False)
                    if not driving:
                        _send(sock, {"error": "another driver is connected"})
                        return
                    log.info("%s: driver connected", peer)
                _send(sock, {"ok": True})
                while (message := _receive(reader)) is not None:
                    self._handle(sock, message, driving)
        except TimeoutError:
            log.warning("%s: went quiet, disconnecting", peer)
        except ConnectionError:
            pass  # closed by the other side
        except (OSError, ValueError) as e:
            log.warning("%s: %s", peer, e)
        finally:
            if driving:
                self._controller.submit(ReleaseAll())
                self._driver.release()
                log.info("%s: driver gone, inputs released", peer)
            self._slots.release()

    def _handle(self, sock: socket.socket, message: dict, driving: bool) -> None:
        if "estop" in message:
            self._controller.estop(f"network: {str(message['estop'])[:100]}")
        if "intents" in message:
            if not driving:
                raise ValueError("only the driver may send intents")
            try:
                if not isinstance(message["intents"], list):
                    raise ValueError("intents must be a list")
                intents = [intent_from_dict(d) for d in message["intents"]]
            except ValueError as e:
                log.warning("rejected intents: %s", e)
                _send(sock, {"error": str(e)})
            else:
                self._controller.submit(*intents)
        if "heartbeat" in message:
            if driving:
                self._controller.heartbeat()
            _send(sock, {"status": self._controller.status()})


class RemoteController:
    """The same interface as InputController, over the network.

    A lost connection is retried in the background of later calls. Input
    submitted while disconnected is refused, never replayed.
    """

    def __init__(self, host: str, port: int = DEFAULT_PORT, token: str = "",
                 role: str = "driver") -> None:
        self._address, self._token, self._role = (host, port), token, role
        self._sock: socket.socket | None = None
        self._lock = threading.Lock()
        self._status: dict = {}
        self._status_event = threading.Event()
        self._retry_at = 0.0
        self._unanswered_since: float | None = None

    def open(self) -> "RemoteController":
        """Connect now and raise if that fails."""
        with self._lock:
            self._connect()
        return self

    __enter__ = open

    def __exit__(self, *exc) -> None:
        self.close()

    def close(self) -> None:
        with self._lock:
            self._drop()
            self._retry_at = float("inf")

    def submit(self, *intents: Intent) -> bool:
        """True means sent while no stop was known; see status() for the rest."""
        sent = self._post({"intents": [i.to_dict() for i in intents]})
        return sent and not self._status.get("estop")

    def heartbeat(self) -> None:
        self._post({"heartbeat": True})

    def estop(self, reason: str = "requested") -> None:
        if not self._post({"estop": reason}):
            raise ConnectionError("emergency stop was not delivered")

    def status(self) -> dict:
        """The most recent status; it refreshes with every heartbeat."""
        return {**self._status, "connected": self._sock is not None}

    def fetch_status(self, timeout: float = 2.0) -> dict:
        """Ask for a fresh status and wait for it."""
        self._status_event.clear()
        self.heartbeat()
        if not self._status_event.wait(timeout):
            raise ConnectionError("no answer from the HID server")
        return self.status()

    def _post(self, message: dict) -> bool:
        with self._lock:
            try:
                if self._sock is None:
                    if time.monotonic() < self._retry_at:
                        return False
                    self._connect()
                now = time.monotonic()
                if self._unanswered_since is None:
                    if "heartbeat" in message:
                        self._unanswered_since = now
                elif now - self._unanswered_since > _ANSWER_TIMEOUT:
                    raise OSError("no answer to heartbeats")
                _send(self._sock, message)
                return True
            except OSError as e:
                log.warning("HID server unreachable: %s", e)
                self._drop()
                self._retry_at = time.monotonic() + 1.0
                return False

    def _connect(self) -> None:
        self._drop()
        sock = socket.create_connection(self._address, timeout=2)
        try:
            reader = _connection(sock, 2)
            nonce = str((_receive(reader) or {}).get("nonce"))
            _send(sock, {"auth": _proof(self._token, nonce), "role": self._role})
            answer = _receive(reader) or {}
            if not answer.get("ok"):
                raise ConnectionError(answer.get("error", "handshake failed"))
        except ValueError as e:
            sock.close()
            raise ConnectionError(f"not a fenr1r-hid server: {e}") from e
        except BaseException:
            sock.close()
            raise
        sock.settimeout(None)  # _post notices a dead link by itself
        self._sock = sock
        self._unanswered_since = None
        threading.Thread(target=self._read, args=(sock, reader), daemon=True).start()

    def _read(self, sock: socket.socket, reader) -> None:
        try:
            while (message := _receive(reader)) is not None:
                if "status" in message:
                    self._status = message["status"]
                    self._unanswered_since = None
                    self._status_event.set()
                elif "error" in message:
                    log.warning("HID server: %s", message["error"])
        except (OSError, ValueError):
            pass
        with self._lock:
            if self._sock is sock:
                self._drop()

    def _drop(self) -> None:
        if self._sock:
            try:
                self._sock.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass
            self._sock.close()
            self._sock = None
