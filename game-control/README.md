# Fenr1r Game Control

Lets the Fenr1r app play games on Windows. You say "Fenrir, run forward and jump", and it answers and does it.

One file, `Fenr1rGame.exe`. It needs Windows 10 or 11 (64-bit), the Fenr1r app, and the AI you already use with Fenr1r, such as Ollama. It does not need administrator rights.

## Set it up

You do this once. It takes about five minutes.

**1. Start it.** Put `Fenr1rGame.exe` in a folder and double-click it. Windows may say "Windows protected your PC", because the file is new and unsigned: press **More info**, then **Run anyway**. The control panel opens, and a wolf icon appears next to the clock.

**2. Make a key in Fenr1r.** In the Fenr1r app, open **AI port**. Name the key "Game Control", tick **Speak and post in chat**, and create it. Copy the key. It is shown only once.

**3. Connect.** Paste the key into Game Control under **Connect to Fenr1r** and press **Connect**. It should say "Connected to Fenr1r".

**4. Let it think for Fenr1r.** In the Fenr1r app, open **Brain**. Switch on **My own program** (it may be called "My own AI on the AI port") and move it to the top of the list. Leave your usual AI below it: if Game Control is closed, that one takes over again.

**5. Choose the AI.** In Game Control, pick the model you use with Fenr1r.

**6. Choose the game.** Start the game, press **Look again**, and pick it from the list.

**7. Check the moves.** The list says what Fenr1r can do and which key does it. The standard list suits most keyboard and mouse games. Change the keys to match your game and press **Save moves**.

**8. Test.** Type a move under **Test** and press **Test in the box**. The key should appear in the box. Then press **Test in the game in 3 seconds** and switch to the game.

## Play

1. Press **15 minutes** (or longer) under **Let Fenr1r play**.
2. Switch to the game.
3. Talk to Fenr1r, or type to it in the Fenr1r app: "Fenrir, sprint forward, then attack."

A new request replaces the one it is still doing.

**To stop it at once**, press **Ctrl+Alt+End**, press **Stop all input**, pause Fenr1r, or just switch to another window. All keys are released.

## Write your own moves

One per line, `name = key`. Add a time to hold it. Join keys with `+`.

| You write | It does |
|---|---|
| `jump = Space` | A short press |
| `forward = W 1s` | Holds W for one second. "Forward for 3 seconds" makes it three |
| `sprint = Shift + W 2s` | Holds both |
| `attack = mouse left` | Clicks. Also `right`, `middle`, `back`, `forward` |
| `look left = mouse move -400 0 300ms` | Moves the mouse: right and down are positive |
| `next item = scroll -1` | Turns the wheel. Negative is down |
| `jump = pad a` | Gamepad button, with a USB board |
| `forward = stick left 0 1 1s` | Gamepad stick, with a USB board: right and up are positive |
| `shoot = trigger right 1 150ms` | Gamepad trigger, with a USB board |

Other key names: `Ctrl`, `Alt`, `Tab`, `Enter`, `Esc`, `F1` to `F12`, `Up`, `Down`, `Left`, `Right`, `Kp5`, `PageUp`.

Turning depends on the game's mouse sensitivity. Use **Test in the game** and change the numbers until `turn around` is half a turn.

## How the input is sent

| Choice | Raw HID | Devices | You need |
|---|---|---|---|
| **Windows input** | No, Windows creates it | Keyboard, mouse | Nothing. Start here |
| **Virtual HID driver** | Yes, to virtual devices | Keyboard, mouse | The free [FakerInput](https://github.com/Ryochan7/FakerInput/releases) driver |
| **USB board** | Yes, from a real USB device | Keyboard, mouse, gamepad | A Raspberry Pi, such as a Zero 2 W |

Windows does not let a normal program create a HID device. That takes a signed driver or real hardware, which is why there are three choices. If a game ignores the first one, try the next.

**Virtual HID driver:** install FakerInput, restart Game Control, press **Look again** next to the game list, and pick **Virtual HID driver**. FakerInput is made by someone else and is no longer developed. Install it only if you are comfortable with that.

**USB board:** follow "Setup B" in the [hid-server guide](../hid-server/README.md). Then pick **USB board** and enter the board's address and the token. The board can also be plugged into another PC. Tick the box that says so, and keep the game in front there yourself.

## What it will not do

- **Press anything outside your list.** That holds no matter what chat, the game or the AI says. The Windows key and combinations such as Alt+Tab and Alt+F4 are always refused.
- **Act without your permission,** which always runs out.
- **Listen to viewers,** unless you tick **Viewers may ask for moves too**.
- **Type into other windows.** Input stops as soon as the game is not in front.
- **Play games with anti-cheat,** such as Valorant, Fortnite, Counter-Strike 2, Apex or Roblox. They ban accounts for this. Other online games may forbid it too, so check their rules. Nothing here hides that the input is simulated.
- **See the game.** It acts when you ask, but does not watch the screen, so it cannot aim or find its own way.

One reply can do at most 12 things in 30 seconds. If Game Control crashes or is closed by force, a small helper process releases the keys.

## If something is wrong

| You see | Do this |
|---|---|
| "Fenr1r is not answering" | Open Fenr1r. Check that its **AI port** is switched on |
| "that key is wrong, expired or revoked" | Make a new key in Fenr1r and paste it |
| It talks but does not act | Look at **What happened**. Usually permission ran out, or the move is not in your list |
| It never acts and nothing is listed | In Fenr1r, **My own program** has to be on and at the top of the Brain page |
| "the game is not in front" | Click the game. If it runs in several windows, pick the one you play in |
| "Windows blocked the input" | The game runs as administrator. Start it normally |
| The game ignores the keys | Try windowed or borderless mode, then another way under **How the input is sent** |
| It says it acted but did not, or picks odd moves | Small AI models do that. Use short, clear move names, or a larger model |
| Fenr1r does not answer at all | Press **Look again** next to the model. The AI has to be running |

Settings are in `%LOCALAPPDATA%\Fenr1r-Game`. Keys are encrypted for your Windows account. **To remove it**, quit it from the icon next to the clock, then delete the EXE and that folder, take the key away in Fenr1r, and move your usual AI back to the top.

## Build it yourself

With [Go](https://go.dev/dl) 1.27 or later, in this folder:

    go test ./...
    go build -trimpath -ldflags "-s -w -H=windowsgui -X main.version=1.0.0" -o Fenr1rGame.exe ./cmd/fenr1r-game

On another system, put `GOOS=windows GOARCH=amd64` in front. `tools/testgame` is a small window that prints the input it receives.

| Folder | What it does |
|---|---|
| `internal/link` | Connects to Fenr1r's AI port as its brain |
| `internal/moves` | The list of moves, and reading `<do ...>` orders from replies |
| `internal/app` | Permission, the window check, and playing moves in order |
| `internal/hid`, `internal/engine` | HID reports, timing, releasing, the helper process |
| `internal/output`, `internal/board` | The three ways out |

Its panel is on port 47810 and answers only to this PC. It connects to Fenr1r on port 47802, and to a board on port 47805.
