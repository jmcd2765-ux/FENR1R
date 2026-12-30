"""Template: copy this file and fill in the two numbered places.

Nothing here is a claim about how Fenr1r works. The queue only shows the shape:
Fenr1r thinks in its own thread at its own pace and drops intents in the queue,
while next_intents() hands them over promptly, which keeps the watchdog calm.

Start `fenr1r-hid serve` first, on this machine or on the USB board, then:

    python fenr1r_adapter_template.py [--host 127.0.0.1] [--token-file FILE]
"""

import argparse
import logging
import queue
import threading
from pathlib import Path

from fenr1r_hid import (Fenr1rAdapter, Hold, MoveMouse, RemoteController,
                        SetStick, run_adapter)


class MyFenr1rAdapter(Fenr1rAdapter):
    def __init__(self) -> None:
        self._queue: queue.Queue = queue.Queue(maxsize=100)

    def on_start(self) -> None:
        # (1) Connect to Fenr1r and arrange for its decisions to reach
        #     self.on_decision(), from any thread. Until then, a canned demo:
        self.on_decision([Hold("key:w", ms=500), MoveMouse(120, 0, ms=200)])
        self.on_decision([SetStick("left", 0.0, 1.0)])
        threading.Timer(1.0, self.on_decision, [None]).start()  # end the session

    def on_decision(self, decision) -> None:
        # (2) Translate whatever Fenr1r produces into a list of intents here.
        self._queue.put(decision)

    def next_intents(self, timeout):
        try:
            return self._queue.get(timeout=timeout)
        except queue.Empty:
            return []

    def on_status(self, accepted, status) -> None:
        if not accepted:
            print("refused:", status)


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO)
    parser = argparse.ArgumentParser()
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--token-file")
    args = parser.parse_args()
    token = Path(args.token_file).read_text().strip() if args.token_file else ""
    with RemoteController(args.host, token=token) as sink:
        run_adapter(MyFenr1rAdapter(), sink)
