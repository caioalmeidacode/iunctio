# Iunctio

One keyboard and mouse for several Windows machines on the same network. The cursor moves between machines through the edges where their screens touch in the layout; every other edge is a wall.

## Features

| Area | Details |
| --- | --- |
| Layout | Machines arranged like Windows display settings, per-monitor rectangles in physical pixels, edge snapping |
| Edges | Crossing only where screens touch; all other edges stop the cursor; no wrap-around |
| Input | Low-level mouse and keyboard hooks, relative movement, buttons, X buttons, vertical and horizontal wheel |
| Clipboard | Text and images sent on copy; files and folders pulled when the cursor enters the machine, saved to `Downloads\Iunctio` and placed on the clipboard |
| Network | LAN discovery by UDP broadcast, manual IP fallback, automatic reconnection, AES-256-GCM per session |
| System | Runs elevated, starts at logon through a scheduled task with highest privileges, tray icon, firewall rule |

## Requirements

| | |
| --- | --- |
| Build | Go 1.24+ (standard library only) |
| Run | Windows 10/11, administrator rights, Microsoft Edge (Chrome or Brave as fallback) for the interface |

## Build

```
build.bat
```

```
sh build.sh
```

Output: `dist/Iunctio.exe`. Windows resources (icon, version info, manifest with `requireAdministrator` and per-monitor DPI awareness) live in `rsrc_windows_amd64.syso`; regenerate with:

```
go run tools/winres/main.go
```

## Setup

1. Run `Iunctio.exe` on the first machine, choose *Primeira máquina* and copy the generated key.
2. Run it on the other machine, choose *Já tenho uma chave* and type the same key.
3. Arrange the machines in *Layout*.

The first run registers the `Iunctio` scheduled task (logon trigger, highest privileges, no battery restrictions) and the `Iunctio` inbound firewall rule. Keep the executable in a fixed folder; opening it from a new path updates the task.

## Hotkeys

| Keys | Action |
| --- | --- |
| `Ctrl+Alt+F1`…`F4` | Move to the machine, ordered left to right in the layout |
| `Ctrl+Alt+L` | Lock every machine |
| `Ctrl+Alt+P` | Pause or resume switching |
| `Ctrl+Alt+R` | Reconnect |

## Network

| Port | Use |
| --- | --- |
| TCP 47630 | Peer connections |
| UDP 47631 | Discovery beacons, authenticated with the key |
| TCP 47640–47642 (loopback) | Local interface |

The key is stretched with PBKDF2-SHA256; each connection derives its own keys with HKDF from random salts of both sides. Machines with another key are listed as such and never connect.

## Limits

| Case | Behaviour |
| --- | --- |
| Secure desktop (UAC prompt, lock screen, `Ctrl+Alt+Del`) | Not reachable by any user process; control returns to the local machine when a session locks |
| Games reading raw input | The cursor is placed with absolute moves, so relative raw deltas are zero |
| Drag and drop between machines | Not supported; copy and paste instead |

## Data

`%APPDATA%\Iunctio`

| Path | Content |
| --- | --- |
| `settings.json` | Machine id, name, key, layout, known machines, options |
| `session.json` | Port and token of the running instance |
| `webview/` | Interface browser profile |

## Layout

| Path | Purpose |
| --- | --- |
| `main.go`, `api.go`, `events.go`, `store.go` | Local HTTP server, API, event stream and settings |
| `crypto.go`, `peer.go`, `discovery.go`, `node.go` | Keys, sessions, framing, discovery and connections |
| `layout.go`, `control.go` | Screen geometry, walls and input routing |
| `clipboard.go` | Clipboard and file transfer |
| `*_windows.go` | Hooks, raw input, injection, cursor, clipboard, tray, autostart and firewall |
| `platform_other.go` | Stubs for tests on other systems |
| `web/` | Embedded interface |
| `assets/` | Icon sources |
| `tools/winres/` | Windows resource generator |

## License

Fonts: Geist, SIL Open Font License (`web/fonts/LICENSE.txt`).
