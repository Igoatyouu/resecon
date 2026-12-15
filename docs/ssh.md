# SSH host keys per VPN

Two VPNs often use the same private addresses. `172.27.226.108` on one hub is not the machine with that address on another, so after switching VPNs SSH stops with:

```
WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!
```

Deleting the line from `~/.ssh/known_hosts` each time works, but then every connection trusts whatever key it gets. resecon can instead give each profile its own `known_hosts` file: SSH compares the key of a host reached through a profile's VPN with the keys learned through that VPN, and with your usual `known_hosts`, never with the keys of another VPN. It still checks every key, and still warns when one really changes.

This works for profiles in `nic` mode, with OpenSSH 9.6 or later, or a version with the fix of CVE-2023-51385 backported (`resecon ssh-config` checks it).

## Set it up

1. Write the SSH config, as your own user (not with `sudo`):

   ```sh
   resecon ssh-config
   ```

   It writes `~/.ssh/resecon/config`, with one block per profile, and lists the `known_hosts` file of each profile.

2. Add this line at the top of `~/.ssh/config`, before any `Host` or `Match` line:

   ```
   Include ~/.ssh/resecon/config
   ```

   Inside a `Host` block, the line would only apply to that block's hosts: `resecon ssh-config` warns when it is below a `Host` or `Match` line. Run `resecon ssh-config` again once it is there: with a profile connected, it checks with `ssh -G` that SSH uses the profile's file for the profile's gateway.

3. Remove, once, the lines of `~/.ssh/known_hosts` for the addresses that two VPNs share, such as the one SSH complained about:

   ```sh
   ssh-keygen -R 172.27.226.108
   ```

   Your usual `known_hosts` is still checked, so a key it holds for that address from one VPN would still clash with the machine of the other. Keys learned from now on go to the profile's file instead. If SSH later says a key changed, its message names the file and line of the old key: a line of `~/.ssh/known_hosts` for a private address is probably from before this step.

4. Connect as usual: `ssh wroot@172.27.226.108`. The first connection to each machine of each VPN asks to confirm its key, like any new host.

Run `resecon ssh-config` again after adding, renaming or removing a profile, or after moving resecon to another folder. `resecon ssh-config --print` prints the config instead of writing it.

To check which files SSH uses for a host:

```sh
resecon route 172.27.226.108
ssh -G 172.27.226.108 | grep userknownhostsfile
```

## How it works

For each `nic` profile, the config holds a block such as:

```
Match final exec "/Applications/resecon.app/Contents/MacOS/resecon route --is staging-rdv '%h' '%j'"
    UserKnownHostsFile ~/.ssh/resecon/known_hosts_staging-rdv ~/.ssh/known_hosts ~/.ssh/known_hosts2
```

Before connecting, SSH runs `resecon route --is` for each profile. The command succeeds only for the profile that reaches the host:

- the connection does not go through a `ProxyJump` host (`%j`): a jump host reaches the host from its own network;
- the host name resolves to IPv4 addresses only (an IPv6 address would not go through the VPN), and every one of them gives the same profile;
- the address is private (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`) and in the subnet the profile got from the hub, or in one of its routes (`nic.routes`, and the routes pushed by the hub that resecon applied). A public address belongs to one machine, wherever it is reached from: it gets no profile, even through `default_gateway`. When two profiles hold the address, the most precise network wins; when they hold it as precisely, none does;
- the system sends packets to that address through the profile's network interface, so a more precise route elsewhere (the local network, another VPN) wins.

SSH compares the host key with the files of that block, in order, and adds a new key to the first one, the profile's. A key that matches any of them is accepted; a different key for that host in any of them stops the connection as changed.

For every other host (no profile qualifies, a jump host, the daemon not running, a name that does not resolve), a last block applies: SSH compares the key with your usual `known_hosts` and every profile's file, so a key learned through a VPN still counts when the name is reached another way, and adds new keys to `~/.ssh/known_hosts` as usual.

`Match final` evaluates the blocks with the real host name, after a `Host` alias gave it a `HostName`.

SSH no longer learns by itself the new keys a server announces after you logged in (`UpdateHostKeys`), as whenever `UserKnownHostsFile` is set. It must stay off: with several files, it writes the host's keys to the first one and removes the host's lines from the others, which would delete the key of another VPN's machine with the same address. `resecon ssh-config` warns when your SSH config turns it on.

The key in the file names is the profile name when it is made of lowercase letters, digits, `-` and `_`; otherwise a cleaned-up name followed by a hash of the real one (`WITBE Paris` becomes `witbe-paris-55fc4b980e6c`), so that two profile names never share a file, even on a disk that ignores case.

The commands add about 10 ms per profile to each `ssh` command, including `git` over SSH. Only a connected profile resolves the host name.

### Limits

- SSH keeps the first value it finds for each setting, and these blocks only apply in its last pass. A `UserKnownHostsFile` set anywhere else in `~/.ssh/config` or in `/etc/ssh/ssh_config` for a host wins over them, wherever the `Include` line is: SSH then uses that file, as without resecon. `resecon ssh-config` lists such lines, and the `UpdateHostKeys yes` or `ask` lines, in those files and the files `~/.ssh/config` includes.
- A `ProxyCommand` that reaches the host another way is not detected: the profile's block applies if the address matches.
- `ssh-keygen -R` and `ssh-keygen -F` only look in `~/.ssh/known_hosts` unless given `-f ~/.ssh/resecon/known_hosts_<key>`.

## Security

- SSH still checks every host key; resecon only chooses which files of known keys to compare with. It never adds, removes or accepts a key. Your usual `known_hosts` is always among them, so a key pinned there, such as GitHub's, still stops a connection that a hub would send to another machine (by answering DNS for that name, or by routing its address).
- SSH runs the `Match exec` commands through your shell. Nothing in them comes from the profile names: the key holds only letters, digits, `-` and `_`, and the name only appears in a comment, quoted. `resecon ssh-config` refuses to write the file if the path of resecon holds characters that would need quoting, or if someone other than you and root could replace resecon or a folder above it (SSH would run it at each connection). The host name (`%h`) and the jump host (`%j`) are quoted, and OpenSSH 9.6 and later refuse host names with quotes or other shell characters: before 9.6, a host name from a malicious git URL could run commands through such a config ([CVE-2023-51385](https://nvd.nist.gov/vuln/detail/CVE-2023-51385)). `resecon ssh-config` checks that the `ssh` in your `PATH` and `/usr/bin/ssh` refuse such names. `resecon route` checks the host name again.
- That check covers the SSH programs found when you run `resecon ssh-config`. Any other program that reads `~/.ssh/config` and runs `Match exec` must refuse such names too: an older `ssh` installed later or mounted in a container, or a library such as Paramiko. Remove the `Include` line where one of them is used.
- `~/.ssh/resecon` is created readable by you only, and refused if it is a link, belongs to someone else, or others can write to it. The config is replaced through a new file, never written through a link.
- Nothing runs as root: `resecon route` reads the profiles' status from the daemon, as `resecon status` does, and asks the system for the route itself.
- What this cannot protect against: the hub of a profile decides its subnet and may push routes to private addresses. A hub that pushes a route to the addresses of another VPN (one that is not connected) makes SSH compare the keys of those hosts with the first VPN's file and your usual `known_hosts`. A host only ever reached through the other VPN is unknown there: SSH asks whether to trust a new key, instead of warning that the key changed. So when SSH asks to confirm the key of a machine you already used, compare the key with its administrator before accepting. `resecon status <profile>` lists the networks a profile routes, and the daemon's log the routes it ignored.
