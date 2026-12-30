# FENR1R

Add-ons that let [Fenr1r](https://github.com/jmcd2765-ux/FENR1R), the AI co-host for live streams, play games with you.

| Folder | What it is |
|---|---|
| [`game-control`](game-control) | **Fenr1r Game Control for Windows.** Attaches to the Fenr1r app and turns what it decides into keyboard and mouse input. Start with its [guide](game-control/README.md). |
| [`hid-server`](hid-server) | The program for a Raspberry Pi that acts as a real USB keyboard, mouse and gamepad. Also works on its own on Linux. Optional. |

    you: "Fenrir, run forward and jump"
      -> Fenr1r app -> Game Control -> your AI -> approved moves -> HID reports -> the game

MIT licensed.
