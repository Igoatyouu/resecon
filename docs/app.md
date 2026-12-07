# The app

`resecon.app` (macOS) and `resecon-gui` (Linux) put resecon in the menu bar or the system tray. The app does not connect by itself: it drives the [daemon](daemon.md), which must be installed.

- [Menu bar](#menu-bar)
- [Connection manager](#connection-manager)
- [Creating and editing profiles](#creating-and-editing-profiles)
- [Start at login](#start-at-login)
- [Quitting](#quitting)
- [Linux](#linux)

## Menu bar

![Menu bar menu](images/en/tray.png)

The icon turns green while at least one profile is connected. Each profile has a submenu with its mode, address and any error, and **Connect** / **Disconnect** and **Properties…**.

The menu also has:

| Item | Does |
|---|---|
| **Connection Manager…** | Opens the main window |
| **Start at Login** | Starts the app when you log in |
| **Update to resecon x.y.z…** | Shown when an update is available (macOS) |
| **Check for Updates…** | Checks now (macOS) |
| **Check for Updates Automatically** | Checks at start and once a day (macOS) |
| **Quit** | See [Quitting](#quitting) |

## Connection manager

Opening the app from Launchpad or Finder opens the connection manager. Opening it again while it runs brings the window back.

| Area | Shows |
|---|---|
| Toolbar | **Connect**, **Disconnect**, **New**, **Properties**, **Delete**, **Move Up** and **Move Down** for the selected profile |
| Table | A drag handle (≡), then state, mode, server, hub, IP address, data received and sent, uptime. Refreshed every 2 seconds |
| Bottom pane | Gateway, DNS, virtual interface, SOCKS5 address, port forwards, session, server build, packet counts |

Double-click a profile to connect it, or to disconnect it if it is connected. Right-click a row for the same actions as the toolbar.

If the daemon cannot be reached, a banner at the top of the window says why.

### Changing the order of the profiles

The order of the connection manager is also the order of the menu bar and of `resecon status`. It is saved in the config file, and moving a profile does not interrupt its connection.

- Drag a row by its handle (≡), or anywhere in the row, and drop it where you want it.
- Or select a profile and click **Move Up** or **Move Down**, or use the same items in the right-click menu.
- Or press Cmd+↑ / Cmd+↓ (Ctrl on Linux).

### Keyboard shortcuts

| Keys | Does |
|---|---|
| Cmd+↑ / Cmd+↓ | Move the selected profile up or down |
| Cmd+Backspace | Delete the selected profile (asks first) |

On Linux, use Ctrl instead of Cmd.

## Creating and editing profiles

1. Click **New**, or select a profile and click **Properties**.
2. Fill in the server (`host:port`), the virtual hub, the user name and the password. Leave the password empty for anonymous authentication. Tick **RADIUS / NT domain authentication** for those accounts. Tick **Ask for the password at each connection (not saved)** to keep the password out of the config file: the app then asks for it each time you connect, and the profile cannot connect automatically. See [Saved passwords](configuration.md#saved-passwords).
3. Choose the mode and the address source (**DHCP** or **Static**). Only the fields that apply are shown.
4. Click **Save**. The daemon writes the [config file](configuration.md) and applies the change at once.

When you edit an existing profile, leaving the password empty keeps the saved one, as long as the server, hub, user, authentication, proxy and certificate check stay the same. If you change one of them, type the password again: otherwise whoever can edit your profiles could send it to a server of their choice. The **Proxy password** field works the same way for the proxy.

### Server certificate

New profiles check the server certificate. The first time you connect to a server with a self-signed certificate (usual with SoftEther), the connection stops before anything is sent, and **Unknown Server Certificate** shows its SHA-256 fingerprint. Compare it with the one the server's administrator gave you, then click **Trust and Connect**: the fingerprint is saved in **Certificate** and checked at every connection. If the profile has a saved password, the dialog asks for it: a saved password is never sent to a certificate it was not saved with, so that no other program can trust a certificate in your place and receive it.

A RADIUS profile sends its password as it is, so it connects only to a pinned certificate, even one your Mac trusts: the first connection shows **Pin the Server Certificate**, with the fingerprint to compare in the same way. It shows again if the server's certificate is renewed.

If a server later presents another certificate, **Server Certificate Changed** says so and nothing connects: someone may be impersonating the server. Ask its administrator before you change the fingerprint in **Certificate**.

Ticking **Do not verify the certificate** asks for confirmation first: without the check, anyone able to intercept the connection could pretend to be the server and capture your password or your traffic. When profiles have the check off (resecon 0.5.2 created new profiles that way), the connection manager offers to turn it on; **Keep Off** stops asking for those profiles. See [Server certificate](configuration.md#server-certificate).

![Profile properties](images/en/properties.png)

The properties window of an existing profile also has a **Connect** / **Disconnect** button and a **Connection info** tab.

## Start at login

**Start at Login** in the menu starts the app in the menu bar when you log in, without opening a window. On macOS it adds `~/Library/LaunchAgents/io.github.igoatyouu.resecon-gui.plist`; on Linux, `~/.config/autostart/resecon-gui.desktop`.

## Quitting

### macOS

The system daemon runs only while the app is open ([on demand](daemon.md#macos-the-daemon-runs-on-demand)).

| Item | Does |
|---|---|
| **Quit** (or Cmd+Q) | Disconnects every VPN, stops the daemon, closes the app |
| **Quit (Keep VPNs Connected)** | Closes the app only. VPNs stay connected |

### Linux

| Item | Does |
|---|---|
| **Stop Daemon** / **Start Daemon** | Stops or starts the daemon. Starting the system daemon asks for your password |
| **Quit and Stop Daemon** | Stops the daemon, then closes the app |
| **Quit (Keep Daemon)** | Closes the app only |

## Linux

The tray app is not in the Linux release archives: build it from source (see [Development](development.md#building)). It needs a desktop with a StatusNotifierItem tray; on GNOME, install the AppIndicator extension.

To list it in your applications menu:

```sh
install -Dm644 packaging/linux/resecon-gui.desktop ~/.local/share/applications/resecon-gui.desktop
install -Dm644 packaging/linux/resecon.png ~/.local/share/icons/hicolor/256x256/apps/resecon.png
```
