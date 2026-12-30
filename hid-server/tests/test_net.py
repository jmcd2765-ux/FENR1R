"""The network link, including the ways it can break."""

import json
import socket
import threading
import time

import pytest

from fenr1r_hid import (Hold, InputController, IntentServer, Press,
                        RemoteController)
from fenr1r_hid.transport.dryrun import DryRunTransport

TOKEN = "0123456789abcdef"


@pytest.fixture
def server():
    t = DryRunTransport(("keyboard",))
    stop = threading.Event()
    with InputController(t, estop_key=None) as c:
        s = IntentServer(c, "127.0.0.1", 0, TOKEN, idle_timeout=0.5)
        th = threading.Thread(target=s.serve, args=(stop,))
        th.start()
        yield s, c, t
        stop.set()
        th.join()


def last(t):
    return any(t.reports("keyboard")[-1])


def test_drive_disconnect_releases_and_reconnect_works(server):
    s, c, t = server
    with RemoteController("127.0.0.1", s.port, TOKEN) as r:
        assert r.submit(Press("key:w"))
        time.sleep(0.03)
        assert r.fetch_status()["held"] == ["key:w"]
        assert last(t)
    time.sleep(0.05)
    assert not last(t)
    with RemoteController("127.0.0.1", s.port, TOKEN) as r:
        assert r.submit(Hold("key:w", 10))


def test_silent_driver_is_released(server):
    s, c, t = server
    with RemoteController("127.0.0.1", s.port, TOKEN) as r:
        r.submit(Press("key:w"))
        time.sleep(0.05)
        assert last(t)
        time.sleep(0.7)
        assert not last(t)


def test_second_driver_refused_but_estop_allowed(server):
    s, c, t = server
    with RemoteController("127.0.0.1", s.port, TOKEN) as r:
        with pytest.raises(ConnectionError, match="another driver"):
            RemoteController("127.0.0.1", s.port, TOKEN).open()
        r.submit(Press("key:w"))
        with RemoteController("127.0.0.1", s.port, TOKEN, role="control") as k:
            k.estop("panic")
            time.sleep(0.05)
            assert k.fetch_status()["estop"] == "network: panic"
        assert not last(t)
        r.fetch_status()
        assert not r.submit(Press("key:w"))


def test_wrong_token_and_open_bind_refused(server):
    s, c, t = server
    with pytest.raises(ConnectionError, match="wrong token"):
        RemoteController("127.0.0.1", s.port, "nope").open()
    with pytest.raises(ValueError):
        IntentServer(c, "0.0.0.0", 0, "")


def test_control_role_cannot_send_input(server):
    s, c, t = server
    with RemoteController("127.0.0.1", s.port, TOKEN, role="control") as k:
        k.submit(Press("key:w"))
        time.sleep(0.05)
    assert not last(t)


def test_malformed_input_does_not_stop_the_server(server):
    s, c, t = server
    with socket.create_connection(("127.0.0.1", s.port)) as raw:
        raw.sendall(b"\xff\x00 not json\n")
    with RemoteController("127.0.0.1", s.port, TOKEN) as r:
        r._post({"intents": [{"type": "Hold", "control": "key:w", "ms": 1e400}]})
        r._post({"intents": 5})
        assert r.submit(Hold("key:w", 10))
        assert r.fetch_status()["estop"] is None
