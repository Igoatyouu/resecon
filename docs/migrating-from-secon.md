# Migrating from secon

resecon is a fork of [secon](https://github.com/mikuta0407/secon). Installing it on a machine that has secon takes over the existing install.

## macOS

1. Quit secon.
2. [Install resecon](../README.md#macos) in `/Applications`.
3. Register the daemon:

   ```sh
   sudo /Applications/resecon.app/Contents/MacOS/resecon service install
   ```

4. Open resecon. Your profiles are there.
5. When everything works, remove secon:

   ```sh
   rm -rf /Applications/secon.app
   sudo rm -rf /etc/secon
   ```

## Linux

1. [Install resecon](../README.md#linux).
2. Register the daemon:

   ```sh
   sudo resecon service install
   ```

3. When everything works, remove secon:

   ```sh
   sudo rm -rf /etc/secon "$(command -v secon)"
   ```

## What `service install` does with secon

| secon | resecon |
|---|---|
| launchd job `io.github.mikuta0407.secon` / systemd unit `secon.service` | Stopped and removed, so two daemons never manage the VPN at the same time |
| `/etc/secon/config.toml` | Copied to `/etc/resecon/config.toml` if that file does not exist yet |
| DNS settings left by a crashed secon daemon (macOS) | Removed when the resecon daemon starts |
| Start at Login entry of secon | Replaced by resecon's the first time you open the app |
| Group `secon` on Linux | Still accepted for the control socket |

The same applies to a user daemon (`service install --user`).
