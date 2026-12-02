package i18n

// messages はメッセージ key → 英語の文言。
var messages = map[string]string{
	// 設定ファイルの検証
	"cfg.profileNameRequired":    "profile #%d: enter a profile name",
	"cfg.duplicateName":          "duplicate profile name %q",
	"cfg.profileError":           "profile %q: %s",
	"cfg.nameRequired":           "enter a profile name",
	"cfg.serverRequired":         "enter a server",
	"cfg.hubRequired":            "enter a virtual hub",
	"cfg.userRequired":           "enter a user name",
	"cfg.unknownAuth":            "unknown auth %q (empty or radius)",
	"cfg.unknownMode":            "unknown mode %q (nic or socks)",
	"cfg.invalidProxy":           "invalid HTTP proxy %q (http://host:port)",
	"cfg.nonASCIIHost":           "write the host name %q in ASCII (an internationalized name in its xn-- form)",
	"cfg.invalidRoute":           "invalid route %q (IPv4, e.g. 10.0.0.0/8)",
	"cfg.invalidForwardListen":   "invalid port forward listen address %q: use host:port with a port number (e.g. 127.0.0.1:13389)",
	"cfg.invalidSocksListen":     "invalid SOCKS5 listen address %q: use host:port with a port number (e.g. 127.0.0.1:1080)",
	"cfg.invalidForwardTarget":   "invalid port forward target %q (e.g. 10.0.0.5:3389)",
	"cfg.staticNeedsAddress":     "enter an IP address to use a static address",
	"cfg.invalidAddress":         "invalid IP address %q (e.g. 10.0.0.50/24)",
	"cfg.networkAddress":         "%q is a network address (e.g. 10.0.0.50/24)",
	"cfg.invalidGateway":         "invalid gateway %q",
	"cfg.gatewayOutside":         "gateway %s is outside the subnet of %s",
	"cfg.invalidDNS":             "invalid DNS server %q",
	"cfg.invalidDNSDomain":       "invalid DNS domain %q (e.g. corp.example)",
	"cfg.socksPasswordNeedsUser": "set a SOCKS5 user name together with the password",
	"cfg.fileError":              "the config file has errors (%s); fix it and run 'resecon reload'",
	"cfg.passwordRequired":       "enter the password again: a saved password is not kept when the server, hub, user, authentication, proxy or certificate check changes",
	"cfg.proxyPasswordRequired":  "enter the proxy password again: a saved proxy password is not kept when the proxy changes",
	"cfg.passwordForCert":        "enter the password to trust this certificate: a saved password is not sent to a certificate it was not saved with",
	"cfg.proxyNeedsUser":         "put the proxy user name in the proxy URL (http://user@proxy:8080) to use a proxy password",
	"cfg.remoteSocks":            "SOCKS5 listen address %s can be reached from other computers: listen on 127.0.0.1, or set socks.allow_remote = true with a user name and password",
	"cfg.remoteSocksNeedsAuth":   "SOCKS5 listen address %s can be reached from other computers: set a SOCKS5 user name and password",
	"cfg.profilesLocked":         "the profiles are locked by the administrator (lock_profiles in the [api] section of the daemon's config file): they can only be changed in that file",
	"cfg.privilegedPort":         "%s: ports below 1024 are set in the config file only, by an administrator",
	"cfg.invalidServer":          "invalid server %q: use host:port, with a host name or an IP address and a port from 1 to 65535",
	"cfg.remoteForward":          "port forward %s can be reached from other computers: listen on 127.0.0.1, or set allow_remote = true on this forward",
	// API
	"api.certNotPresented": "this is not the certificate the server of %s presented: connect again, then trust the certificate it shows",
	"api.profileChanged":   "profile %s changed after the connection attempt: connect again",
	// CLI
	"cli.usage": `usage: resecon <command> [args]

commands:
  status [profile]       list profiles, or show details of one
  connect <profile>      connect (waits until connected)
  disconnect <profile>   disconnect
  trust <profile> [sha256]
                         trust the server certificate the last connection refused, and connect
  reload                 make the daemon re-read the config file
  service install|uninstall [--user]
                         register / remove the daemon (launchd / systemd)
  daemon [flags]         run the daemon (normally started by launchd / systemd)
  version                show the version
  debug dump|socks       connect without the daemon (for troubleshooting)
`,
	"cli.noProfiles":     "no profiles",
	"cli.noSuchProfile":  "no such profile: %s",
	"cli.connected":      "connected: %s (%s)",
	"cli.waitTimeout":    "timed out waiting for the connection (the daemon keeps trying)",
	"cli.connectFailed":  "%s: %s (the daemon keeps retrying; run 'resecon disconnect %s' to stop)",
	"cli.connectStopped": "%s: %s",
	"cli.streamClosed":   "the daemon closed the connection",
	"cli.certUntrusted":  "%s: the server certificate is not trusted (SHA-256 %s); nothing was sent to the server. Check the fingerprint with the server's administrator, then run 'resecon trust %s'",
	"cli.certChanged":    "%s: the server certificate is not the pinned one (it presented SHA-256 %s); nothing was sent to the server. Someone may be impersonating it: ask its administrator. If the certificate really changed, put the new SHA-256 in cert_sha256 and enter the password again",
	"cli.noPendingCert":  "%s: no refused certificate to trust; run 'resecon connect %s' first",
	"cli.certOther":      "%s: the server presented another certificate (SHA-256 %s): not trusted",
	"cli.certDetails":    "The server of %s presented a certificate this computer does not trust.\nNothing was sent to it yet.\n\n  SHA-256  %s\n  Subject  %s\n  Issuer   %s\n  Expires  %s\n\nCompare the SHA-256 with the one given by the server's administrator.\nTrust this certificate and connect? [y/N] ",
	"cli.notTrusted":     "not trusted",
	"cli.trusted":        "%s: certificate pinned",
	"cli.passwordPrompt": "Password of %s (a saved password is not sent to a new certificate): ",
	"cli.migratedConfig": "copied the secon profiles from %s to %s",
	"cli.createdConfig":  "created %s (edit it, then run 'resecon reload')",
	"cli.installed":      "installed %s",
	"cli.removed":        "removed %s",
	"cli.daemonNotFound": "the daemon is not running (%s); start it with 'resecon service install'",
	"cli.permission":     "permission denied on %s: add your user to group %q (or set api.group in the config)",
	"cli.sampleConfig": `# resecon config file. After editing, run 'resecon reload'.
#
# [[profile]]
# name = "office"
# server = "vpn.example.com:443"
# hub = "VPN"
# user = "alice"
# password = "secret"
# mode = "nic"                # "nic" (virtual NIC, needs root) or "socks"
# auto_connect = true
# cert_sha256 = ""            # SHA-256 of the server certificate (pin a self-signed cert)
# proxy = ""                  # http://user:pass@proxy:8080
# static = { address = "10.0.0.50/24", gateway = "10.0.0.1", dns = ["10.0.0.1"] }  # omit to use DHCP
# nic = { routes = ["10.0.0.0/8"], default_gateway = false, dns = true }
# socks = { listen = "127.0.0.1:1080" }
#
# [[profile.forward]]
# listen = "127.0.0.1:13389"
# target = "10.0.0.5:3389"
`,

	// 接続状態
	"state.disconnected": "Disconnected",
	"state.connecting":   "Connecting…",
	"state.connected":    "Connected",
	"state.reconnecting": "Reconnecting…",
	"state.failed":       "Error",
	// 接続情報
	"detail.state":         "State",
	"detail.server":        "Server",
	"detail.hubUser":       "Hub / user",
	"detail.mode":          "Mode",
	"detail.error":         "Error",
	"detail.address":       "IP address",
	"detail.gateway":       "Gateway",
	"detail.dns":           "DNS",
	"detail.interface":     "Virtual NIC",
	"detail.socks":         "SOCKS5",
	"detail.forward":       "Port forward",
	"detail.session":       "Session",
	"detail.serverInfo":    "Server build",
	"detail.uptime":        "Uptime",
	"detail.received":      "Received",
	"detail.sent":          "Sent",
	"detail.elapsed":       "Elapsed",
	"detail.traffic":       "%s (%d packets)",
	"detail.selectProfile": "Select a profile",
	"detail.certCheck":     "Certificate",
	"detail.refusedCert":   "Refused certificate",
	"certCheck.system":     "Checked by the system",
	"certCheck.pinned":     "Pinned",
	"certCheck.off":        "Not checked ⚠",
	// 接続マネージャ
	"mgr.title":         "resecon Connection Manager",
	"mgr.infoTitle":     "Connection info: %s",
	"mgr.deleteTitle":   "Delete",
	"mgr.deleteConfirm": "Delete profile %q?",
	"mgr.empty":         "No profiles yet. Click New to add one.",
	"mgr.hint":          "Double-click a profile to connect or disconnect. Drag ≡ (or use Move Up / Move Down) to change the order.",
	"mgr.noDaemon":      "Cannot reach the daemon: %v",
	"col.name":          "Name",
	"col.state":         "State",
	"col.mode":          "Mode",
	"col.server":        "Server",
	"col.hub":           "Hub",
	"col.address":       "IP address",
	"col.received":      "Received",
	"col.sent":          "Sent",
	"col.uptime":        "Uptime",
	// ボタン
	"btn.connect":    "Connect",
	"btn.disconnect": "Disconnect",
	"btn.new":        "New",
	"btn.properties": "Properties",
	"btn.delete":     "Delete",
	"btn.moveUp":     "Move Up",
	"btn.moveDown":   "Move Down",
	"btn.save":       "Save",
	"btn.cancel":     "Cancel",
	"btn.ok":         "OK",
	// プロパティ
	"ed.newTitle":         "New Profile",
	"ed.propsTitle":       "Profile Properties - %s",
	"ed.deleted":          "%s (deleted)",
	"ed.invalidForward":   "invalid port forward %q (listen=target)",
	"tab.settings":        "Settings",
	"tab.info":            "Connection info",
	"field.name":          "Name",
	"field.server":        "Server",
	"field.hub":           "Virtual hub",
	"field.user":          "User",
	"chk.radius":          "RADIUS / NT domain authentication",
	"field.password":      "Password",
	"field.mode":          "Mode",
	"field.cert":          "Certificate",
	"field.proxy":         "HTTP proxy",
	"field.proxyPassword": "Proxy password",
	"field.addressing":    "IP address",
	"field.staticAddress": "Address",
	"field.staticGateway": "Gateway",
	"field.staticDNS":     "DNS servers",
	"field.socksListen":   "SOCKS5 listen",
	"field.routes":        "Routes",
	"field.dnsDomains":    "DNS domains",
	"field.forwards":      "Port forwards",
	"ph.password":         "Empty = anonymous",
	"ph.passwordKeep":     "Saved (leave empty to keep it)",
	"ph.proxyPassword":    "Empty = none",
	"ph.cert":             "Server certificate SHA-256 (pin a self-signed cert)",
	"ph.staticDNS":        "10.0.0.1 (comma separated)",
	"ph.routes":           "10.0.0.0/8 (one per line)",
	"ph.dnsDomains":       "corp.example (comma separated)",
	"ph.forwards":         "127.0.0.1:13389=10.0.0.5:3389 (one per line)",
	"chk.autoConnect":     "Connect at startup",
	"chk.insecure":        "Do not verify the certificate",
	"chk.defaultGW":       "Use the VPN as the default gateway",
	"chk.dns":             "Use the VPN's DNS",
	"addr.dhcp":           "DHCP",
	"addr.static":         "Static",
	// Server certificate
	"cert.untrustedTitle":      "Unknown Server Certificate",
	"cert.untrustedText":       "The server of %s presented a certificate that this computer does not trust. Nothing was sent to it.\n\nConnect only if this SHA-256 fingerprint is the one the server's administrator gave you:",
	"cert.details":             "Subject: %s\nIssuer: %s\nExpires: %s",
	"cert.trust":               "Trust and Connect",
	"cert.passwordText":        "Your saved password is never sent to a certificate it was not saved with. To trust this one, type the password:",
	"cert.passwordPlaceholder": "Password",
	"cert.changedTitle":        "Server Certificate Changed",
	"cert.changedText":         "The server of %s presented a certificate that is not the pinned one. Nothing was sent to it.\n\nSomeone may be impersonating the server: ask its administrator before you connect. If the certificate really changed, put its fingerprint in the profile's Certificate field (the password is asked for again).\n\nCertificate presented:",
	"cert.offTitle":            "Certificate Check Off",
	"cert.offText":             "These profiles do not check the server certificate: %s.\n\nAnyone on the network between you and the server can pretend to be it, and capture your password or your traffic. Turn the check on? Those that are connected are disconnected; at their next connection, resecon shows the server's fingerprint for you to confirm.",
	"cert.turnOn":              "Turn On",
	"cert.keepOff":             "Keep Off",
	"cert.insecureTitle":       "Turn Off the Certificate Check?",
	"cert.insecureText":        "Without the check, anyone on the network between you and the server can pretend to be it, and capture your password (in clear text with RADIUS) or your traffic.\n\nFor a server with a self-signed certificate, leave the check on: the first connection shows its fingerprint and pins it once you confirm.",
	"cert.insecureConfirm":     "Turn Off",
	// トレイ
	"tray.noDaemon":        "Cannot reach the daemon",
	"tray.noProfiles":      "No profiles",
	"tray.manager":         "Connection Manager…",
	"tray.quit":            "Quit",
	"tray.quitKeep":        "Quit (Keep Daemon)",
	"tray.quitKeepVPN":     "Quit (Keep VPNs Connected)",
	"tray.quitAll":         "Quit and Stop Daemon",
	"tray.daemonStart":     "Start Daemon",
	"tray.daemonStop":      "Stop Daemon",
	"tray.daemonStartAuth": "Start Daemon…",
	"tray.properties":      "Properties…",
	"tray.mode":            "Mode: %s",
	"tray.address":         "Address: %s",
	"tray.socks":           "SOCKS5: %s",
	"tray.forward":         "Forward: %s",
	"tray.error":           "Error: %s",
	"tray.autostart":       "Start at Login",
	"tray.checkUpdates":    "Check for Updates…",
	"tray.autoUpdate":      "Check for Updates Automatically",
	"tray.updateAvailable": "Update to resecon %s…",
	// アップデート
	"update.title":         "Update Available",
	"update.available":     "resecon %s is available. You have %s.",
	"update.notes":         "Release notes on GitHub",
	"update.installNote":   "Installing quits resecon, disconnects your VPNs and asks for your administrator password. Your profiles are kept.",
	"update.manualNote":    "Download it from the release page.",
	"update.install":       "Install and Restart",
	"update.download":      "Open Download Page",
	"update.later":         "Later",
	"update.skip":          "Skip This Version",
	"update.notify":        "resecon %s is available. Open the Connection Manager to install it.",
	"update.noUpdateTitle": "Software Update",
	"update.upToDate":      "resecon %s is the latest version.",
	"update.devBuild":      "This is a development build (%s). Only release builds check for updates.",
	"update.checkFailed":   "Could not check for updates: %v",
	"update.unsigned":      "resecon %s is published but not signed yet. Check again later.",
	"update.progressTitle": "Updating resecon",
	"update.downloading":   "Downloading resecon %s…",
	"update.verifying":     "Checking the download…",
	"update.installing":    "Installing…",
	"update.authPrompt":    "resecon wants to install version %s.",
	// デーモンの起動・停止
	"auth.startDaemon":       "resecon wants to start the VPN daemon.",
	"err.daemonStillRunning": "The daemon did not stop",
	"err.daemonOutdated":     "The daemon runs an older version of resecon than this app. Register it again with:\n\nsudo %s service install",
	// 通知
	"notify.connected":    "Connected to %s (%s)",
	"notify.disconnected": "%s was disconnected: %s",
}
